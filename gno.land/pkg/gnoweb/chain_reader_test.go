package gnoweb

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/gnoweb/feature/chainmap"
	"github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	rpchttp "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/client/http"
	rpctypes "github.com/gnolang/gno/tm2/pkg/bft/rpc/lib/types"
)

// renamingCaller forwards to a real node, renaming one ABCI query path, as a
// node without that endpoint would see it.
type renamingCaller struct {
	*rpchttp.Client
	from, to string
}

func (c renamingCaller) SendRequest(ctx context.Context, req rpctypes.RPCRequest) (*rpctypes.RPCResponse, error) {
	var params map[string]any
	if err := json.Unmarshal(req.Params, &params); err == nil {
		if p, ok := params["path"].(string); ok && strings.HasPrefix(p, c.from) {
			params["path"] = c.to + strings.TrimPrefix(p, c.from)
			req.Params, _ = json.Marshal(params)
		}
	}
	return c.Client.SendRequest(ctx, req)
}

// Through a real node and the real client: what a node without
// vm/qpkgmeta_json answers is read as "no such query", so the summary keeps
// its doc and only loses the height.
func TestChainReader_SummaryWithoutPackageMeta(t *testing.T) {
	hc, err := rpchttp.NewClient(sharedNodeRemote(t))
	require.NoError(t, err)

	for _, tc := range []struct {
		name, to   string
		wantHeight int
	}{
		{"node without the query", "vm/qpkgmeta_json_gone", chainmap.UnknownHeight},
		{"node with the query", "vm/qpkgmeta_json", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := client.NewRPCClient(renamingCaller{hc, "vm/qpkgmeta_json", tc.to})
			adapter := NewRPCClientAdapter(newDiscardLogger(), cli, "gno.land", 0)
			s, err := chainReader{client: adapter, domain: "gno.land"}.Summary(context.Background(), "/p/nt/avl/v0")
			require.NoError(t, err)
			require.NotEmpty(t, s.Doc)
			require.Equal(t, tc.wantHeight, s.Height)
		})
	}
}
