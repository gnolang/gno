package gnoland

// Does the REAL sponsorship use case fit in a conservative credit window?
//
// The motivating pattern is a paymaster: the realm collects payment in a token,
// then calls PayGas so the user does not pay for gas (they still need an
// account, see TestSponsorshipNeedsSignerAccount). That is the whole point of
// "the realm decides during execution". If it does not fit under a small
// window, the recommendation to activate at a small window is wrong and the
// off-chain co-signer model is the better trust boundary.
//
// This measures the gas that pattern actually consumes end to end: a GRC20-style
// ledger transfer (storage reads + writes on an avl tree) followed by PayGas.
// Each case runs at the window listed with it (its cost rounded up to the next
// million) and fails if it no longer fits; the ADR cites the GRC20 cases for its
// 6M floor.
//
//	go test ./pkg/gnoland/ -run TestSponsorshipUseCaseFitsWindow -v

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/gnoenv"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/db/memdb"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
)

// paymasterRealm is the realistic shape: take payment in a token, then sponsor.
// The ledger is a plain avl tree, which is what a GRC20 balance ledger is, so
// the storage reads and writes are representative rather than synthetic.
const paymasterRealm = `package paymaster

import (
	"chain/runtime"
	"gno.land/p/nt/avl/v0"
)

var balances avl.Tree

func init() {
	// Pre-seed so the transfer path hits real tree reads and writes.
	for i := 0; i < 64; i++ {
		balances.Set(string(rune('a'+i%26))+string(rune('a'+i/26)), int64(1000000))
	}
}

// Sponsor collects payment in the realm's own token ledger, then pays the gas.
// This is the "cheap checks, then early PayGas" shape.
func Sponsor(cur realm, payer string) string {
	// 1. collect payment: read + write the ledger (the "approve/transfer" work)
	v := balances.Get(payer)
	if v == nil {
		panic("no balance")
	}
	bal := v.(int64)
	if bal < 1000 {
		panic("insufficient token balance")
	}
	balances.Set(payer, bal-1000)

	treasury := balances.Get("aa")
	balances.Set("aa", treasury.(int64)+1000)

	// 2. only now commit to paying the user's gas
	runtime.PayGas(5000000, cur)
	return "sponsored"
}
`

// deployExampleTx builds a genesis deploy tx for a package taken from the
// examples tree, so the use case exercises the real avl implementation rather
// than a stand-in.
func deployExampleTx(tb testing.TB, deployer crypto.Address, dir, pkgPath string) std.Tx {
	tb.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(tb, err)
	var files []*std.MemFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".gno") || strings.HasSuffix(e.Name(), "_test.gno") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, e.Name()))
		require.NoError(tb, err)
		files = append(files, &std.MemFile{Name: e.Name(), Body: string(body)})
	}
	files = append(files, &std.MemFile{Name: "gnomod.toml", Body: gnolang.GenGnoModLatest(pkgPath)})
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return std.Tx{
		Msgs:       []std.Msg{vm.NewMsgAddPackage(deployer, pkgPath, files)},
		Fee:        std.Fee{GasWanted: 5e8, GasFee: std.Coin{Amount: 1e6, Denom: "ugnot"}},
		Signatures: []std.Signature{{}},
	}
}

// paygasOnlyRealm is the absolute floor: sponsorship machinery and nothing else.
const paygasOnlyRealm = `package paymaster

import "chain/runtime"

func Sponsor(cur realm, payer string) string {
	runtime.PayGas(5000000, cur)
	return "sponsored"
}
`

// mapLedgerRealm is a lean paymaster: a package-level map as the ledger, no
// external imports. Collect payment, then sponsor.
const mapLedgerRealm = `package paymaster

import "chain/runtime"

var balances = map[string]int64{"ab": 1000000, "aa": 0}

func Sponsor(cur realm, payer string) string {
	bal := balances[payer]
	if bal < 1000 {
		panic("insufficient token balance")
	}
	balances[payer] = bal - 1000
	balances["aa"] += 1000

	runtime.PayGas(5000000, cur)
	return "sponsored"
}
`

// grc20Realm is the REAL use case: an actual GRC20 token from
// p/nt/grc20/v0. The user has approved the paymaster; the paymaster does
// a TransferFrom to collect payment, then sponsors the gas. This is the
// approve/transferFrom paymaster pattern, not an approximation of it.
const grc20Realm = `package paymaster

import (
	"chain/runtime"
	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/seqid/v0"
)

var (
	tok *grc20.Token
	led *grc20.PrivateLedger

	payer    address
	treasury address
)

// Setup runs once before measurement so the token, balance and approval already
// exist; the measured call is the steady-state paymaster path.
func Setup(cur realm, payerAddr string) {
	payer = address(payerAddr)
	treasury = cur.Address()
	tok, led = grc20.NewToken("Test", "TST", 6, seqid.ID(1), cur)
	led.Mint(payer, 1000000)
	// the user approves the paymaster realm to pull payment
	led.Approve(payer, treasury, 1000000)
}

// Sponsor pulls the fee in TST, then commits to paying the user's gas.
func Sponsor(cur realm, _ string) string {
	if err := led.TransferFrom(payer, treasury, treasury, 1000); err != nil {
		panic(err)
	}
	runtime.PayGas(5000000, cur)
	return "sponsored"
}
`

// grc20ApproveInTxRealm is the FIRST-INTERACTION case: a user who cannot pay
// for gas cannot send a separate approve tx, so the approval has to happen
// inside the sponsored tx, before the transfer. The realm also pays the storage
// deposit, which the user could not. The user still needs an account, so the
// test gives them 1ugnot (see TestSponsorshipNeedsSignerAccount).
const grc20ApproveInTxRealm = `package paymaster

import (
	"chain/runtime"
	"gno.land/p/nt/grc20/v0"
	"gno.land/p/nt/seqid/v0"
)

var (
	tok *grc20.Token
	led *grc20.PrivateLedger

	payer    address
	treasury address
)

// Setup only creates the token and funds the user. No approval: that is the
// point of this variant.
func Setup(cur realm, payerAddr string) {
	payer = address(payerAddr)
	treasury = cur.Address()
	tok, led = grc20.NewToken("Test", "TST", 6, seqid.ID(1), cur)
	led.Mint(payer, 1000000)
}

// Sponsor does the whole first interaction in one tx: approve, collect, sponsor.
func Sponsor(cur realm, _ string) string {
	if err := led.Approve(payer, treasury, 1000); err != nil {
		panic(err)
	}
	if err := led.TransferFrom(payer, treasury, treasury, 1000); err != nil {
		panic(err)
	}
	runtime.PayGas(5000000, cur)
	runtime.PayStorage(1000000, cur)
	return "sponsored"
}
`

// TestSponsorshipUseCaseFitsWindow checks that each paymaster pattern is
// admitted at the credit window listed with it, and reports the gas it used.
func TestSponsorshipUseCaseFitsWindow(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		withAVL bool
		withGRC bool
		window  int64 // measured cost rounded up to the next million
		balance int64 // the signer's ugnot; it pays the storage deposit unless the realm does
	}{
		{"paygas-only (floor)", paygasOnlyRealm, false, false, 1_000_000, 1e12},
		{"map ledger + paygas", mapLedgerRealm, false, false, 2_000_000, 1e12},
		{"avl ledger + paygas", paymasterRealm, true, false, 6_000_000, 1e12},
		{"REAL grc20 transferFrom + paygas (approval pre-existing)", grc20Realm, true, true, 6_000_000, 1e12},
		{"REAL grc20 approve + transferFrom + paygas + paystorage (first interaction)", grc20ApproveInTxRealm, true, true, 6_000_000, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			window := tc.window

			opts := TestAppOptions(memdb.NewMemDB())
			opts.AllowZeroFeeTxs = true
			app, err := NewAppWithOptions(opts)
			require.NoError(t, err)
			bapp := app.(*sdk.BaseApp)

			deployer := crypto.AddressFromPreimage([]byte("uc_deployer"))
			priv := ed25519.GenPrivKey()
			addr := priv.PubKey().Address()

			st := DefaultGenState()
			st.Balances = []Balance{
				{Address: deployer, Amount: []std.Coin{{Amount: 1e15, Denom: "ugnot"}}},
				{Address: addr, Amount: []std.Coin{{Amount: tc.balance, Denom: "ugnot"}}},
				{Address: gnolang.DerivePkgCryptoAddr("gno.land/r/uc/paymaster"), Amount: []std.Coin{{Amount: 1e14, Denom: "ugnot"}}},
			}
			ex := filepath.Join(gnoenv.RootDir(), "examples", "gno.land", "p", "nt")
			if tc.withAVL {
				st.Txs = append(st.Txs,
					TxWithMetadata{Tx: deployExampleTx(t, deployer, filepath.Join(ex, "ufmt", "v0"), "gno.land/p/nt/ufmt/v0")},
					TxWithMetadata{Tx: deployExampleTx(t, deployer, filepath.Join(ex, "avl", "v0"), "gno.land/p/nt/avl/v0")},
				)
			}
			if tc.withGRC {
				st.Txs = append(st.Txs,
					TxWithMetadata{Tx: deployExampleTx(t, deployer, filepath.Join(ex, "cford32", "v0"), "gno.land/p/nt/cford32/v0")},
					TxWithMetadata{Tx: deployExampleTx(t, deployer, filepath.Join(ex, "seqid", "v0"), "gno.land/p/nt/seqid/v0")},
					TxWithMetadata{Tx: deployExampleTx(t, deployer, filepath.Join(ex, "grc20", "v0"), "gno.land/p/nt/grc20/v0")},
				)
			}
			st.Txs = append(st.Txs,
				TxWithMetadata{Tx: mustDeployTx(deployer, "gno.land/r/uc/paymaster", "paymaster.gno", tc.src)})
			if tc.withGRC {
				// Genesis call so the token, balance and approval exist before we
				// measure the steady-state paymaster path.
				st.Txs = append(st.Txs, TxWithMetadata{Tx: std.Tx{
					Msgs:       []std.Msg{vm.NewMsgCall(deployer, nil, "gno.land/r/uc/paymaster", "Setup", []string{addr.String()})},
					Fee:        std.Fee{GasWanted: 5e8, GasFee: std.Coin{Denom: "ugnot", Amount: 1e6}},
					Signatures: []std.Signature{{}},
				}})
			}

			bp := defaultBlockParams()
			bp.MaxGasCreditPerTx = window
			r := bapp.InitChain(abci.RequestInitChain{
				Time: time.Now(), ChainID: "uc",
				ConsensusParams: &abci.ConsensusParams{Block: bp}, AppState: st,
			})
			require.True(t, r.IsOK(), "InitChain: %v", r)

			bapp.BeginBlock(abci.RequestBeginBlock{Header: &bft.Header{ChainID: "uc", Height: 1}})
			bapp.EndBlock(abci.RequestEndBlock{})
			bapp.Commit()

			q := bapp.Query(abci.RequestQuery{Path: "auth/accounts/" + addr.String()})
			require.True(t, q.IsOK())
			var acc GnoAccount
			require.NoError(t, amino.UnmarshalJSON(q.Data, &acc))

			tx := std.Tx{
				Msgs: []std.Msg{vm.NewMsgCall(addr, nil, "gno.land/r/uc/paymaster", "Sponsor", []string{"ab"})},
				Fee:  std.Fee{GasWanted: window, GasFee: std.Coin{Denom: "ugnot", Amount: 0}},
			}
			sb, err := tx.GetSignBytes("uc", acc.GetAccountNumber(), 0)
			require.NoError(t, err)
			sig, err := priv.Sign(sb)
			require.NoError(t, err)
			tx.Signatures = []std.Signature{{PubKey: priv.PubKey(), Signature: sig}}

			res := bapp.CheckTx(abci.RequestCheckTx{Tx: amino.MustMarshal(tx)})
			require.True(t, res.IsOK(), "should be admitted at a %dM window: %v | %.200s", window/1_000_000, res.Error, res.Log)
			t.Logf("%-22s gasUsed=%8d  (window %dM)", tc.name, res.GasUsed, window/1_000_000)
		})
	}
}
