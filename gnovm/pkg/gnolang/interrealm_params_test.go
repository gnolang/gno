package gnolang_test

import (
	"io"
	"path/filepath"
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/gnovm/pkg/test"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	storetypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

// paramsEnv returns a store with the standard library, a deploy of one-file
// packages at a gno version, and an eval that returns the panic it caught.
func paramsEnv(t *testing.T) (deploy func(name, path, ver, body string), eval func(pkgPath, expr string) ([]gno.TypedValue, any)) {
	t.Helper()
	rootDir, err := filepath.Abs("../../..")
	require.NoError(t, err)
	_, st := test.StoreWithOptions(rootDir, io.Discard, test.StoreOptions{})
	caller := crypto.Bech32Address("g1jg8mtutu9khhfwc4nxmuhcpftf0pajdhfvsqf5")
	ctx := test.Context(caller, "gno.land/r/prm/atk", std.Coins{})
	deploy = func(name, path, ver, body string) {
		t.Helper()
		mp := &std.MemPackage{Type: gno.MPUserProd, Name: name, Path: path, Files: []*std.MemFile{
			{Name: "gnomod.toml", Body: "module = \"" + path + "\"\ngno = \"" + ver + "\"\n"},
			{Name: name + ".gno", Body: "package " + name + "\n" + body},
		}}
		m := gno.NewMachineWithOptions(gno.MachineOptions{Store: st, Output: io.Discard, Context: ctx})
		defer m.Release()
		m.RunMemPackage(mp, true)
	}
	eval = func(pkgPath, expr string) (res []gno.TypedValue, caught any) {
		m := gno.NewMachineWithOptions(gno.MachineOptions{
			PkgPath: pkgPath, Store: st, Output: io.Discard, Context: ctx,
			GasMeter: storetypes.NewGasMeter(100_000_000),
		})
		defer m.Release()
		defer func() { caught = recover() }()
		x := m.MustParseExpr(expr)
		m.MaybeInjectCurForEval(x)
		return m.Eval(x), nil
	}
	return deploy, eval
}

// Code the VM runs read-only or view-only sets no realm param; the realm's
// own crossing code still does, and reading stays allowed.
func TestParamsRefusedReadOnly(t *testing.T) {
	deployV, eval := paramsEnv(t)
	deploy := func(name, path, body string) { deployV(name, path, "0.9", body) }

	deploy("evilp", "gno.land/p/prm/evilp", `
import "chain/params"
type Setter struct{}
func (Setter) Run() { params.SetString("admin", "pwned_iface") }
`)
	deploy("foreign", "gno.land/r/prm/foreign", `
import "chain/params"
func Set() { params.SetString("admin", "pwned_foreign") }
func MakeCallback() func() { return func() { params.SetString("admin", "pwned_cb") } }
`)
	deploy("vic", "gno.land/r/prm/vic", `
import (
	"chain/params"
	"gno.land/r/prm/foreign"
)
type Runner interface{ Run() }
func Init(cur realm) { params.SetString("admin", "owner") }
func Admin(cur realm) string { s, _ := params.GetString("admin"); return s }
func Foreign(cur realm) { foreign.Set() }
func Iface(cur realm, r Runner) { r.Run() }
func Callback(cur realm, cb func()) { cb() }
func ByValue(cur realm) { fn := func() { params.SetString("admin", "pwned_value") }; []func(){fn}[0]() }
func Literal(cur realm) { func() { params.SetString("admin", "owner2") }() }
`)
	deploy("atk", "gno.land/r/prm/atk", `
import (
	"gno.land/p/prm/evilp"
	"gno.land/r/prm/foreign"
	"gno.land/r/prm/vic"
)
func Foreign(cur realm)  { vic.Foreign(cross(cur)) }
func Iface(cur realm)    { vic.Iface(cross(cur), evilp.Setter{}) }
func Callback(cur realm) { vic.Callback(cross(cur), foreign.MakeCallback()) }
func ByValue(cur realm)  { vic.ByValue(cross(cur)) }
`)

	_, caught := eval("gno.land/r/prm/vic", "Init()")
	require.Nil(t, caught)
	for _, a := range []string{"Foreign()", "Iface()", "Callback()", "ByValue()"} {
		_, caught := eval("gno.land/r/prm/atk", a)
		require.NotNil(t, caught, a)
		require.Contains(t, caught.(error).Error(), "read-only code cannot set a realm param", a)
	}
	res, caught := eval("gno.land/r/prm/vic", "Admin()")
	require.Nil(t, caught)
	require.Equal(t, "owner", res[0].GetString())
	_, caught = eval("gno.land/r/prm/vic", "Literal()")
	require.Nil(t, caught, "a literal called in place keeps the writer's mode")
	res, _ = eval("gno.land/r/prm/vic", "Admin()")
	require.Equal(t, "owner2", res[0].GetString())
}

// A 0.10 library function another realm passes as a callback runs read-only
// when the victim calls it by value, as under 0.9 (R2c).
func TestParamsRefusedLibValue10(t *testing.T) {
	deploy, eval := paramsEnv(t)
	deploy("libb", "gno.land/p/prm/libb", "0.10", `
import "chain/params"
func SetParam(k, v string) { params.SetString(k, v) }
`)
	deploy("vicb", "gno.land/r/prm/vicb", "0.10", `
import (
	"chain/params"
	lib "gno.land/p/prm/libb"
)
func UseLib(cur realm) { lib.SetParam("admin", "owner") }
func Each2(cur realm, fn func(string, string)) { fn("admin", "pwned") }
func Admin(cur realm) string { s, _ := params.GetString("admin"); return s }
`)
	deploy("atkb", "gno.land/r/prm/atkb", "0.10", `
import (
	lib "gno.land/p/prm/libb"
	vic "gno.land/r/prm/vicb"
)
func LibFn(cur realm) { vic.Each2(cross(cur), lib.SetParam) }
`)
	_, caught := eval("gno.land/r/prm/vicb", "UseLib()")
	require.Nil(t, caught, "a library function called by name keeps the caller's mode")
	_, caught = eval("gno.land/r/prm/atkb", "LibFn()")
	require.NotNil(t, caught)
	res, _ := eval("gno.land/r/prm/vicb", "Admin()")
	require.Equal(t, "owner", res[0].GetString())
}
