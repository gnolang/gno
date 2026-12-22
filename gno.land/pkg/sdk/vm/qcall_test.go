package vm

import (
	"encoding/json"
	"strings"
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	stypes "github.com/gnolang/gno/tm2/pkg/store/types"
	"github.com/stretchr/testify/require"
)

func TestQueryCall(t *testing.T) {
	const path = "gno.land/r/test/direct"
	env := setupSizeGuardRealm(t, "direct", path, `package direct
var Count int
var Alias = private
var Closure = func() {}
func Who(cur realm) string { Count++; return string(cur.Previous().Address()) }
func Echo(s string, n ...int) string { return s }
func Size(b []byte) int { return cap(b) }
func Number(cur realm, n int) {}
func Float(f float64) {}
func Unsupported(s []int) {}
func Fail() { panic("unexpected slice type in contract arg") }
func private() {}
type failed struct{}
func (failed) Error() string { return "failed" }
func Err(cur realm) error { return failed{} }
func Other() interface{} { return failed{} }
`)
	query := func(data string) abci.ResponseQuery {
		return env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: "vm/qcall", Data: []byte(data)})
	}
	call := func(fn string, args ...string) abci.ResponseQuery {
		data, err := json.Marshal(QueryCallRequest{PkgPath: path, Func: fn, Args: args})
		require.NoError(t, err)
		return query(string(data))
	}
	for _, tc := range []struct{ fn, arg string }{
		{"Number", "x"}, {"Size", "!"}, {"Float", "NaN"}, {"Unsupported", ""},
	} {
		res := call(tc.fn, tc.arg)
		require.IsType(t, InvalidExprError{}, res.Error, res.Log)
		require.Contains(t, res.Log, "argument 0: ")
	}
	res := call("Echo", "", "x")
	require.IsType(t, InvalidExprError{}, res.Error)
	require.Contains(t, res.Log, "argument 1: ")
	res = call("Fail")
	require.IsType(t, abci.StringError(""), res.Error)
	require.Contains(t, res.Log, "unexpected slice type in contract arg")
	t.Run("allocation limit", func(t *testing.T) {
		old := env.vmk.QueryMaxAlloc
		defer func() { env.vmk.QueryMaxAlloc = old }()
		env.vmk.QueryMaxAlloc = 65536
		require.NoError(t, call("Size", "YQ==").Error)
		res := call("Size", strings.Repeat("AAAA", 32768))
		require.IsType(t, abci.StringError(""), res.Error)
		require.Contains(t, res.Log, "allocation limit exceeded")
	})
	t.Run("conversion gas", func(t *testing.T) {
		old := env.vmk.QueryMaxGas
		defer func() { env.vmk.QueryMaxGas = old }()
		// Allow package and signature lookup, then a small allocation.
		_, err := env.vmk.withQueryMachine(queryCtx(env), path, "", func(m *gno.Machine) (string, error) {
			m.LookupPackageFunc("Size").GetType(m.Store)
			env.vmk.QueryMaxGas = m.GasMeter.GasConsumed() + 1000
			return "", nil
		})
		require.NoError(t, err)
		_, err = env.vmk.QueryCall(queryCtx(env), QueryCallRequest{
			PkgPath: path, Func: "Size", Args: []string{strings.Repeat("AAAA", 32768)},
		})
		require.ErrorAs(t, err, new(stypes.OutOfGasError))
		require.Contains(t, err.Error(), "memory allocation")
	})
	caller := crypto.AddressFromPreimage([]byte("new")).String()
	for _, addr := range []string{"", caller} {
		data, err := json.Marshal(QueryCallRequest{PkgPath: path, Func: "Who", Caller: addr})
		require.NoError(t, err)
		res := query(string(data))
		require.NoError(t, res.Error, res.Log)
		require.Equal(t, `("`+addr+`" string)`, string(res.Data))
	}
	count, err := env.vmk.QueryEval(queryCtx(env), path, "Count")
	require.NoError(t, err)
	require.Equal(t, "(0 int)", count)
	s, err := env.vmk.QueryCall(queryCtx(env), QueryCallRequest{PkgPath: path, Func: "Echo", Args: []string{`"); private(); ("`, "1", "2"}})
	require.NoError(t, err)
	require.Equal(t, `("\"); private(); (\"" string)`, s)
	size, err := env.vmk.QueryCall(queryCtx(env), QueryCallRequest{PkgPath: path, Func: "Size", Args: []string{"YQ=="}})
	require.NoError(t, err)
	require.Equal(t, "(1 int)", size)
	for _, fn := range []string{"Err", "Other"} {
		result, err := env.vmk.QueryCallJSON(queryCtx(env), QueryCallRequest{PkgPath: path, Func: fn})
		require.NoError(t, err)
		require.Equal(t, fn == "Err", strings.Contains(result, `"@error":"failed"`), result)
	}
	for _, endpoint := range []string{"vm/qcall", "vm/qcall_json"} {
		t.Run(endpoint, func(t *testing.T) {
			for _, fn := range []string{"Missing", "Alias", "Closure"} {
				data := `{"pkg_path":"gno.land/r/test/direct","func":"` + fn + `"}`
				res := env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: endpoint, Data: []byte(data)})
				require.IsType(t, FuncNotDeclaredError{}, res.Error, fn)
			}
			const prefix = `{"pkg_path":"gno.land/r/test/direct","func":"Echo","args":`
			res := env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: endpoint, Data: []byte(prefix + `[""]}`)})
			require.NoError(t, res.Error, res.Log)
			for _, arg := range []string{`[""],"caller":null`, `[null]`, `["",null]`, `[1]`, `null`} {
				res := env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: endpoint, Data: []byte(prefix + arg + "}")})
				require.IsType(t, InvalidExprError{}, res.Error, arg)
			}
		})
	}
	render := env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: "vm/qrender", Data: []byte(path + ":")})
	require.IsType(t, NoRenderDeclError{}, render.Error)
	const valid = `{"pkg_path":"gno.land/r/test/direct","func":"Who"}`
	escaped := query(strings.Replace(valid, "func", `f\u0075nc`, 1))
	require.NoError(t, escaped.Error, escaped.Log)
	const prefix = `{"pkg_path":"gno.land/r/test/direct","func":"Who",`
	for _, tc := range []struct {
		data string
		want error
	}{
		{"null", InvalidExprError{}},
		{valid + "{}", InvalidExprError{}},
		{valid + "!", InvalidExprError{}},
		{valid + strings.Repeat(" ", maxQueryCallDataBytes), InvalidExprError{}},
		{prefix + `"send":[]}`, InvalidExprError{}},
		{`{"pkg_path":"gno.land/r/test/direct","func":"Echo","args":[""],"PKG_PATH":"gno.land/r/sys/users"}`, InvalidExprError{}},
		{strings.Replace(valid, "pkg_path", "Pkg_Path", 1), InvalidExprError{}},
		{prefix + `"func":"Count"}`, InvalidExprError{}},
		{prefix + `"f\u0075nc":"Who"}`, InvalidExprError{}},
		{prefix + `"args":[],"args":[""]}`, InvalidExprError{}},
		{strings.Replace(valid, "Who", "private", 1), InvalidExprError{}},
		{strings.Replace(valid, "Who", "Who()", 1), InvalidExprError{}},
		{strings.Replace(valid, "Who", "Count", 1), FuncNotDeclaredError{}},
		{strings.Replace(valid, "Who", "Echo", 1), InvalidExprError{}},
		{prefix + `"caller":"alice"}`, std.InvalidAddressError{}},
		{prefix + `"caller":"` + strings.ToUpper(caller) + `"}`, std.InvalidAddressError{}},
	} {
		require.IsType(t, tc.want, query(tc.data).Error, tc.data)
	}
}

func TestQueryRenderShape(t *testing.T) {
	const check = `
	s, ok := path.(string)
	if ok && path == any(s) { return "ok:"+s }
	return "bad"
}`
	for _, tc := range []struct {
		name, decl string
		ok         bool
	}{
		{"any", "func Render(path any) string {" + check, true},
		{"named", "type A any\nfunc Render(path A) string {" + check, true},
		{"empty", "type A interface{}\nfunc Render(path A) string {" + check, true},
		{"alias", "type A = any\nfunc Render(path A) string {" + check, true},
		{"embedded", "func Render(path interface{ any }) string {" + check, true},
		{"cross", "func Render(cur realm, path any) string {" + check, true},
		{"variadic", "func Render(ps ...any) string { path := ps[0]" + check, true},
		{"strings", `func Render(ps ...string) string { return "ok:"+ps[0] }`, true},
		{"namedstring", "type P string\n" + `func Render(p P) string { return "ok:"+string(p) }`, true},
		{"error", `func Render(p error) string { return "" }`, false},
		{"method", `func Render(p interface{ String() string }) string { return "" }`, false},
		{"slice", `func Render(p []any) string { return "" }`, false},
		{"pointer", `func Render(p *any) string { return "" }`, false},
		{"integer", `func Render(p int) string { return "" }`, false},
		{"bytes", `func Render(p []byte) string { return "" }`, false},
		{"arity", `func Render() string { return "" }`, false},
		{"two", `func Render(a,b string) string { return "" }`, false},
		{"crossarity", `func Render(cur realm) string { return "" }`, false},
		{"variable", `var Render = func(p string) string { return "" }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const pkg = "gno.land/r/test/render"
			env := setupSizeGuardRealm(t, "render", pkg, "package render\n"+tc.decl)
			res := env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: "vm/qrender", Data: []byte(pkg + ":42")})
			if tc.ok {
				require.NoError(t, res.Error, res.Log)
				require.Equal(t, "ok:42", string(res.Data))
			} else {
				require.IsType(t, NoRenderDeclError{}, res.Error, res.Log)
			}
		})
	}
}

// Interface parameters and internal paths are qrender's alone. qcall keeps
// MsgCall's argument and path rules.
func TestQueryCallRejectsRenderOnlyShapes(t *testing.T) {
	const src = `func Render(p string) string { return "ok:"+p }
func Take(x any) string { return "" }`
	for pkg, want := range map[string]error{
		"gno.land/r/test/render":            InvalidExprError{},
		"gno.land/r/test/x/internal/render": InvalidPkgPathError{},
	} {
		env := setupSizeGuardRealm(t, "render", pkg, "package render\n"+src)
		query := func(endpoint, data string) abci.ResponseQuery {
			return env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: endpoint, Data: []byte(data)})
		}
		render := query("vm/qrender", pkg+":42")
		require.NoError(t, render.Error, render.Log)
		require.Equal(t, "ok:42", string(render.Data))
		for _, endpoint := range []string{"vm/qcall", "vm/qcall_json"} {
			res := query(endpoint, `{"pkg_path":"`+pkg+`","func":"Take","args":["42"]}`)
			require.IsType(t, want, res.Error, pkg)
		}
	}
}
