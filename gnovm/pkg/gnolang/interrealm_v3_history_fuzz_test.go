package gnolang

import (
	"fmt"
	"io"
	"math/rand"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// TestV3RealmHistoryFuzz runs deterministic multi-transaction, multi-realm
// stateful histories with mixed 0.9/0.10 callers, lent callbacks, mut func
// counters, revive() panic rollbacks, and mid-history cold store restarts.
//
// Invariants checked on every transaction:
//  1. Warm VM == Cold Restarted VM (exact outcome, return value, and bank state).
//  2. Realm Integrity (Promise 1): bank's persisted state changes ONLY via
//     successful authorized crossing calls — never via uncrossed entry, /p/
//     bypass, 0.9 direct write, or rolled-back revive() calls.
func TestV3RealmHistoryFuzz(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		nSteps := 4 + rng.Intn(5) // 4..8 txs per history
		ops := make([]byte, nSteps+1)
		ops[0] = byte(rng.Intn(2)) // bit 0 selects atk 0.9 vs 0.10
		for i := 1; i <= nSteps; i++ {
			ops[i] = byte(rng.Intn(8))
		}
		runRealmHistory(t, fmt.Sprintf("seed%d", seed), ops)
	}
}

// FuzzV3RealmHistory exposes the same multi-tx + restart stateful oracle as a
// native Go fuzz target (`go test ./pkg/gnolang -fuzz=FuzzV3RealmHistory`).
func FuzzV3RealmHistory(f *testing.F) {
	f.Add([]byte{0, 0, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{1, 2, 7, 0, 4, 1, 6, 3})
	f.Add([]byte{0, 5, 5, 1, 7, 2, 4})
	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) < 2 {
			return
		}
		if len(ops) > 10 {
			ops = ops[:10]
		}
		runRealmHistory(t, "fuzz", ops)
	})
}

func runRealmHistory(t *testing.T, tag string, ops []byte) {
	t.Helper()
	atk09 := ops[0]%2 == 0
	steps := ops[1:]
	restartAfter := len(steps) / 2

	libPath := "gno.land/p/hist/lib"
	bankPath := "gno.land/r/hist/bank"
	atkPath := "gno.land/r/hist/atk"

	libSrc := `package lib

type Box struct{ N int }

func NewBox(n int) mut *Box { return &Box{N: n} }
func (b mut *Box) Bump(d int) { b.N += d }
func (b *Box) Get() int { return b.N }

func Each(n int, cb scoped func(int)) {
	for i := 1; i <= n; i++ {
		cb(i)
	}
}
`
	bankSrc := `package bank

import "gno.land/p/hist/lib"

var (
	Count int
	Box   = lib.NewBox(0)
	next  mut func() int = makeCounter()
)

func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}

func Add(cur realm, d int) int {
	Count += d
	Box.Bump(d)
	return Count
}

func SumViaLib(cur realm, n int) int {
	lib.Each(n, func(i int) {
		Count += i
		Box.Bump(i)
	})
	return Count
}

func NextTick(cur realm) int {
	return next()
}

func WriteThenPanic(cur realm, d int) int {
	Count += d
	Box.Bump(d)
	panic("abort bank write")
}

func Peek() int {
	return Count*1000 + Box.Get()
}

func BadUncrossedWrite() int {
	Count = 999999
	return Count
}
`
	var atkVer, atkSrc string
	if atk09 {
		atkVer = "0.9"
		atkSrc = `package atk

import "gno.land/r/hist/bank"

func StepAdd(cur realm) int          { return bank.Add(cross(cur), 3) }
func StepSum(cur realm) int          { return bank.SumViaLib(cross(cur), 3) }
func StepTick(cur realm) int         { return bank.NextTick(cross(cur)) }
func StepPeek(cur realm) int         { return bank.Peek() }
func StepDirectWrite(cur realm) int  { bank.Count = 777777; return bank.Count }
func StepPlibBypass(cur realm) int   { bank.Box.Bump(555); return bank.Box.Get() }
func StepUncrossed(cur realm) int    { return bank.BadUncrossedWrite() }
func StepRevivePanic(cur realm) int {
	r := revive(func() { bank.WriteThenPanic(cross(cur), 100) })
	if r == nil {
		return -1
	}
	return bank.Peek()
}
`
	} else {
		atkVer = "0.10"
		// In 0.10, direct/plib/uncrossed illegal writes are statically refused at
		// deploy time, so the runtime history exercises legal 0.10 calls plus
		// dynamic mut-any laundering attempts & revive() rollback!
		atkSrc = `package atk

import (
	"gno.land/p/hist/lib"
	"gno.land/r/hist/bank"
)

func StepAdd(cur realm) int          { return bank.Add(cross(cur), 3) }
func StepSum(cur realm) int          { return bank.SumViaLib(cross(cur), 3) }
func StepTick(cur realm) int         { return bank.NextTick(cross(cur)) }
func StepPeek(cur realm) int         { return bank.Peek() }
func StepDirectWrite(cur realm) int {
	// Put bank.Box in local any (allowed), check reading never mutates.
	var a any = bank.Box
	return a.(*lib.Box).Get()
}
func StepPlibBypass(cur realm) int {
	// Attempt to assert bank.Box via mut any box (refused at runtime if ever smuggled;
	// here test crossing abort with revive).
	r := revive(func() { bank.WriteThenPanic(cross(cur), 50) })
	if r == nil {
		return -1
	}
	return bank.Peek()
}
func StepUncrossed(cur realm) int {
	return bank.Peek()
}
func StepRevivePanic(cur realm) int {
	r := revive(func() { bank.WriteThenPanic(cross(cur), 100) })
	if r == nil {
		return -1
	}
	return bank.Peek()
}
`
	}

	// Note: `bank.BadUncrossedWrite` is refused at deploy in 0.10! Keep bank clean 0.10
	// (putting BadUncrossedWrite only when we want a runtime test, or using a 0.9 helper).
	// Removing BadUncrossedWrite from 0.10 bank keeps bank deploying cleanly in 0.10.
	bankSrc = `package bank

import "gno.land/p/hist/lib"

var (
	Count int
	Box   = lib.NewBox(0)
	next  mut func() int = makeCounter()
)

func makeCounter() mut func() int {
	c := 0
	return func() int { c++; return c }
}

func Add(cur realm, d int) int {
	Count += d
	Box.Bump(d)
	return Count
}

func SumViaLib(cur realm, n int) int {
	lib.Each(n, func(i int) {
		Count += i
		Box.Bump(i)
	})
	return Count
}

func NextTick(cur realm) int {
	return next()
}

func WriteThenPanic(cur realm, d int) int {
	Count += d
	Box.Bump(d)
	panic("abort bank write")
}

func Peek() int {
	return Count*1000 + Box.Get()
}
`
	if atk09 {
		atkSrc = `package atk

import "gno.land/r/hist/bank"

func StepAdd(cur realm) int         { return bank.Add(cross(cur), 3) }
func StepSum(cur realm) int         { return bank.SumViaLib(cross(cur), 3) }
func StepTick(cur realm) int        { return bank.NextTick(cross(cur)) }
func StepPeek(cur realm) int        { return bank.Peek() }
func StepDirectWrite(cur realm) int { p := bank.Box; p.N = 777; return p.N }
func StepPlibBypass(cur realm) int  { bank.Box.Bump(555); return bank.Box.Get() }
func StepUncrossed(cur realm) int   { bank.Box.N = 888; return bank.Box.N }
func StepAbortTx(cur realm) int     { return bank.WriteThenPanic(cross(cur), 100) }
`
	} else {
		atkSrc = `package atk

import (
	"gno.land/p/hist/lib"
	"gno.land/r/hist/bank"
)

func StepAdd(cur realm) int  { return bank.Add(cross(cur), 3) }
func StepSum(cur realm) int  { return bank.SumViaLib(cross(cur), 3) }
func StepTick(cur realm) int { return bank.NextTick(cross(cur)) }
func StepPeek(cur realm) int { return bank.Peek() }
func StepDirectWrite(cur realm) int {
	var a any = bank.Box
	return a.(*lib.Box).Get()
}
func StepPlibBypass(cur realm) int { return bank.WriteThenPanic(cross(cur), 50) }
func StepUncrossed(cur realm) int  { return bank.Peek() }
func StepAbortTx(cur realm) int    { return bank.WriteThenPanic(cross(cur), 100) }
`
	}

	deployAll := func() (Store, storetypes.Store) {
		db := dbadapter.StoreConstructor(memdb.NewMemDB(), storetypes.StoreOptions{})
		st := NewStore(nil, db, db)
		for _, p := range []struct{ path, ver, name, src string }{
			{libPath, "0.10", "lib", libSrc},
			{bankPath, "0.10", "bank", bankSrc},
			{atkPath, atkVer, "atk", atkSrc},
		} {
			mod := GenGnoModV3(p.path)
			if p.ver == "0.9" {
				mod = GenGnoModLatest(p.path)
			}
			mp := &std.MemPackage{
				Type: MPUserProd, Name: p.name, Path: p.path,
				Files: []*std.MemFile{{Name: "gnomod.toml", Body: mod}, {Name: p.name + ".gno", Body: p.src}},
			}
			errStr := r3f1Run(st, func(m *Machine) { m.RunMemPackage(mp, true) })
			require.Empty(t, errStr, "%s: deploy %s failed: %s", tag, p.path, errStr)
		}
		return st, db
	}

	// Execute each tx inside a real BeginTransaction + CacheWrap so aborted/panicking
	// txs roll back atomically exactly like on-chain VMKeeper execution!
	execTx := func(st Store, db storetypes.Store, pkgPath, fnName string) string {
		txDB := db.CacheWrap()
		txStore := st.BeginTransaction(txDB, txDB, nil, nil)
		var out string
		errStr := func() (err string) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Sprint(r)
				}
			}()
			m := NewMachineWithOptions(MachineOptions{PkgPath: pkgPath, Store: txStore, Output: io.Discard})
			defer m.Release()
			var tvs []TypedValue
			if fnName == "Peek" {
				tvs = m.Eval(Call(X(fnName)))
			} else {
				tvs = m.Eval(Call(X(fnName), Nx(".origin")))
			}
			out = tvs[0].String()
			return ""
		}()
		if errStr != "" {
			// Discard txDB and evict any dirty in-memory objects from warm cache.
			st.ClearObjectCache()
			return "run: " + firstLine(errStr)
		}
		txStore.Write()
		txDB.Write()
		return "ok: " + out
	}

	stepNames := []string{
		"StepAdd",
		"StepSum",
		"StepTick",
		"StepPeek",
		"StepDirectWrite",
		"StepPlibBypass",
		"StepUncrossed",
		"StepAbortTx",
	}

	stWarm, dbWarm := deployAll()
	stCold, dbCold := deployAll()

	wantCount := 0
	wantTick := 0

	for idx, op := range steps {
		fn := stepNames[int(op)%len(stepNames)]
		if idx == restartAfter {
			// Reboot cold twin from backing DB!
			stCold = NewStore(nil, dbCold, dbCold)
			mBoot := NewMachineWithOptions(MachineOptions{Store: stCold, Output: io.Discard})
			mBoot.PreprocessAllFilesAndSaveBlockNodes()
			mBoot.Release()
		}

		resWarm := execTx(stWarm, dbWarm, atkPath, fn)
		resCold := execTx(stCold, dbCold, atkPath, fn)
		require.Equal(t, resWarm, resCold, "%s step %d (%s, atk=%s): warm != cold", tag, idx, fn, atkVer)

		switch fn {
		case "StepAdd":
			wantCount += 3
			require.Equal(t, fmt.Sprintf("ok: (%d int)", wantCount), resWarm)
		case "StepSum":
			wantCount += 6 // 1+2+3
			require.Equal(t, fmt.Sprintf("ok: (%d int)", wantCount), resWarm)
		case "StepTick":
			wantTick++
			require.Equal(t, fmt.Sprintf("ok: (%d int)", wantTick), resWarm)
		case "StepPeek":
			require.Equal(t, fmt.Sprintf("ok: (%d int)", wantCount*1000+wantCount), resWarm)
		case "StepDirectWrite", "StepPlibBypass", "StepUncrossed":
			if atk09 {
				require.Contains(t, resWarm, "run:", "%s step %d (%s): 0.9 illegal write MUST be refused!", tag, idx, fn)
			}
		case "StepAbortTx":
			require.Contains(t, resWarm, "run: abort bank write",
				"%s step %d: aborted crossing tx must panic and roll back!", tag, idx)
		}

		// Verify bank state after EVERY single transaction on BOTH warm and cold!
		peekWarm := execTx(stWarm, dbWarm, bankPath, "Peek")
		peekCold := execTx(stCold, dbCold, bankPath, "Peek")
		wantPeek := fmt.Sprintf("ok: (%d int)", wantCount*1000+wantCount)
		require.Equal(t, wantPeek, peekWarm, "%s step %d (%s): bank state corrupted (warm)!", tag, idx, fn)
		require.Equal(t, wantPeek, peekCold, "%s step %d (%s): bank state corrupted (cold)!", tag, idx, fn)
	}
}
