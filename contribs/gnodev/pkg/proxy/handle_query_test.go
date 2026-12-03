package proxy

import (
	"testing"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHandleQueryPaths checks that the proxy loads packages for the query
// paths the node serves, and only for those.
func TestHandleQueryPaths(t *testing.T) {
	t.Parallel()

	const pkgPath = "gno.land/r/target/foo"

	tx := std.Tx{Msgs: []std.Msg{vm.NewMsgCall(crypto.Address{}, nil, pkgPath, "Incr", nil)}}
	txBz, err := amino.Marshal(tx)
	require.NoError(t, err)

	served := []struct {
		path string
		data []byte
	}{
		{".app/simulate", txBz},
		{"/.app/simulate", txBz},  // routing drops one leading slash
		{".app/simulate/x", txBz}, // .app reads only the second segment
		{"/.app/simulate/", txBz},
		{"vm/qrender", []byte(pkgPath + ":x")},
		{"vm/qrender?x", []byte(pkgPath + ":x")}, // the vm handler cuts at '?'
		{"vm/qrender/x", []byte(pkgPath + ":x")}, // and reads only the second segment
		{"vm/qfile", []byte(pkgPath + "/foo.gno")},
		{"vm/qfuncs", []byte(pkgPath)},
		{"vm/qdoc", []byte(pkgPath)},
		{"vm/qpkg_json", []byte(pkgPath)},
	}
	for _, tc := range served {
		upaths := make(uniqPaths)
		require.NoError(t, handleQuery(tc.path, tc.data, upaths), "path %q", tc.path)
		assert.Equal(t, []string{pkgPath}, upaths.list(), "path %q", tc.path)
	}

	// The node rejects these, so the proxy must not load anything for them.
	rejected := []string{
		"",
		"/",
		".app",
		".app/simulatex",
		".app/simulate?x", // .app does not cut at '?'
		"//.app/simulate", // routed to the empty name
		"/vm/qrender",     // the vm handler parses the raw path
		"//vm/qrender",
		"vm",
		"vm/",
		"vm/qrenderx",
		"vmx/qrender",
	}
	for _, path := range rejected {
		upaths := make(uniqPaths)
		assert.Error(t, handleQuery(path, txBz, upaths), "path %q", path)
		assert.Empty(t, upaths, "path %q", path)
	}
}
