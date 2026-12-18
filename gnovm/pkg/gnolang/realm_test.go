package gnolang

import (
	"fmt"
	"io"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// Ristretto keys entries by hash only, so a hit must check the stored path:
// an entry under a's key that holds another path's ID must not be returned.
func TestPkgIDFromPkgPathCacheChecksPath(t *testing.T) {
	cache := pkgIDFromPkgPathCache()
	t.Cleanup(cache.Clear)

	a := "gno.land/r/test/a"
	want := PkgIDFromPkgPath(a)
	cache.Clear()
	cache.Set(a, pkgIDCacheEntry{path: "gno.land/r/test/b"}, 0)
	cache.Wait()
	_, ok := cache.Get(a)
	require.True(t, ok, "planted entry should be cached")
	require.Equal(t, want, PkgIDFromPkgPath(a))
}

// Queries can name any path, so the cache must bound the bytes it keeps,
// whether the path is long or a short path cut from a long string.
func TestPkgIDFromPkgPathCacheBoundsBytes(t *testing.T) {
	cache := pkgIDFromPkgPathCache()
	t.Cleanup(cache.Clear)

	heapAlloc := func() int64 {
		runtime.GC()
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return int64(ms.HeapAlloc)
	}
	pad := strings.Repeat("a", 1<<20)
	n := 4 * pkgIDCacheMaxCost / len(pad)
	for _, tc := range []struct {
		name string
		path func(i int) string
	}{
		{"long path", func(i int) string {
			return fmt.Sprintf("gno.land/r/x/%d%s", i, pad)
		}},
		{"short path cut from a long string", func(i int) string {
			p := fmt.Sprintf("gno.land/r/x/%d", i)
			return (p + pad)[:len(p)]
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cache.Clear()
			before := heapAlloc()
			for i := range n {
				PkgIDFromPkgPath(tc.path(i))
			}
			cache.Wait()
			retained := heapAlloc() - before
			t.Logf("%d paths retained %d bytes", n, retained)
			require.Less(t, retained, int64(pkgIDCacheMaxCost+1<<20))
		})
	}
}

// printOwnershipTree logs the ownership chain for the given object IDs,
// showing each object's type, hash (first 8 bytes), and owner.
// Run with `go test -v` to see the output.
func printOwnershipTree(t *testing.T, store Store, baseStore storetypes.Store, label string, oids []ObjectID) {
	t.Helper()
	t.Logf("=== Ownership tree: %s ===", label)
	for _, oid := range oids {
		obj := store.GetObject(oid)
		hash := loadObjectHashFromDB(baseStore, oid)
		ownerID := obj.GetOwnerID()
		typeName := fmt.Sprintf("%T", obj)
		if ownerID.IsZero() {
			t.Logf("  %s  %-24s  hash=%X  owner=(none)", oid, typeName, hash.Bytes()[:8])
		} else {
			t.Logf("  %s  %-24s  hash=%X  owner=%s", oid, typeName, hash.Bytes()[:8], ownerID)
		}
	}
}

// loadObjectHashFromDB reads an object directly from the baseStore DB,
// bypassing the in-memory cache. Returns the hash stored alongside the bytes.
func loadObjectHashFromDB(baseStore storetypes.Store, oid ObjectID) ValueHash {
	key := backendObjectKey(oid)
	hashbz := baseStore.Get(nil, []byte(key))
	if hashbz == nil {
		return ValueHash{}
	}
	hash := hashbz[:HashSize]
	return ValueHash{NewHashlet(hash)}
}

// loadObjectFromDB reads an object's raw amino bytes from the baseStore,
// bypassing the in-memory cache. Returns the deserialized object with
// RefValues intact (children are NOT hydrated — they remain as RefValue).
func loadObjectFromDB(baseStore storetypes.Store, oid ObjectID) Object {
	key := backendObjectKey(oid)
	hashbz := baseStore.Get(nil, []byte(key))
	if hashbz == nil {
		return nil
	}
	bz := hashbz[HashSize:]
	var oo Object
	amino.MustUnmarshal(bz, &oo)
	return oo
}

// loadObjectBytesFromDB returns the raw amino bytes for an object as stored
// in the backend (without the hash prefix).
func loadObjectBytesFromDB(baseStore storetypes.Store, oid ObjectID) []byte {
	key := backendObjectKey(oid)
	hashbz := baseStore.Get(nil, []byte(key))
	if hashbz == nil {
		return nil
	}
	return hashbz[HashSize:]
}

// findRefValueByOID searches the serialized form of a parent object for a
// RefValue that references the given child ObjectID. This lets us verify
// that the embedded hash matches the child's actual stored hash.
func findRefValueByOID(parent Object, childOID ObjectID) (RefValue, bool) {
	switch pv := parent.(type) {
	case *HeapItemValue:
		if ref, ok := pv.Value.V.(RefValue); ok && ref.ObjectID == childOID {
			return ref, true
		}
	case *Block:
		for _, tv := range pv.Values {
			if ref, ok := tv.V.(RefValue); ok && ref.ObjectID == childOID {
				return ref, true
			}
		}
	case *ArrayValue:
		for _, tv := range pv.List {
			if ref, ok := tv.V.(RefValue); ok && ref.ObjectID == childOID {
				return ref, true
			}
		}
	case *StructValue:
		for _, tv := range pv.Fields {
			if ref, ok := tv.V.(RefValue); ok && ref.ObjectID == childOID {
				return ref, true
			}
		}
	}
	return RefValue{}, false
}

func TestMarkDirtyAncestors_HashConsistency(t *testing.T) {
	// --- Setup ---
	db := memdb.NewMemDB()
	baseStore := dbadapter.StoreConstructor(db, storetypes.StoreOptions{})
	iavlStore := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st := NewStore(NewAllocator(math.MaxInt64), baseStore, iavlStore)

	pkgPath := "gno.land/r/test_hash"
	pkgOID := ObjectIDFromPkgPath(pkgPath)
	blockOID := ObjectID{PkgID: pkgOID.PkgID, NewTime: 2}
	heapItemOID := ObjectID{PkgID: pkgOID.PkgID, NewTime: 3}
	mapOID := ObjectID{PkgID: pkgOID.PkgID, NewTime: 4}

	// --- Transaction 1: Initialize realm with a map ---
	txSt1 := st.BeginTransaction(nil, nil, nil, nil)

	m1 := NewMachineWithOptions(MachineOptions{
		PkgPath: pkgPath,
		Store:   txSt1,
		Output:  io.Discard,
	})

	mpkg := &std.MemPackage{
		Type: MPUserProd,
		Name: "test_hash",
		Path: pkgPath,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModLatest(pkgPath)},
			{Name: "test.gno", Body: `package test_hash

var m = map[string]int{"a": 1}

func main() {
	m["a"] = 2
}
`},
		},
	}

	m1.RunMemPackage(mpkg, true)
	txSt1.Write()

	// --- Print and record hashes after init ---
	oids := []ObjectID{blockOID, heapItemOID, mapOID}
	printOwnershipTree(t, st, baseStore, "After init", oids)

	blockHashInit := loadObjectHashFromDB(baseStore, blockOID)
	heapItemHashInit := loadObjectHashFromDB(baseStore, heapItemOID)
	mapHashInit := loadObjectHashFromDB(baseStore, mapOID)

	require.False(t, blockHashInit.IsZero(), "block hash should be set after init")
	require.False(t, heapItemHashInit.IsZero(), "heapitem hash should be set after init")
	require.False(t, mapHashInit.IsZero(), "map hash should be set after init")

	// Verify OwnerID is persisted correctly in the DB.
	{
		mapFromDB := loadObjectFromDB(baseStore, mapOID)
		require.Equal(t, heapItemOID, mapFromDB.GetObjectInfo().OwnerID,
			"map's persisted OwnerID should point to heapitem")
	}

	// Verify GetOwnerID returns the correct persisted OwnerID,
	// even when the owner pointer hasn't been hydrated yet.
	{
		mapObj := st.GetObject(mapOID)
		require.Equal(t, heapItemOID, mapObj.GetOwnerID(),
			"GetOwnerID() should return the persisted OwnerID")
	}

	// Verify the RefValue.Hash chain is consistent after init.
	{
		hivFromDB := loadObjectFromDB(baseStore, heapItemOID)
		ref, found := findRefValueByOID(hivFromDB, mapOID)
		require.True(t, found, "heapitem should contain RefValue pointing to map")
		require.Equal(t, mapHashInit, ref.Hash,
			"heapitem's RefValue.Hash should match map's actual hash after init")
	}
	{
		blkFromDB := loadObjectFromDB(baseStore, blockOID)
		ref, found := findRefValueByOID(blkFromDB, heapItemOID)
		require.True(t, found, "block should contain RefValue pointing to heapitem")
		require.Equal(t, heapItemHashInit, ref.Hash,
			"block's RefValue.Hash should match heapitem's actual hash after init")
	}

	// --- Transaction 2: Run main() which modifies the map ---
	pv2 := st.GetPackage(pkgPath, false)
	m2 := NewMachineWithOptions(MachineOptions{
		PkgPath: pkgPath,
		Store:   st,
		Output:  io.Discard,
	})
	m2.SetActivePackage(pv2)
	m2.RunMain()

	// --- Verify ancestors were re-saved after main ---
	printOwnershipTree(t, st, baseStore, "After main()", oids)

	mapHashMain := loadObjectHashFromDB(baseStore, mapOID)
	heapItemHashMain := loadObjectHashFromDB(baseStore, heapItemOID)
	blockHashMain := loadObjectHashFromDB(baseStore, blockOID)

	// The map's hash MUST have changed (we modified m["a"] from 1 to 2).
	require.NotEqual(t, mapHashInit, mapHashMain,
		"map hash should change after modification in main()")

	// Ancestors must have been re-saved (hash changed), proving
	// markDirtyAncestors walked the full ownership chain.
	require.NotEqual(t, heapItemHashInit, heapItemHashMain,
		"heapitem hash should change — ancestor must be re-saved when child changes")
	require.NotEqual(t, blockHashInit, blockHashMain,
		"block hash should change — ancestor must be re-saved when descendant changes")

	// --- Verify RefValue.Hash chain is consistent after main ---
	// Each parent's stored bytes must embed the child's CURRENT hash.
	{
		hivFromDB := loadObjectFromDB(baseStore, heapItemOID)
		ref, found := findRefValueByOID(hivFromDB, mapOID)
		require.True(t, found, "heapitem should contain RefValue pointing to map")
		require.Equal(t, mapHashMain, ref.Hash,
			"heapitem's RefValue.Hash should match map's new hash after main")
	}
	{
		blkFromDB := loadObjectFromDB(baseStore, blockOID)
		ref, found := findRefValueByOID(blkFromDB, heapItemOID)
		require.True(t, found, "block should contain RefValue pointing to heapitem")
		require.Equal(t, heapItemHashMain, ref.Hash,
			"block's RefValue.Hash should match heapitem's new hash after main")
	}

	// --- Verify hash self-consistency ---
	// Each object's stored hash must equal HashBytes(its stored amino bytes).
	// This proves the hash is a faithful digest of the bytes, and the bytes
	// include the child's RefValue.Hash — so the parent hash transitively
	// depends on all descendant content.
	for _, oid := range oids {
		bz := loadObjectBytesFromDB(baseStore, oid)
		require.NotNil(t, bz, "object %s should exist in store", oid)
		storedHash := loadObjectHashFromDB(baseStore, oid)
		recomputed := ValueHash{HashBytes(bz)}
		require.Equal(t, storedHash, recomputed,
			"object %s: stored hash should equal HashBytes(stored bytes)", oid)
	}
}

// loadedClosureCharge persists a realm whose init stores a closure in f,
// loads that closure in a fresh store and returns what the load charged
// and the RefValue slot size the charge includes.
func loadedClosureCharge(t *testing.T, body string) (int64, int64) {
	t.Helper()
	baseStore := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	iavlStore := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
	st := NewStore(NewAllocator(math.MaxInt64), baseStore, iavlStore)
	pkgPath := "gno.land/r/test_closure_load"
	txSt := st.BeginTransaction(nil, nil, nil, nil)
	m := NewMachineWithOptions(MachineOptions{PkgPath: pkgPath, Store: txSt, Output: io.Discard})
	m.RunMemPackage(&std.MemPackage{
		Type: MPUserProd, Name: "test_closure_load", Path: pkgPath,
		Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: GenGnoModLatest(pkgPath)},
			{Name: "a.gno", Body: "package test_closure_load\n\nvar f func() int\n\nfunc init() {\n" + body + "\n}\n"},
		},
	}, true)
	txSt.Write()

	pkgOID := ObjectIDFromPkgPath(pkgPath)
	for nt := uint64(1); nt < 64; nt++ {
		oid := ObjectID{PkgID: pkgOID.PkgID, NewTime: nt}
		if fv, ok := loadObjectFromDB(baseStore, oid).(*FuncValue); !ok || !fv.IsClosure {
			continue
		}
		alloc := NewAllocator(math.MaxInt64)
		fresh := NewStore(alloc, baseStore, iavlStore)
		_, before := alloc.Status()
		obj := fresh.GetObject(oid)
		_, after := alloc.Status()
		return after - before, internalRefSize(obj)
	}
	t.Fatal("no closure persisted")
	return 0, 0
}

func TestClosureLoadChargesCaptures(t *testing.T) {
	none, noneRefs := loadedClosureCharge(t, "\tf = func() int { return 0 }")
	eight, eightRefs := loadedClosureCharge(t, "\ta, b, c, d, e, g, h, i := 1, 2, 3, 4, 5, 6, 7, 8\n\tf = func() int { return a + b + c + d + e + g + h + i }")
	require.Equal(t, int64(8*allocTypedValue), (eight-eightRefs)-(none-noneRefs),
		"a loaded closure must be charged one TypedValue per capture")
}

func TestShallowOriginRealmReload(t *testing.T) {
	st := newShallowStore()
	origin := NewOriginRealmTV(nil)
	hiv := realmHIV(&origin)
	sv := hiv.Value.V.(*StructValue)
	pid := NewRealm("gno.land/r/test/origin").ID
	sv.ID = ObjectID{PkgID: pid, NewTime: 1}
	hiv.ID = ObjectID{PkgID: pid, NewTime: 2}
	st.SetObject(sv)
	st.SetObject(hiv)
	st.ClearObjectCache()
	reloaded := st.GetObject(hiv.ID).(*HeapItemValue)
	require.IsType(t, RefValue{}, reloaded.Value.V)
	reloadedOrigin := TypedValue{T: origin.T, V: PointerValue{Base: reloaded, TV: &reloaded.Value}}
	copied := detachedRealmCopy(nil, st, reloadedOrigin)
	require.NotSame(t, reloaded, realmHIV(&copied))
	// Both still read as origin-shaped: a realm struct with a nil prev.
	for _, tv := range []TypedValue{copied, reloadedOrigin} {
		sv := derefRealmStruct(st, &tv)
		require.NotNil(t, sv)
		require.Nil(t, sv.Fields[realmFieldPrev].V)
		require.Empty(t, realmSubpathOf(sv))
	}
}
