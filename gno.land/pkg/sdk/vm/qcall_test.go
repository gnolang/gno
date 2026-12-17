package vm

import (
	"encoding/json"
	"strings"
	"testing"

	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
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
func private() {}
type failed struct{}
func (failed) Error() string { return "failed" }
func Err(cur realm) error { return failed{} }
func Other() interface{} { return failed{} }
`)
	query := func(data string) abci.ResponseQuery {
		return env.vmh.Query(queryCtx(env), abci.RequestQuery{Path: "vm/qcall", Data: []byte(data)})
	}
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
				require.IsType(t, InvalidExprError{}, res.Error, fn)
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
