package vm

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCurCallCheckGas pins the deploy gas of a package whose cur-call callee
// the preprocess check still evaluates (see isStaticEvalSafe in
// gnovm/pkg/gnolang/preprocess.go). How such a callee is resolved decides what
// a replayed deploy costs, so a value here must only change on purpose. The
// packages differ only in their callee, and between them cover each kind of
// name such a callee can start from: a package-level function or variable, a
// parameter, a local and a captured variable, and an import.
func TestCurCallCheckGas(t *testing.T) {
	env := setupTestEnv()
	addr := crypto.AddressFromPreimage([]byte("addr1"))
	{
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx)
		acc := env.acck.NewAccountWithAddress(ctx, addr)
		env.acck.SetAccount(ctx, acc)
		env.bankk.SetCoins(ctx, addr, initialBalance)
		env.vmk.CommitGnoTransactionStore(ctx)
	}
	deploy := func(pkgPath, body string) (int64, error) {
		files := []*std.MemFile{
			{Name: "a.gno", Body: body},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)},
		}
		gm := types.NewInfiniteGasMeter()
		ctx := env.vmk.MakeGnoTransactionStore(env.ctx.WithGasMeter(gm))
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("panic: %v", r)
				}
			}()
			err = env.vmk.AddPackage(ctx, NewMsgAddPackage(addr, pkgPath, files))
		}()
		if err == nil {
			env.vmk.CommitGnoTransactionStore(ctx)
		}
		return gm.GasConsumed(), err
	}

	_, err := deploy("gno.land/r/test/dep", `package dep

func F(cur realm) {}

type Obj struct{}

func (Obj) Hit(cur realm) {}

func (*Obj) PHit(cur realm) {}
`)
	require.NoError(t, err)

	for i, tc := range []struct {
		name     string
		decls    string // package-level declarations
		call     string // the cur-call in Use
		gas      int64
		rejected bool
	}{
		{"name", "func local(cur realm) {}", "local(cur)", 162014, false},
		{"value method", "type T struct{}\n\nfunc (T) M(cur realm) {}\n\nvar v T", "v.M(cur)", 197004, false},
		{"pointer method, addressable", "type T struct{}\n\nfunc (*T) M(cur realm) {}\n\nvar v T", "v.M(cur)", 199414, false},
		{"pointer variable", "type T struct{}\n\nfunc (*T) M(cur realm) {}\n\nvar p *T", "p.M(cur)", 199139, false},
		{"func field", "type T struct{ F func(cur realm) }\n\nvar s T", "s.F(cur)", 186209, false},
		{"embedded method", "type In struct{}\n\nfunc (*In) M(cur realm) {}\n\ntype Out struct{ *In }\n\nvar o Out", "o.M(cur)", 235612, false},
		{"local variable", "func local(cur realm) {}", "f := local\n\tf(cur)", 172582, false},
		{"pkg.F", "", "dep.F(cur)", 166071, true},
		// Another realm's value type cannot be held here, and a nil pointer's
		// value method does not resolve at deploy: the runtime check rejects it.
		{"value method of another realm's type", "var o *dep.Obj", "o.Hit(cur)", 198403, false},
		{"pointer method of another realm's type", "var o *dep.Obj", "o.PHit(cur)", 186293, true},
		{"package func variable", "func local(cur realm) {}\n\nvar f func(cur realm) = local", "f(cur)", 199196, false},
		{"parameter", "func local(cur realm) {}\n\nfunc Use2(cur realm, g func(cur realm)) { g(cur) }", "Use2(cur, local)", 243580, false},
		{"captured variable", "func local(cur realm) {}", "g := local\n\tfunc() { g(cur) }()", 194853, false},
		{"method on a local", "type T struct{}\n\nfunc (T) M(cur realm) {}", "var v T\n\tv.M(cur)", 194457, false},
		{"method on a parameter", "type T struct{}\n\nfunc (T) M(cur realm) {}\n\nfunc Use2(cur realm, v T) { v.M(cur) }", "Use2(cur, T{})", 249802, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkgName := fmt.Sprintf("c%02d", i)
			src := "package " + pkgName + "\n\n"
			if strings.Contains(tc.decls+tc.call, "dep.") {
				src += "import \"gno.land/r/test/dep\"\n\n"
			}
			src += tc.decls + "\n\nfunc Use(cur realm) {\n\t" + tc.call + "\n}\n"

			gas, err := deploy("gno.land/r/test/"+pkgName, src)

			if tc.rejected {
				require.ErrorContains(t, err, "cannot cur-call to external realm function")
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.gas, gas)
		})
	}
}
