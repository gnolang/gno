package vm

import (
	"encoding/json"
	"strings"
	"testing"

	gno "github.com/gnolang/gno/gnovm/pkg/gnolang"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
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
	s, err := env.vmk.QueryCallString(queryCtx(env), path, "Echo", []string{`"); private(); ("`, "1", "2"})
	require.NoError(t, err)
	require.Equal(t, `"); private(); ("`, s)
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
	const prefix = `{"pkg_path":"gno.land/r/test/direct","func":"Who",`
	for _, bad := range []string{
		valid + "{}",
		valid + "!",
		valid + strings.Repeat(" ", maxQueryCallDataBytes),
		prefix + `"send":[]}`,
		strings.Replace(valid, "Who", "private", 1),
		strings.Replace(valid, "Who", "Who()", 1),
		strings.Replace(valid, "Who", "Count", 1),
		strings.Replace(valid, "Who", "Echo", 1),
		strings.Replace(valid, "test", "internal", 1),
		prefix + `"caller":"alice"}`,
		prefix + `"caller":"` + strings.ToUpper(caller) + `"}`,
	} {
		require.Error(t, query(bad).Error)
	}
}
