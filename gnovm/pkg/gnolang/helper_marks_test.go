package gnolang

import (
	"fmt"
	"io"
	"sort"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

const (
	marksLibPath   = "gno.land/p/demo/tests/marklib"
	marksRealmPath = "gno.land/r/tests/vm/markr"
)

const marksLibSrc = `package marklib

type Holder struct{ F func() }

func (h *Holder) Fire() { h.F() }

func Run(f func()) { f() }

func Store(h *Holder, f func()) { h.F = f }

func RunPanic(f func()) {
	f()
	panic("boom")
}
`

const marksRealmSrc = `package markr

import "gno.land/p/demo/tests/marklib"

var count int

func Count() int { return count }

func Helper() {
	f := func() { count++ }
	f()
}

func Lend() { marklib.Run(func() { count++ }) }

func Loop(n int) {
	for i := 0; i < n; i++ {
		marklib.Run(func() { count++ })
	}
}

func Rec(n int) {
	if n == 0 {
		return
	}
	marklib.Run(func() { count++ })
	Rec(n - 1)
}

func PanicOnce() {
	defer func() { recover() }()
	marklib.RunPanic(func() { count++ })
}

func PanicLoop(n int) {
	for i := 0; i < n; i++ {
		PanicOnce()
	}
}
`

func marksDeploy(t *testing.T, store Store) {
	t.Helper()
	for _, p := range []struct{ name, path, src string }{
		{"marklib", marksLibPath, marksLibSrc},
		{"markr", marksRealmPath, marksRealmSrc},
	} {
		m := NewMachineWithOptions(MachineOptions{Store: store, Output: io.Discard})
		m.RunMemPackage(&std.MemPackage{
			Type:  MPUserProd,
			Name:  p.name,
			Path:  p.path,
			Files: []*std.MemFile{{Name: p.name + ".gno", Body: p.src}},
		}, true)
		m.Release()
	}
}

// marksMarks lists the load-time marks on pkgPath's nodes, keyed by position.
func marksMarks(store Store, pkgPath string) []string {
	pn := store.GetPackageNode(pkgPath)
	var out []string
	for _, fn := range pn.FileSet.Files {
		Transcribe(fn, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
			if stage != TRANS_ENTER {
				return n, TRANS_CONTINUE
			}
			if v := n.GetAttribute(ATTR_LOCAL_HELPER); v != nil {
				out = append(out, fmt.Sprintf("%s %s LOCAL_HELPER=%v", fn.FileName, n.GetSpan(), v))
			}
			if v := n.GetAttribute(ATTR_NONESC_PARAMS); v != nil {
				out = append(out, fmt.Sprintf("%s %s NONESC=%v", fn.FileName, n.GetSpan(), v))
			}
			return n, TRANS_CONTINUE
		})
	}
	sort.Strings(out)
	return out
}

// After a restart the nodes come only from re-preprocessing the stored
// source: no node is read back from the database, and the marks match.
func TestMarksSurviveRestart(t *testing.T) {
	db := memdb.NewMemDB()
	backend := dbadapter.StoreConstructor(db, storetypes.StoreOptions{})
	s1 := NewStore(nil, backend, backend)
	marksDeploy(t, s1)
	before := map[string][]string{}
	for _, p := range []string{marksLibPath, marksRealmPath} {
		before[p] = marksMarks(s1, p)
		t.Logf("%s marks: %v", p, before[p])
	}
	require.Contains(t, fmt.Sprint(before[marksRealmPath]), "LOCAL_HELPER=true")

	s2 := NewStore(nil, backend, backend)
	require.Nil(t, s2.GetBlockNodeSafe(PackageNodeLocation(marksRealmPath)),
		"a node was read back from the database")
	m := NewMachineWithOptions(MachineOptions{Store: s2, Output: io.Discard})
	m.PreprocessAllFilesAndSaveBlockNodes()
	m.Release()
	for _, p := range []string{marksLibPath, marksRealmPath} {
		require.Equal(t, before[p], marksMarks(s2, p), p)
	}
}

func marksCount(t *testing.T, store Store) int64 {
	t.Helper()
	m := NewMachineWithOptions(MachineOptions{PkgPath: marksRealmPath, Store: store, Output: io.Discard})
	defer m.Release()
	return m.Eval(Call(X("Count")))[0].GetInt()
}

// The local-helper control hangs on ATTR_LOCAL_HELPER: with it stripped after a
// restart, calling the local helper runs read-only when static v3 checking is
// disabled and count stays put.
func TestControlsNeedMarks(t *testing.T) {
	prevV3 := EnableInterrealmV3Check
	prevLegacy := enableLegacyByValueReadOnly
	EnableInterrealmV3Check = false
	enableLegacyByValueReadOnly = true
	defer func() {
		EnableInterrealmV3Check = prevV3
		enableLegacyByValueReadOnly = prevLegacy
	}()

	db := memdb.NewMemDB()
	backend := dbadapter.StoreConstructor(db, storetypes.StoreOptions{})
	marksDeploy(t, NewStore(nil, backend, backend))

	for _, strip := range []bool{false, true} {
		s := NewStore(nil, backend, backend)
		m := NewMachineWithOptions(MachineOptions{Store: s, Output: io.Discard})
		m.PreprocessAllFilesAndSaveBlockNodes()
		m.Release()
		if strip {
			for _, p := range []string{marksLibPath, marksRealmPath} {
				for _, fn := range s.GetPackageNode(p).FileSet.Files {
					Transcribe(fn, func(ns []Node, ftype TransField, index int, n Node, stage TransStage) (Node, TransCtrl) {
						if stage == TRANS_ENTER {
							n.SetAttribute(ATTR_LOCAL_HELPER, nil)
						}
						return n, TRANS_CONTINUE
					})
				}
			}
		}
		c0 := marksCount(t, s)
		var r any
		func() {
			defer func() { r = recover() }()
			m := NewMachineWithOptions(MachineOptions{PkgPath: marksRealmPath, Store: s, Output: io.Discard})
			defer m.Release()
			m.Eval(Call(X("Helper")))
		}()
		c1 := marksCount(t, s)
		t.Logf("strip=%v Helper: count %d -> %d, panic: %.120v", strip, c0, c1, r)
		if strip {
			require.Contains(t, fmt.Sprint(r), "read-only", "Helper")
			require.Equal(t, c0, c1, "Helper")
		} else {
			require.Nil(t, r, "Helper")
			require.Equal(t, c0+1, c1, "Helper")
		}
	}
}
