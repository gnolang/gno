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
func Who(cur realm) string { Count++; return string(cur.Previous().Address()) }
func Echo(s string, n ...int) string { return s }
func Size(b []byte) int { return cap(b) }
func private() {}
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
	const valid = `{"pkg_path":"gno.land/r/test/direct","func":"Who"}`
	for _, bad := range []string{valid + "{}", valid + "!", valid + strings.Repeat(" ", maxQueryCallDataBytes), valid[:len(valid)-1] + `,"send":[]}`, strings.Replace(valid, "Who", "private", 1), strings.Replace(valid, "Who", "Who()", 1), strings.Replace(valid, "Who", "Count", 1), strings.Replace(valid, "Who", "Echo", 1), strings.Replace(valid, "test", "internal", 1), valid[:len(valid)-1] + `,"caller":"alice"}`, valid[:len(valid)-1] + `,"caller":"` + strings.ToUpper(caller) + `"}`} {
		require.Error(t, query(bad).Error)
	}
}
