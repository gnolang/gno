package gnoland_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/integration"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	"github.com/gnolang/gno/tm2/pkg/amino"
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
	cfg.TMConfig.RPC.SimulatePolicy = "no_code"
	n, _ := integration.TestingInMemoryNode(t, log.NewTestingLogger(t), cfg)
	t.Cleanup(func() { require.NoError(t, n.Stop()) })
	query := func(path string, data []byte) error {
		_, err := n.RPCEnvironment().ABCIQuery(&rpctypes.Context{}, path, data, 0, false)
		return err
	}
	for _, path := range []string{"vm/qeval?x", "vm/qeval_json/x"} {
		require.ErrorContains(t, query(path, nil), "rpc.allow_eval_queries")
	}
	for _, path := range []string{"vm/qcall", "vm/qcall_json", "vm/qrender"} {
		require.NoError(t, query(path, []byte("gno.land/r/test/direct:")))
	}
	for _, msg := range []std.Msg{vm.MsgRun{}, vm.MsgAddPackage{}, vm.MsgEnablePackage{}} {
		require.ErrorContains(t, query("/.app/simulate/x", amino.MustMarshal(std.Tx{Msgs: []std.Msg{vm.MsgCall{}, msg}})), "rpc.simulate_policy")
	}
	require.ErrorContains(t, query(".app/simulate", []byte{255}), "rpc.simulate_policy")
	require.NoError(t, query(".app/simulate", amino.MustMarshal(std.Tx{Msgs: []std.Msg{vm.MsgCall{}}})))
}
