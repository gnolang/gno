package proxy_test

import (
	"context"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnolang/gno/contribs/gnodev/pkg/proxy"
	"github.com/gnolang/gno/gno.land/pkg/gnoland"
	"github.com/gnolang/gno/gno.land/pkg/integration"
	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/bft/rpc/client"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/log"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProxy(t *testing.T) {
	const targetPath = "gno.land/r/target/foo"

	pkg := std.MemPackage{
		Name: "foo",
		Path: targetPath,
		Files: []*std.MemFile{
			{
				Name: "foo.gno",
				Body: `package foo

func Render(_ string) string { return "foo" }

var i int

func Incr(cur realm) {
        i++
}
`,
			},
		},
	}
	pkg.SetFile("gnomod.toml", gnolang.GenGnoModLatest(pkg.Path))
	pkg.Sort()

	rootdir := gnoenv.RootDir()
	cfg := integration.TestingMinimalNodeConfig(rootdir)
	logger := log.NewTestingLogger(t)

	tmp := t.TempDir()
	sock := filepath.Join(tmp, "node.sock")
	addr, err := net.ResolveUnixAddr("unix", sock)
	require.NoError(t, err)

	// Create proxy
	interceptor, err := proxy.NewPathInterceptor(logger, addr)
	require.NoError(t, err)
	defer interceptor.Close()
	cfg.TMConfig.RPC.ListenAddress = interceptor.ProxyAddress()
	cfg.SkipGenesisSigVerification = true

	// Setup genesis
	privKey := secp256k1.GenPrivKey()
	cfg.Genesis.AppState = integration.GenerateTestingGenesisState(privKey, pkg)
	creator := privKey.PubKey().Address()

	integration.TestingInMemoryNode(t, logger, cfg)
	pathChan := make(chan []string, 1)
	interceptor.HandlePath(func(paths ...string) {
		pathChan <- paths
	})

	var seq uint64

	t.Run("valid_vm_query", func(t *testing.T) {
		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)

		res, err := cli.ABCIQuery(context.Background(), "vm/qrender", []byte(targetPath+":\n"))
		require.NoError(t, err)
		assert.Nil(t, res.Response.Error)

		select {
		case paths := <-pathChan:
			require.Len(t, paths, 1)
			assert.Equal(t, []string{targetPath}, paths)
		default:
			t.Fatal("paths not captured")
		}
	})

	t.Run("vm_query_path_forms", func(t *testing.T) {
		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)

		for _, qpath := range []string{"vm/qrender?x", "vm/qrender/x"} {
			res, err := cli.ABCIQuery(context.Background(), qpath, []byte(targetPath+":\n"))
			require.NoError(t, err, qpath)
			assert.Nil(t, res.Response.Error, qpath)

			select {
			case paths := <-pathChan:
				assert.Equal(t, []string{targetPath}, paths, qpath)
			default:
				t.Fatalf("paths not captured for %q", qpath)
			}
		}
	})

	t.Run("valid_vm_query_file", func(t *testing.T) {
		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)

		res, err := cli.ABCIQuery(context.Background(), "vm/qfile", []byte(path.Join(targetPath, "foo.gno")))
		require.NoError(t, err)
		assert.Nil(t, res.Response.Error)

		select {
		case paths := <-pathChan:
			require.Len(t, paths, 1)
			assert.Equal(t, []string{targetPath}, paths)
		default:
			t.Fatal("paths not captured")
		}
	})

	t.Run("valid_vm_query_doc", func(t *testing.T) {
		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)

		res, err := cli.ABCIQuery(context.Background(), "vm/qdoc", []byte(targetPath))
		require.NoError(t, err)
		assert.Nil(t, res.Response.Error)

		select {
		case paths := <-pathChan:
			assert.Equal(t, []string{targetPath}, paths)
		default:
			t.Fatal("paths not captured")
		}
	})

	t.Run("simulate_tx_paths", func(t *testing.T) {
		// Build transaction with multiple messages
		var tx std.Tx
		// No coins attached: this test is about capturing package paths,
		// and Incr has no notion of being paid. MsgCall now rejects coins
		// that the called function never reads, because they would be
		// stranded in its address.
		tx.Fee = std.Fee{GasWanted: 5e6, GasFee: std.Coin{Amount: 1e6, Denom: "ugnot"}}
		tx.Msgs = []std.Msg{
			vm.NewMsgCall(creator, nil, targetPath, "Incr", nil),
			vm.NewMsgCall(creator, nil, targetPath, "Incr", nil),
			vm.NewMsgCall(creator, nil, targetPath, "Incr", nil),
		}

		bytes, err := tx.GetSignBytes(cfg.Genesis.ChainID, 0, seq)
		seq++

		require.NoError(t, err)
		signature, err := privKey.Sign(bytes)
		require.NoError(t, err)
		tx.Signatures = []std.Signature{{PubKey: privKey.PubKey(), Signature: signature}}

		bz, err := amino.Marshal(tx)
		require.NoError(t, err)

		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)

		res, err := cli.BroadcastTxCommit(context.Background(), types.Tx(bz))
		require.NoError(t, err)
		if !assert.NoError(t, res.CheckTx.Error) {
			t.Logf("log: %v", res.CheckTx.Log)
		}
		if !assert.NoError(t, res.DeliverTx.Error) {
			t.Logf("log: %v", res.DeliverTx.Log)
		}

		select {
		case paths := <-pathChan:
			require.Len(t, paths, 1)
			assert.Equal(t, []string{targetPath}, paths)
		default:
			t.Fatal("paths not captured")
		}
	})

	t.Run("simulate_leading_slash", func(t *testing.T) {
		var tx std.Tx
		tx.Fee = std.Fee{GasWanted: 5e6, GasFee: std.Coin{Amount: 1e6, Denom: "ugnot"}}
		tx.Msgs = []std.Msg{vm.NewMsgCall(creator, nil, targetPath, "Incr", nil)}

		bytes, err := tx.GetSignBytes(cfg.Genesis.ChainID, 0, seq)
		require.NoError(t, err)
		signature, err := privKey.Sign(bytes)
		require.NoError(t, err)
		tx.Signatures = []std.Signature{{PubKey: privKey.PubKey(), Signature: signature}}

		bz, err := amino.Marshal(tx)
		require.NoError(t, err)

		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)

		res, err := cli.ABCIQuery(context.Background(), "/.app/simulate", bz)
		require.NoError(t, err)
		require.Nil(t, res.Response.Error)
		var result sdk.Result
		require.NoError(t, amino.Unmarshal(res.Response.Value, &result))
		assert.NoError(t, result.Error, "the node ran the simulation")

		select {
		case paths := <-pathChan:
			assert.Equal(t, []string{targetPath}, paths)
		default:
			t.Fatal("paths not captured")
		}
	})

	t.Run("add_pkg", func(t *testing.T) {
		const barPath = "gno.land/r/target/bar"
		files := []*std.MemFile{
			{
				Name: "bar.gno",
				Body: `package bar
import foo "` + targetPath + `"

func Render(_ string) string { return foo.Render("bar") }`,
			},
			{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(barPath)},
		}

		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)
		defer cli.Close()

		// Build transaction
		var tx std.Tx
		tx.Fee = std.Fee{GasWanted: 5e6, GasFee: std.Coin{Amount: 1e6, Denom: "ugnot"}}
		tx.Msgs = []std.Msg{
			vm.NewMsgAddPackage(creator, barPath, files),
		}

		bytes, err := tx.GetSignBytes(cfg.Genesis.ChainID, 0, seq)
		seq++

		require.NoError(t, err)
		signature, err := privKey.Sign(bytes)
		require.NoError(t, err)
		tx.Signatures = []std.Signature{{PubKey: privKey.PubKey(), Signature: signature}}

		bz, err := amino.Marshal(tx)
		require.NoError(t, err)

		res, err := cli.BroadcastTxCommit(context.Background(), types.Tx(bz))
		require.NoError(t, err)
		if !assert.NoError(t, res.CheckTx.Error) {
			t.Logf("logs: %s", res.CheckTx.Log)
		}
		if !assert.NoError(t, res.DeliverTx.Error) {
			t.Logf("logs: %s", res.DeliverTx.Log)
		}

		select {
		case paths := <-pathChan:
			require.Len(t, paths, 1)
			assert.Equal(t, []string{targetPath}, paths)
		case <-time.After(time.Second):
			t.Fatal("paths not captured")
		}
	})

	t.Run("websocket_forward", func(t *testing.T) {
		// For now simply try to connect and upgrade the connection
		// XXX: fully support ws

		conn, err := net.Dial(addr.Network(), addr.String())
		require.NoError(t, err)
		defer conn.Close()

		// Send WebSocket handshake
		req, _ := http.NewRequest("GET", "http://"+interceptor.TargetAddress(), nil)
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Connection", "Upgrade")
		err = req.Write(conn)
		require.NoError(t, err)
	})

	t.Run("invalid_query_data", func(t *testing.T) {
		// Making a valid call but not supported by the proxy
		// should succeed
		query := "auth/accounts/" + creator.String()

		cli, err := client.NewHTTPClient(interceptor.TargetAddress())
		require.NoError(t, err)
		defer cli.Close()

		res, err := cli.ABCIQuery(context.Background(), query, []byte{})
		require.NoError(t, err)
		require.NoError(t, res.Response.Error)

		var qret struct {
			BaseAccount std.BaseAccount
			Attributes  uint64 `json:"attributes"` // GnoAccount extension
		}
		err = amino.UnmarshalJSON(res.Response.Data, &qret)
		require.NoError(t, err)
		assert.Equal(t, qret.BaseAccount.Address, creator)

		select {
		case paths := <-pathChan:
			require.FailNowf(t, "should not catch a path", "catched: %+v", paths)
		default:
		}
	})
}

// TestProxyQuerySurvivesNodeRestart reproduces the lazy loading bug:
// when a PathHandler triggers a node reload (stop old node + start new node),
// the query that triggered it must still get a valid response.
// With the old TCP proxy, the persistent outConn died during reload
// and the response was lost.
func TestProxyRestart(t *testing.T) {
	const targetPath = "gno.land/r/target/foo"

	pkg := std.MemPackage{
		Name: "foo",
		Path: targetPath,
		Files: []*std.MemFile{
			{
				Name: "foo.gno",
				Body: `package foo

func Render(_ string) string { return "foo" }
`,
			},
		},
	}
	pkg.SetFile("gnomod.toml", gnolang.GenGnoModLatest(pkg.Path))
	pkg.Sort()

	rootdir := gnoenv.RootDir()
	cfg := integration.TestingMinimalNodeConfig(rootdir)
	logger := log.NewTestingLogger(t)

	tmp := t.TempDir()
	sock := filepath.Join(tmp, "node.sock")
	addr, err := net.ResolveUnixAddr("unix", sock)
	require.NoError(t, err)

	// Create proxy
	interceptor, err := proxy.NewPathInterceptor(logger, addr)
	require.NoError(t, err)
	defer interceptor.Close()
	cfg.TMConfig.RPC.ListenAddress = interceptor.ProxyAddress()
	cfg.SkipGenesisSigVerification = true

	// Setup genesis
	privKey := secp256k1.GenPrivKey()
	cfg.Genesis.AppState = integration.GenerateTestingGenesisState(privKey, pkg)

	// Start the initial node
	node, _ := integration.TestingInMemoryNode(t, logger, cfg)

	// Register a handler that restarts the node (simulating devNode.Reload)
	restarted := make(chan struct{}, 1)
	interceptor.HandlePath(func(paths ...string) {
		// Stop the current node — this kills the RPC server
		require.NoError(t, node.Stop())

		// Start() rewrote this with the port the stopped node got, so ask for a
		// free one again. The RPC address is the one the restart has to keep,
		// since the proxy forwards there.
		cfg.TMConfig.P2P.ListenAddress = "tcp://127.0.0.1:0"

		// Start a fresh node on the same RPC address
		newNode, err := gnoland.NewInMemoryNode(logger, cfg)
		require.NoError(t, err)
		require.NoError(t, newNode.Start())
		select {
		case <-newNode.Ready():
		case <-time.After(10 * time.Second):
			t.Fatal("node didn't become ready after restart")
		}
		node = newNode
		t.Cleanup(func() { newNode.Stop() })

		restarted <- struct{}{}
	})

	cli, err := client.NewHTTPClient(interceptor.TargetAddress())
	require.NoError(t, err)

	// This query triggers the handler which restarts the node mid-request.
	// With the HTTP reverse proxy, the forward happens AFTER the restart,
	// so it connects to the new node and succeeds.
	res, err := cli.ABCIQuery(context.Background(), "vm/qrender", []byte(targetPath+":\n"))
	require.NoError(t, err, "query must succeed even after node restart")
	assert.Nil(t, res.Response.Error)

	select {
	case <-restarted:
		// Good — handler restarted the node before the query was forwarded
	default:
		t.Fatal("handler was not called")
	}
}
