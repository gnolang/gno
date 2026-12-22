package gnoland_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/integration"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	rpctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/std"
)

// TestInMemoryNode_AllowCodeExecutionFalse checks that an in-memory node with
// rpc.allow_code_execution = false refuses every query that runs code.
func TestInMemoryNode_AllowCodeExecutionFalse(t *testing.T) {
	cfg := integration.TestingMinimalNodeConfig(gnoenv.RootDir())
	cfg.TMConfig.RPC.AllowCodeExecution = false
	n, _ := integration.TestingInMemoryNode(t, log.NewTestingLogger(t), cfg)
	t.Cleanup(func() { require.NoError(t, n.Stop()) })

	for _, path := range []string{".app/simulate", "vm/qrender", "vm/qcall", "vm/qcall_json", "vm/qeval", "vm/qeval_json"} {
		_, err := n.RPCEnvironment().ABCIQuery(&rpctypes.Context{}, path, nil, 0, false)
		assert.ErrorContains(t, err, "rpc.allow_code_execution = false", "path %q", path)
	}
}

func TestInMemoryQueryPolicies(t *testing.T) {
	cfg := integration.TestingMinimalNodeConfig(gnoenv.RootDir())
	cfg.TMConfig.RPC.AllowEvalQueries = false
	n, _ := integration.TestingInMemoryNode(t, log.NewTestingLogger(t), cfg)
	t.Cleanup(func() { require.NoError(t, n.Stop()) })
	query := n.RPCEnvironment().ABCIQuery
	for _, path := range []string{"vm/qeval?x", "vm/qeval_json/x"} {
		_, err := query(&rpctypes.Context{}, path, nil, 0, false)
		require.ErrorContains(t, err, "rpc.allow_eval_queries")
	}
	for path, data := range map[string]string{
		"vm/qcall":      `{"pkg_path":"gno.land/r/test/direct","func":"Render","args":[""]}`,
		"vm/qcall_json": `{"pkg_path":"gno.land/r/test/direct","func":"Render","args":[""]}`,
		"vm/qrender":    "gno.land/r/test/direct:",
	} {
		res, err := query(&rpctypes.Context{}, path, []byte(data), 0, false)
		require.NoError(t, err)
		require.NotErrorIs(t, res.Response.Error, std.UnknownRequestError{}, path)
	}
}
