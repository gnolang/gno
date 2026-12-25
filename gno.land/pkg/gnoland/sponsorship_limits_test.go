package gnoland

// Known limits of 0-fee sponsorship, pinned so that a change to either one is
// noticed. Both are described in the ADRs of #5382.

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/gno.land/pkg/sdk/vm"
	"github.com/gnolang/gno/gnovm/pkg/gnolang"
	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/sdk/bank"
	"github.com/gnolang/gno/tm2/pkg/std"
)

func (e *loadEnv) balance(tb testing.TB, addr crypto.Address) int64 {
	tb.Helper()
	q := e.app.Query(abci.RequestQuery{Path: "bank/balances/" + addr.String()})
	require.True(tb, q.IsOK(), "balance query: %v", q)
	var res string
	require.NoError(tb, amino.UnmarshalJSON(q.Data, &res))
	coins, err := std.ParseCoins(res)
	require.NoError(tb, err)
	return coins.AmountOf("ugnot")
}

// deliverBlock commits a block holding txs, all of which must succeed, and
// returns the gas they used.
func (e *loadEnv) deliverBlock(tb testing.TB, height int64, txs ...bft.Tx) (gasUsed int64) {
	tb.Helper()
	e.app.BeginBlock(abci.RequestBeginBlock{Header: &bft.Header{ChainID: e.chainID, Height: height}})
	for _, tx := range txs {
		res := e.app.DeliverTx(abci.RequestDeliverTx{Tx: tx})
		require.True(tb, res.IsOK(), "DeliverTx: %v | %.300s", res.Error, res.Log)
		gasUsed += res.GasUsed
	}
	e.app.EndBlock(abci.RequestEndBlock{Height: height})
	e.app.Commit()
	return gasUsed
}

// TestSponsorshipReservesWindowPaysForGasUsed: a sponsored tx takes the whole
// credit window of the block's gas, and its sponsor pays only for the gas used.
// Ten calls that do nothing but PayGas fill a 100M block at a 10M window and
// keep out a fee-paying tx that arrived after them.
func TestSponsorshipReservesWindowPaysForGasUsed(t *testing.T) {
	t.Parallel()

	const (
		blockGas = 100_000_000
		window   = 10_000_000
		n        = blockGas / window
	)
	env := setupLoadEnv(t, window, n+1)
	mp, done := env.mempool(t)
	defer done()

	admit := func(tx []byte) {
		var r abci.ResponseCheckTx
		require.NoError(t, mp.CheckTx(tx, func(res abci.Response) { r = res.(abci.ResponseCheckTx) }))
		require.True(t, r.IsOK(), "CheckTx: %v | %.300s", r.Error, r.Log)
	}
	for i := range n {
		// The gas a sponsored tx declares is ignored: it reserves the window.
		admit(env.signedCall(t, i, "gno.land/r/bench/sponsor", "Idle", 1_000_000))
	}
	payer := env.signers[n]
	payerAddr := payer.PubKey().Address()
	send := bank.NewMsgSend(payerAddr, payerAddr, std.Coins{{Denom: "ugnot", Amount: 1}})
	feeTx := env.signedTx(t, payer, env.accNums[n], send, 2_000_000, 2_000)
	admit(feeTx)

	txs := mp.ReapMaxBytesMaxGas(-1, blockGas)
	require.Len(t, txs, n)
	require.NotContains(t, txs, bft.Tx(feeTx))

	sponsor := gnolang.DerivePkgCryptoAddr("gno.land/r/bench/sponsor")
	before := env.balance(t, sponsor)
	gasUsed := env.deliverBlock(t, 2, txs...)
	paid := before - env.balance(t, sponsor)
	t.Logf("%d sponsored txs reserve %d gas, use %d, and the sponsor pays %dugnot", n, blockGas, gasUsed, paid)

	const reservationFee = blockGas / 1000 // initGasPrice is 1ugnot/1000gas
	require.Positive(t, paid)
	require.Less(t, paid*10, int64(reservationFee))
}

// TestSponsorshipNeedsSignerAccount: the ante refuses a signer that has no
// account before any realm runs, so no sponsor can pay for a key that never
// received a coin. One ugnot is enough, and the signer keeps it.
func TestSponsorshipNeedsSignerAccount(t *testing.T) {
	t.Parallel()

	const window = 10_000_000
	env := setupLoadEnv(t, window, 1)

	fresh := ed25519.GenPrivKey()
	addr := fresh.PubKey().Address()
	call := vm.NewMsgCall(addr, nil, "gno.land/r/bench/sponsor", "Idle", nil)

	res := env.app.CheckTx(abci.RequestCheckTx{Tx: env.signedTx(t, fresh, 0, call, window, 0)})
	require.IsType(t, std.UnknownAddressError{}, res.Error, "log: %.300s", res.Log)

	from := env.signers[0]
	send := bank.NewMsgSend(from.PubKey().Address(), addr, std.Coins{{Denom: "ugnot", Amount: 1}})
	env.deliverBlock(t, 2, env.signedTx(t, from, env.accNums[0], send, 3_000_000, 3_000))

	tx := env.signedTx(t, fresh, env.accountNumber(t, addr), call, window, 0)
	res = env.app.CheckTx(abci.RequestCheckTx{Tx: tx})
	require.True(t, res.IsOK(), "CheckTx: %v | %.300s", res.Error, res.Log)
	env.deliverBlock(t, 3, tx)
	require.Equal(t, int64(1), env.balance(t, addr))
}
