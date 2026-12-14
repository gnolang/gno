package gnolang

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTryEvalStatic_RefusesUnsafe pins that tryEvalStatic refuses, without
// evaluating it, an expression whose evaluation could run code: here a call.
// Evaluating this unpreprocessed call would fail with another error.
func TestTryEvalStatic_RefusesUnsafe(t *testing.T) {
	t.Parallel()
	st, pn := newTryEvalStaticTestPkg(t, "tryevalunsafe", "gno.land/r/test/tryevalunsafe")

	_, err := tryEvalStatic(st, pn, pn, Call(Nx("Foo"), Nx("cur")))

	require.ErrorIs(t, err, errStaticEvalUnsafe)
}

// TestIsStaticEvalSafe_FailsClosed pins that isStaticEvalSafe never takes a
// selector on a package for a selector chain on a local name, which it would
// evaluate, when the package name carries only one of the two marks
// preprocessing leaves on it: here the cached *PackageType, without
// ATTR_PACKAGE_PATH.
func TestIsStaticEvalSafe_FailsClosed(t *testing.T) {
	t.Parallel()
	pkg := Nx("pkg")
	pkg.SetAttribute(ATTR_TYPEOF_VALUE, gPackageType)

	require.False(t, isStaticEvalSafe(nil, Sel(pkg, "V")), "pkg.V")
	require.False(t, isStaticEvalSafe(nil, Sel(Sel(pkg, "V"), "M")), "pkg.V.M")

	// The same shapes on a local name are evaluated.
	require.True(t, isStaticEvalSafe(nil, Sel(Nx("v"), "M")), "v.M")
	require.True(t, isStaticEvalSafe(nil, Sel(Sel(Nx("v"), "F"), "M")), "v.F.M")
}
