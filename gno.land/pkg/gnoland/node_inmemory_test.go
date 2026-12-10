package gnoland_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/integration"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	rpctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
)

// TestInMemoryNode_AllowCodeExecutionFalse checks that an in-memory node with
// rpc.allow_code_execution = false refuses every query that runs code.
func TestInMemoryNode_AllowCodeExecutionFalse(t *testing.T) {
	cfg := integration.TestingMinimalNodeConfig(gnoenv.RootDir())
	cfg.TMConfig.RPC.AllowCodeExecution = false
	n, _ := integration.TestingInMemoryNode(t, log.NewTestingLogger(t), cfg)
	t.Cleanup(func() { require.NoError(t, n.Stop()) })

	for _, path := range []string{".app/simulate", "vm/qrender", "vm/qeval", "vm/qeval_json"} {
		_, err := n.RPCEnvironment().ABCIQuery(&rpctypes.Context{}, path, nil, 0, false)
		assert.ErrorContains(t, err, "rpc.allow_code_execution = false", "path %q", path)
	}
}

// TestInMemoryNode_QueryTimeout checks that an in-memory node stops a query at
// application.query_timeout, as a node from gnoland start does, rather than at
// the timeout derived from the query gas budget.
func TestInMemoryNode_QueryTimeout(t *testing.T) {
	cfg := integration.TestingMinimalNodeConfig(gnoenv.RootDir())
	cfg.TMConfig.Application.QueryTimeout = 42 * time.Second
	n, _ := integration.TestingInMemoryNode(t, log.NewTestingLogger(t), cfg)
	t.Cleanup(func() { require.NoError(t, n.Stop()) })

	assert.Equal(t, 42*time.Second, n.Config().LocalApp.(*sdk.BaseApp).QueryTimeout())
}
