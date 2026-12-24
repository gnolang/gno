package gnolang

import (
	"fmt"
	"testing"

	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/dbadapter"
	stypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// newTryEvalStaticTestPkg returns a store and the *PackageNode of a package
// declaring `func Foo(cur realm)`, ready for static evaluation. pkgName must
// be the last segment of pkgPath.
func newTryEvalStaticTestPkg(t *testing.T, pkgName, pkgPath string) (*defaultStore, *PackageNode) {
	t.Helper()
	return newTryEvalStaticTestPkgBody(t, pkgName, pkgPath, "func Foo(cur realm) {}")
}

// newTryEvalStaticTestPkgBody is newTryEvalStaticTestPkg for a package with
// the given declarations.
func newTryEvalStaticTestPkgBody(t *testing.T, pkgName, pkgPath, decls string) (*defaultStore, *PackageNode) {
	t.Helper()
	db := memdb.NewMemDB()
	tm2 := dbadapter.StoreConstructor(db, stypes.StoreOptions{})
	st := NewStore(nil, tm2, tm2)
	m := NewMachineWithOptions(MachineOptions{PkgPath: pkgPath, Store: st})
	defer m.Release()
	pn, _ := m.RunMemPackage(&std.MemPackage{
		Type:  MPUserProd,
		Name:  pkgName,
		Path:  pkgPath,
		Files: []*std.MemFile{{Name: "a.gno", Body: "package " + pkgName + "\n\n" + decls + "\n"}},
	}, true)
	return st, pn
}

// TestTryEvalStatic_ErrNilOnSuccess pins tryEvalStatic's error contract: err
// must be nil when the expression resolves.
//
// The deferred recover() used to assign err unconditionally, so a successful
// evaluation still returned err = "recovered panic with: <nil>". That made err
// unusable as a success signal: err == nil was reachable only via the
// *ConstExpr early return.
//
// This is not observable from Gno source, because the sole caller's branch was
// inverted in the matching direction and the two bugs cancelled out. This test
// pins the contract directly, so the recover bug cannot be reintroduced alone.
// It does not cover the caller's branch; TestCurCallCheck_ConstExprCallee,
// zrealm_crossrealm17b.gno and interrealm_v2.txtar guard that.
func TestTryEvalStatic_ErrNilOnSuccess(t *testing.T) {
	t.Parallel()
	st, pn := newTryEvalStaticTestPkg(t, "tryeval", "gno.land/r/test/tryeval")

	// A NameExpr for a package-level func, path-resolved against pn. Not a
	// *ConstExpr, so it exercises the throwaway-machine path rather than the
	// early return.
	nx := Preprocess(st, pn, Nx("Foo")).(Expr)
	_, isConst := nx.(*ConstExpr)
	require.False(t, isConst, "must not be a *ConstExpr; that path early-returns and would not exercise the recover")

	tv, err := tryEvalStatic(st, pn, pn, nx)

	require.NoError(t, err, "err must be nil when the expression resolves")
	require.NotNil(t, tv.V, "a resolved func must carry its value")
	require.NotNil(t, tv.GetUnboundFunc(), "expected a *FuncValue for Foo")
}

// TestTryEvalStatic_ErrSetOnFailure is the negative half: an expression that
// cannot be resolved statically must report a non-nil err. The name is not
// preprocessed, so it fails before any evaluation; for a failure during
// evaluation, see TestTryEvalStatic_ErrSetOnEvalFailure.
func TestTryEvalStatic_ErrSetOnFailure(t *testing.T) {
	t.Parallel()
	st, pn := newTryEvalStaticTestPkg(t, "tryevalfail", "gno.land/r/test/tryevalfail")

	// An undeclared name cannot be resolved.
	_, err := tryEvalStatic(st, pn, pn, Nx("Undeclared"))

	require.Error(t, err, "err must be non-nil when the expression cannot resolve")
}

// TestTryEvalStatic_ErrSetOnEvalFailure: a preprocessed expression whose
// evaluation fails must report a non-nil err.
func TestTryEvalStatic_ErrSetOnEvalFailure(t *testing.T) {
	t.Parallel()
	st, pn := newTryEvalStaticTestPkgBody(t, "tryevaliface", "gno.land/r/test/tryevaliface",
		"type Fooer interface{ Foo(cur realm) }\n\nvar fooer Fooer")

	// An interface method has no concrete func until call time.
	x := Preprocess(st, pn, Sel(Nx("fooer"), "Foo")).(Expr)
	_, err := tryEvalStatic(st, pn, pn, x)

	// Match the message: a refusal by isStaticEvalSafe, or the guard against
	// an expression that is not preprocessed, would not cover evaluation.
	require.ErrorContains(t, err, "cannot resolve an interface path at static time")
}

// TestCurCallCheck_ConstExprCallee pins that the static cur-call check covers a
// *ConstExpr callee, which tryEvalStatic returns without evaluating it: a func
// of another realm is rejected, one of the same realm is not.
//
// The callee is put in the AST by hand, because the only *ConstExpr callee
// known to come from Gno source is a nil func, which the check lets through
// (zrealm_crossrealm_curcall_constnil.gno).
func TestCurCallCheck_ConstExprCallee(t *testing.T) {
	t.Parallel()
	const localPath = "gno.land/r/test/constcallee"

	// preprocessCall preprocesses `func Bar(cur realm) { Foo(cur) }` in the
	// package at localPath, with Foo replaced by a *ConstExpr holding the Foo
	// of the package at calleePath.
	preprocessCall := func(t *testing.T, calleeName, calleePath string) {
		t.Helper()
		cst, cpn := newTryEvalStaticTestPkg(t, calleeName, calleePath)
		foo, err := tryEvalStatic(cst, cpn, cpn, Preprocess(cst, cpn, Nx("Foo")).(Expr))
		require.NoError(t, err)

		st, pn := newTryEvalStaticTestPkg(t, "constcallee", localPath)
		m := NewMachineWithOptions(MachineOptions{PkgPath: localPath, Store: st})
		defer m.Release()
		bar := m.MustParseDecls("func Bar(cur realm) { Foo(cur) }")[0].(*FuncDecl)
		call := bar.Body[0].(*ExprStmt).X.(*CallExpr)
		call.Func = toConstExpr(call.Func, foo)
		Preprocess(st, pn, bar)
	}

	t.Run("external", func(t *testing.T) {
		t.Parallel()
		defer func() {
			require.Contains(t, fmt.Sprint(recover()),
				"cannot cur-call to external realm function gno.land/r/test/constext.")
		}()
		preprocessCall(t, "constext", "gno.land/r/test/constext")
	})
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		require.NotPanics(t, func() { preprocessCall(t, "constcallee", localPath) })
	})
}
