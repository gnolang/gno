package auth

import (
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	bft "github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	tu "github.com/gnolang/gno/tm2/pkg/sdk/testutils"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// run the tx through the anteHandler and ensure its valid
func checkValidTx(t *testing.T, anteHandler sdk.AnteHandler, ctx sdk.Context, tx std.Tx, simulate bool) {
	t.Helper()

	_, result, abort := anteHandler(ctx, tx, simulate)
	require.Equal(t, "", result.Log)
	require.False(t, abort)
	require.Nil(t, result.Error)
	require.True(t, result.IsOK())
}

// run the tx through the anteHandler and ensure it fails with the given code
func checkInvalidTx(t *testing.T, anteHandler sdk.AnteHandler, ctx sdk.Context, tx std.Tx, simulate bool, err abci.Error) {
	t.Helper()

	newCtx, result, abort := anteHandler(ctx, tx, simulate)
	require.True(t, abort)

	require.Equal(t, reflect.TypeOf(err), reflect.TypeOf(sdk.ABCIError(result.Error)), fmt.Sprintf("Expected %v, got %v", err, result))

	if reflect.TypeOf(err) == reflect.TypeFor[std.OutOfGasError]() {
		// GasWanted set correctly
		require.Equal(t, tx.Fee.GasWanted, result.GasWanted, "Gas wanted not set correctly")
		require.True(t, result.GasUsed > result.GasWanted, "GasUsed not greated than GasWanted")
		// Check that context is set correctly
		require.Equal(t, result.GasUsed, newCtx.GasMeter().GasConsumed(), "Context not updated correctly")
	}
}

func defaultAnteOptions() AnteOptions {
	return AnteOptions{
		VerifyGenesisSignatures: true,
	}
}

// Test various error cases in the AnteHandler control flow.
func TestAnteHandlerSigErrors(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	ctx := env.ctx
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()
	priv3, _, addr3 := tu.KeyTestPubAddr()

	// msg and signatures
	var tx std.Tx
	msg1 := tu.NewTestMsg(addr1, addr2)
	msg2 := tu.NewTestMsg(addr1, addr3)
	fee := tu.NewTestFee()

	msgs := []std.Msg{msg1, msg2}

	// test no signatures
	privs, accNums, seqs := []crypto.PrivKey{}, []uint64{}, []uint64{}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accNums, seqs, fee)

	// tx.GetSigners returns addresses in correct order: addr1, addr2, addr3
	expectedSigners := []crypto.Address{addr1, addr2, addr3}
	require.Equal(t, expectedSigners, tx.GetSigners())

	// Check no signatures fails
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.NoSignaturesError{})

	// test num sigs dont match GetSigners
	privs, accNums, seqs = []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accNums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// test an unrecognized account
	privs, accNums, seqs = []crypto.PrivKey{priv1, priv2, priv3}, []uint64{0, 1, 2}, []uint64{0, 0, 0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accNums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnknownAddressError{})

	// save the first account, but second is still unrecognized
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(std.Coins{fee.GasFee})
	env.acck.SetAccount(ctx, acc1)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnknownAddressError{})
}

// A signature's public key is optional once its account has stored one, and
// the sign payload does not include it, so a relayer could strip it and
// restate the tx under a new hash. The ante handler refuses a signature
// without one before any fee or sequence change, except in simulation and at
// genesis.
func TestAnteHandlerRequiresSignaturePubKey(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	priv, _, addr := tu.KeyTestPubAddr()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc)
	msgs := []std.Msg{tu.NewTestMsg(addr)}
	fee := tu.NewTestFee()
	privs, accnums := []crypto.PrivKey{priv}, []uint64{acc.GetAccountNumber()}
	signed := func(seq uint64) std.Tx {
		return tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, []uint64{seq}, fee)
	}
	strip := func(tx std.Tx) std.Tx {
		tx.Signatures = []std.Signature{{Signature: tx.Signatures[0].Signature}}
		return tx
	}

	// The first tx stores the account's key.
	checkValidTx(t, anteHandler, ctx, signed(0), false)

	// A relayed copy of the next one with its key stripped is refused, and
	// takes no sequence: the signed original still goes through.
	checkInvalidTx(t, anteHandler, ctx, strip(signed(1)), false, std.InvalidPubKeyError{})
	checkValidTx(t, anteHandler, ctx, signed(1), false)

	// Simulation and genesis replay may leave the key out.
	checkValidTx(t, anteHandler, ctx, strip(signed(2)), true)
	checkValidTx(t, anteHandler, ctx.WithValue(GenesisReplayKey{}, true), strip(signed(3)), false)
}

// The same rewrite as TestSessionRewrittenPubKey, on a master account: a valid
// signature with another key in its PubKey verifies under the stored key, so
// only the key-mismatch check refuses it.
func TestAnteHandlerRewrittenPubKey(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	priv, _, addr := tu.KeyTestPubAddr()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc)
	msgs := []std.Msg{tu.NewTestMsg(addr)}
	privs, accnums := []crypto.PrivKey{priv}, []uint64{acc.GetAccountNumber()}
	signed := func(seq uint64) std.Tx {
		return tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, []uint64{seq}, tu.NewTestFee())
	}
	_, otherPub, _ := tu.KeyTestPubAddr()

	// The first tx stores the account's key. A copy of the next one naming
	// another key is refused, and the signed original still goes through.
	checkValidTx(t, anteHandler, ctx, signed(0), false)
	tx := signed(1)
	tx.Signatures[0].PubKey = otherPub
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})
	checkValidTx(t, anteHandler, ctx, signed(1), false)
}

// Every signature must send its key, not only the first signer's.
func TestAnteHandlerRequiresEverySignaturePubKey(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	env.acck.SetAccount(ctx, acc2)
	msgs := []std.Msg{tu.NewTestMsg(addr1, addr2)}
	privs := []crypto.PrivKey{priv1, priv2}
	accnums := []uint64{acc1.GetAccountNumber(), acc2.GetAccountNumber()}
	signed := func(seq uint64) std.Tx {
		return tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, []uint64{seq, seq}, tu.NewTestFee())
	}

	// The first tx stores both keys. A copy of the next one with the second
	// signer's key stripped is refused, and the signed original still goes
	// through.
	checkValidTx(t, anteHandler, ctx, signed(0), false)
	tx := signed(1)
	tx.Signatures[1].PubKey = nil
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})
	checkValidTx(t, anteHandler, ctx, signed(1), false)
}

// Test logic around account number checking with one signer and many signers.
func TestAnteHandlerAccountNumbers(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc1.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	acc2.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)

	// msg and signatures
	var tx std.Tx
	msg := tu.NewTestMsg(addr1)
	fee := tu.NewTestFee()

	msgs := []std.Msg{msg}

	// test good tx from one signer
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// new tx from wrong account number
	seqs = []uint64{1}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, []uint64{1}, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// from correct account number
	seqs = []uint64{1}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, []uint64{0}, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// new tx with another signer and incorrect account numbers
	msg1 := tu.NewTestMsg(addr1, addr2)
	msg2 := tu.NewTestMsg(addr2, addr1)
	msgs = []std.Msg{msg1, msg2}
	privs, accnums, seqs = []crypto.PrivKey{priv1, priv2}, []uint64{1, 0}, []uint64{2, 0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// correct account numbers
	privs, accnums, seqs = []crypto.PrivKey{priv1, priv2}, []uint64{0, 1}, []uint64{2, 0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)
}

// Test logic around account number checking with many signers when BlockHeight is 0.
func TestAnteHandlerAccountNumbersAtBlockHeightZero(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx
	header := ctx.BlockHeader().(*bft.Header)
	header.Height = 0
	ctx = ctx.WithBlockHeader(header)

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()

	// set the accounts, we don't need the acc numbers as it is in the genesis block
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	acc2.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)

	// msg and signatures
	var tx std.Tx
	msg := tu.NewTestMsg(addr1)
	fee := tu.NewTestFee()

	msgs := []std.Msg{msg}

	// test good tx from one signer
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// new tx from wrong account number
	seqs = []uint64{1}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, []uint64{1}, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// At genesis account number is zero
	seqs = []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, []uint64{0}, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// new tx with another signer and incorrect account numbers
	msg1 := tu.NewTestMsg(addr1, addr2)
	msg2 := tu.NewTestMsg(addr2, addr1)
	msgs = []std.Msg{msg1, msg2}
	privs, accnums, seqs = []crypto.PrivKey{priv1, priv2}, []uint64{1, 0}, []uint64{2, 0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// correct account numbers
	privs, accnums, seqs = []crypto.PrivKey{priv1, priv2}, []uint64{0, 0}, []uint64{0, 0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)
}

// Test logic around sequence checking with one signer and many signers.
func TestAnteHandlerSequences(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()
	priv3, _, addr3 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc1.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	acc2.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)
	acc3 := env.acck.NewAccountWithAddress(ctx, addr3)
	acc3.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc3.SetAccountNumber(2))
	env.acck.SetAccount(ctx, acc3)

	// msg and signatures
	var tx std.Tx
	msg := tu.NewTestMsg(addr1)
	fee := tu.NewTestFee()

	msgs := []std.Msg{msg}

	// test good tx from one signer
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// test sending it again fails (replay protection)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// fix sequence, should pass
	seqs = []uint64{1}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// new tx with another signer and correct sequences
	msg1 := tu.NewTestMsg(addr1, addr2)
	msg2 := tu.NewTestMsg(addr3, addr1)
	msgs = []std.Msg{msg1, msg2}

	privs, accnums, seqs = []crypto.PrivKey{priv1, priv2, priv3}, []uint64{0, 1, 2}, []uint64{2, 0, 0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// replay fails
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// tx from just second signer with incorrect sequence fails
	msg = tu.NewTestMsg(addr2)
	msgs = []std.Msg{msg}
	privs, accnums, seqs = []crypto.PrivKey{priv2}, []uint64{1}, []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// fix the sequence and it passes
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, []crypto.PrivKey{priv2}, []uint64{1}, []uint64{1}, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// another tx from both of them that passes
	msg = tu.NewTestMsg(addr1, addr2)
	msgs = []std.Msg{msg}
	privs, accnums, seqs = []crypto.PrivKey{priv1, priv2}, []uint64{0, 1}, []uint64{3, 2}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)
}

// Test logic around fee deduction.
func TestAnteHandlerFees(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	ctx := env.ctx
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	env.acck.SetAccount(ctx, acc1)

	// msg and signatures
	var tx std.Tx
	msg := tu.NewTestMsg(addr1)
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	fee := tu.NewTestFee()
	msgs := []std.Msg{msg}

	// signer does not have enough funds to pay the fee
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InsufficientFundsError{})

	feeCollector := env.acck.FeeCollectorAddress(ctx)

	acc1.SetCoins(std.NewCoins(std.NewCoin("atom", 149)))
	env.acck.SetAccount(ctx, acc1)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InsufficientFundsError{})

	collector := env.bankk.(DummyBankKeeper).acck.GetAccount(ctx, feeCollector)
	require.Nil(t, collector)
	require.Equal(t, env.acck.GetAccount(ctx, addr1).GetCoins().AmountOf("atom"), int64(149))

	acc1.SetCoins(std.NewCoins(std.NewCoin("atom", 150)))
	env.acck.SetAccount(ctx, acc1)
	checkValidTx(t, anteHandler, ctx, tx, false)

	require.Equal(t, env.bankk.(DummyBankKeeper).acck.GetAccount(ctx, feeCollector).GetCoins().AmountOf("atom"), int64(150))
	require.Equal(t, env.acck.GetAccount(ctx, addr1).GetCoins().AmountOf("atom"), int64(0))
}

// Test logic around memo gas consumption.
func TestAnteHandlerMemoGas(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	require.NoError(t, acc1.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc1)

	// msg and signatures
	var tx std.Tx
	msg := tu.NewTestMsg(addr1)
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	fee := std.NewFee(0, std.NewCoin("atom", 0))

	// tx does not have enough gas
	tx = tu.NewTestTx(t, ctx.ChainID(), []std.Msg{msg}, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.OutOfGasError{})

	// tx with memo doesn't have enough gas
	fee = std.NewFee(801, std.NewCoin("atom", 0))
	tx = tu.NewTestTxWithMemo(t, ctx.ChainID(), []std.Msg{msg}, privs, accnums, seqs, fee, "abcininasidniandsinasindiansdiansdinaisndiasndiadninsd")
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.OutOfGasError{})

	// memo too large
	fee = std.NewFee(9000, std.NewCoin("atom", 0))
	tx = tu.NewTestTxWithMemo(t, ctx.ChainID(), []std.Msg{msg}, privs, accnums, seqs, fee, strings.Repeat("01234567890", 99000))
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.MemoTooLargeError{})

	// tx with memo has enough gas
	fee = std.NewFee(9000, std.NewCoin("atom", 0))
	tx = tu.NewTestTxWithMemo(t, ctx.ChainID(), []std.Msg{msg}, privs, accnums, seqs, fee, strings.Repeat("0123456789", 10))
	checkValidTx(t, anteHandler, ctx, tx, false)
}

func TestAnteHandlerMultiSigner(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()
	priv3, _, addr3 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc1.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	acc2.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)
	acc3 := env.acck.NewAccountWithAddress(ctx, addr3)
	acc3.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc3.SetAccountNumber(2))
	env.acck.SetAccount(ctx, acc3)

	// set up msgs and fee
	var tx std.Tx
	msg1 := tu.NewTestMsg(addr1, addr2)
	msg2 := tu.NewTestMsg(addr3, addr1)
	msg3 := tu.NewTestMsg(addr2, addr3)
	msgs := []std.Msg{msg1, msg2, msg3}
	fee := tu.NewTestFee()

	// signers in order
	privs, accnums, seqs := []crypto.PrivKey{priv1, priv2, priv3}, []uint64{0, 1, 2}, []uint64{0, 0, 0}
	tx = tu.NewTestTxWithMemo(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee, "Check signers are in expected order and different account numbers works")

	checkValidTx(t, anteHandler, ctx, tx, false)

	// change sequence numbers
	tx = tu.NewTestTx(t, ctx.ChainID(), []std.Msg{msg1}, []crypto.PrivKey{priv1, priv2}, []uint64{0, 1}, []uint64{1, 1}, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)
	tx = tu.NewTestTx(t, ctx.ChainID(), []std.Msg{msg2}, []crypto.PrivKey{priv3, priv1}, []uint64{2, 0}, []uint64{1, 2}, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	// expected seqs = [3, 2, 2]
	tx = tu.NewTestTxWithMemo(t, ctx.ChainID(), msgs, privs, accnums, []uint64{3, 2, 2}, fee, "Check signers are in expected order and different account numbers and sequence numbers works")
	checkValidTx(t, anteHandler, ctx, tx, false)
}

func TestAnteHandlerBadSignBytes(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc1.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	acc2.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)

	var tx std.Tx
	msg := tu.NewTestMsg(addr1)
	msgs := []std.Msg{msg}
	fee := tu.NewTestFee()
	fee2 := tu.NewTestFee()
	fee2.GasWanted += 100
	fee3 := tu.NewTestFee()
	fee3.GasFee.Amount += 100

	// test good tx and signBytes
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	chainID := ctx.ChainID()
	chainID2 := chainID + "somemorestuff"
	unauthErr := std.UnauthorizedError{}

	cases := []struct {
		chainID string
		accnum  uint64
		seq     uint64
		fee     std.Fee
		msgs    []std.Msg
		err     abci.Error
	}{
		{chainID2, 0, 1, fee, msgs, unauthErr},                           // test wrong chain_id
		{chainID, 0, 2, fee, msgs, unauthErr},                            // test wrong seqs
		{chainID, 1, 1, fee, msgs, unauthErr},                            // test wrong accnum
		{chainID, 0, 1, fee, []std.Msg{tu.NewTestMsg(addr2)}, unauthErr}, // test wrong msg
		{chainID, 0, 1, fee2, msgs, unauthErr},                           // test wrong fee
		{chainID, 0, 1, fee3, msgs, unauthErr},                           // test wrong fee
	}

	for _, cs := range cases {
		signPayload, err := std.GetSignaturePayload(std.SignDoc{
			ChainID:       cs.chainID,
			AccountNumber: cs.accnum,
			Sequence:      cs.seq,
			Fee:           cs.fee,
			Msgs:          cs.msgs,
		})
		require.NoError(t, err)

		tx := tu.NewTestTxWithSignBytes(
			msgs, privs, fee,
			signPayload,
			"",
		)
		checkInvalidTx(t, anteHandler, ctx, tx, false, cs.err)
	}

	// test wrong signer if public key exist
	privs, accnums, seqs = []crypto.PrivKey{priv2}, []uint64{0}, []uint64{1}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// test wrong signer if public doesn't exist
	msg = tu.NewTestMsg(addr2)
	msgs = []std.Msg{msg}
	privs, accnums, seqs = []crypto.PrivKey{priv1}, []uint64{1}, []uint64{0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})
}

func TestAnteHandlerSetPubKey(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	_, _, addr2 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc1.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	acc2.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)

	var tx std.Tx

	// test good tx and set public key
	msg := tu.NewTestMsg(addr1)
	msgs := []std.Msg{msg}
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	fee := tu.NewTestFee()
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)

	acc1 = env.acck.GetAccount(ctx, addr1)
	require.Equal(t, acc1.GetPubKey(), priv1.PubKey())

	// test public key not found
	msg = tu.NewTestMsg(addr2)
	msgs = []std.Msg{msg}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, []uint64{1}, seqs, fee)
	sigs := tx.GetSignatures()
	sigs[0].PubKey = nil
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})

	acc2 = env.acck.GetAccount(ctx, addr2)
	require.Nil(t, acc2.GetPubKey())

	// test invalid signature and public key
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, []uint64{1}, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})

	acc2 = env.acck.GetAccount(ctx, addr2)
	require.Nil(t, acc2.GetPubKey())
}

// A tx signed with an ML-DSA-65 key passes the ante handler, stores the key on
// the account, and is charged SigVerifyCostMLDSA65 for its one signature. A
// tampered signature under the same key is refused.
func TestAnteHandlerMLDSA65(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	ctx := env.ctx

	var charged int64
	var chargedFor []crypto.PubKey
	consumer := func(meter store.GasMeter, sig []byte, pubkey crypto.PubKey, params Params) sdk.Result {
		before := meter.GasConsumed()
		res := DefaultSigVerificationGasConsumer(meter, sig, pubkey, params)
		charged += meter.GasConsumed() - before
		chargedFor = append(chargedFor, pubkey)
		return res
	}
	anteHandler := NewAnteHandler(env.acck, env.bankk, consumer, defaultAnteOptions())

	priv := mldsa65.GenPrivKey()
	addr := priv.PubKey().Address()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc)

	// About 5.3 KB of signature and public key at TxSizeCostPerByte, plus the
	// verification itself: more than tu.NewTestFee's 50000.
	fee := std.NewFee(200000, std.NewCoin("atom", 150))
	msgs := []std.Msg{tu.NewTestMsg(addr)}

	tx := tu.NewTestTx(t, ctx.ChainID(), msgs, []crypto.PrivKey{priv}, []uint64{0}, []uint64{0}, fee)
	require.Len(t, tx.Signatures[0].Signature, mldsa65.SignatureSize)

	// Disabled by default, and refused when enabled hybrid-only, since this
	// key is standalone: before any verification gas, and the key is not
	// stored on the account.
	for _, p := range []func(*Params){
		func(*Params) {},
		func(p *Params) { p.MLDSA65Enabled = true },
	} {
		checkInvalidTx(t, anteHandler, withAuthParams(ctx, p), tx, false, std.InvalidPubKeyError{})
		assert.Zero(t, charged)
		assert.Nil(t, env.acck.GetAccount(ctx, addr).GetPubKey())
	}
	chargedFor = nil

	ctx = withAuthParams(ctx, func(p *Params) {
		p.MLDSA65Enabled = true
		p.MLDSA65StandaloneAllowed = true
	})
	checkValidTx(t, anteHandler, ctx, tx, false)

	require.Len(t, chargedFor, 1)
	assert.IsType(t, mldsa65.PubKeyMLDSA65{}, chargedFor[0])
	assert.Equal(t, DefaultSigVerifyCostMLDSA65, charged)
	assert.True(t, priv.PubKey().Equals(env.acck.GetAccount(ctx, addr).GetPubKey()))

	// Signing is hedged: the same tx re-signed at sequence 0 carries other
	// signature bytes, so it is another tx with another hash, and its
	// signature still verifies over the same sign bytes. Replay protection is
	// the account sequence, not the signature bytes: the re-signed tx is
	// refused.
	resigned := tu.NewTestTx(t, ctx.ChainID(), msgs, []crypto.PrivKey{priv}, []uint64{0}, []uint64{0}, fee)
	assert.NotEqual(t, tx.Signatures[0].Signature, resigned.Signatures[0].Signature)
	assert.NotEqual(t, bft.Tx(amino.MustMarshal(tx)).Hash(), bft.Tx(amino.MustMarshal(resigned)).Hash())
	signBytes, err := resigned.GetSignBytes(ctx.ChainID(), 0, 0)
	require.NoError(t, err)
	assert.True(t, priv.PubKey().VerifyBytes(signBytes, resigned.Signatures[0].Signature))
	checkInvalidTx(t, anteHandler, ctx, resigned, false, std.UnauthorizedError{})

	// Next sequence, one bit flipped in the signature.
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, []crypto.PrivKey{priv}, []uint64{0}, []uint64{1}, fee)
	tx.Signatures[0].Signature[100] ^= 0x01
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.UnauthorizedError{})

	// Governance pauses adoption and disallows standalone keys again: the key
	// already stored on the account keeps signing, so no funds are stranded.
	paused := withAuthParams(ctx, func(p *Params) {
		p.MLDSA65Enabled = false
		p.MLDSA65StandaloneAllowed = false
	})
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, []crypto.PrivKey{priv}, []uint64{0}, []uint64{1}, fee)
	checkValidTx(t, anteHandler, paused, tx, false)

	// The emergency stop halts verification: the stored key is refused,
	// whether the signature restates it or relies on the stored copy
	// (simulate, where the key may be omitted).
	halted := withAuthParams(ctx, func(p *Params) { p.MLDSA65VerifyHalted = true })
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, []crypto.PrivKey{priv}, []uint64{0}, []uint64{2}, fee)
	checkInvalidTx(t, anteHandler, halted, tx, false, std.InvalidPubKeyError{})
	tx.Signatures[0].PubKey = nil
	checkInvalidTx(t, anteHandler, halted, tx, true, std.InvalidPubKeyError{})
}

// withMLDSA65Enabled returns ctx with the ante handler's params snapshot
// carrying the given ML-DSA-65 adoption switch.
func withMLDSA65Enabled(ctx sdk.Context, on bool) sdk.Context {
	return withAuthParams(ctx, func(p *Params) { p.MLDSA65Enabled = on })
}

// withAuthParams returns ctx with the ante handler's params snapshot changed
// by set.
func withAuthParams(ctx sdk.Context, set func(*Params)) sdk.Context {
	p := ctx.Value(AuthParamsContextKey{}).(Params)
	set(&p)
	return ctx.WithValue(AuthParamsContextKey{}, p)
}

// A 2-of-2 of an ed25519 and an ML-DSA-65 key, the additive form
// docs/LAWS.md asks for, signs through the ante handler and is charged both
// verification costs. Either signature alone is refused.
func TestAnteHandlerHybridMLDSA65Multisig(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	ctx := env.ctx
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())

	privs := []crypto.PrivKey{ed25519.GenPrivKey(), mldsa65.GenPrivKey()}
	pubs := []crypto.PubKey{privs[0].PubKey(), privs[1].PubKey()}
	key := multisig.NewPubKeyMultisigThreshold(2, pubs)
	addr := key.Address()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc)

	fee := std.NewFee(200000, std.NewCoin("atom", 150))
	signed := func(seq uint64, signers ...int) std.Tx {
		tx := std.NewTx([]std.Msg{tu.NewTestMsg(addr)}, fee, nil, "")
		bz, err := tx.GetSignBytes(ctx.ChainID(), acc.GetAccountNumber(), seq)
		require.NoError(t, err)
		ms := multisig.NewMultisig(len(pubs))
		for _, i := range signers {
			sig, err := privs[i].Sign(bz)
			require.NoError(t, err)
			require.NoError(t, ms.AddSignatureFromPubKey(sig, pubs[i], pubs))
		}
		tx.Signatures = []std.Signature{{PubKey: key, Signature: ms.Marshal()}}
		return tx
	}

	// Adoption disabled by default: the key is refused as a whole, including
	// when only the ed25519 leaf signed, and it is not stored.
	for _, tx := range []std.Tx{signed(0, 0, 1), signed(0, 0)} {
		checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})
		assert.Nil(t, env.acck.GetAccount(ctx, addr).GetPubKey())
	}
	// Verification halted: the same whole-key refusal, with no verification
	// gas charged.
	halted := DefaultParams()
	halted.MLDSA65VerifyHalted = true
	for _, tx := range []std.Tx{signed(0, 0, 1), signed(0, 0)} {
		meter := store.NewInfiniteGasMeter()
		res := DefaultSigVerificationGasConsumer(meter, tx.Signatures[0].Signature, key, halted)
		require.False(t, res.IsOK())
		assert.Zero(t, meter.GasConsumed())
	}
	// Nested one level down, the same.
	outer := multisig.NewPubKeyMultisigThreshold(1, []crypto.PubKey{ed25519.GenPrivKey().PubKey(), key})
	assert.True(t, ContainsMLDSA65(outer))
	assert.False(t, ContainsMLDSA65(multisig.NewPubKeyMultisigThreshold(1, []crypto.PubKey{pubs[0]})))

	ctx = withMLDSA65Enabled(ctx, true)
	enabled := DefaultParams()
	enabled.MLDSA65Enabled = true

	checkInvalidTx(t, anteHandler, ctx, signed(0, 0), false, std.UnauthorizedError{})
	checkInvalidTx(t, anteHandler, ctx, signed(0, 1), false, std.UnauthorizedError{})

	tx := signed(0, 0, 1)
	meter := store.NewInfiniteGasMeter()
	res := DefaultSigVerificationGasConsumer(meter, tx.Signatures[0].Signature, key, enabled)
	require.True(t, res.IsOK())
	assert.Equal(t, DefaultSigVerifyCostED25519+DefaultSigVerifyCostMLDSA65, meter.GasConsumed())
	checkValidTx(t, anteHandler, ctx, tx, false)

	// Adoption paused: the bound hybrid keeps signing. Halted: it cannot.
	ctx = withMLDSA65Enabled(ctx, false)
	checkValidTx(t, anteHandler, ctx, signed(1, 0, 1), false)
	ctx = withAuthParams(ctx, func(p *Params) { p.MLDSA65VerifyHalted = true })
	checkInvalidTx(t, anteHandler, ctx, signed(2, 0, 1), false, std.InvalidPubKeyError{})
}

// A 2-of-3 of two curve keys and an ML-DSA-65 key holds an ML-DSA-65 leaf,
// yet its two curve leaves meet the threshold without it: an ECDLP break
// opens it. With standalone keys disallowed it is not a hybrid, so its first
// signature, which the curve leaves alone make valid, is refused and the key
// is not bound.
func TestAnteHandlerMLDSA65CurveOnlySubsetRefused(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	ctx := withMLDSA65Enabled(env.ctx, true)
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())

	privs := []crypto.PrivKey{secp256k1.GenPrivKey(), ed25519.GenPrivKey(), mldsa65.GenPrivKey()}
	pubs := []crypto.PubKey{privs[0].PubKey(), privs[1].PubKey(), privs[2].PubKey()}
	key := multisig.NewPubKeyMultisigThreshold(2, pubs)
	addr := key.Address()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc)

	tx := std.NewTx([]std.Msg{tu.NewTestMsg(addr)}, std.NewFee(200000, std.NewCoin("atom", 150)), nil, "")
	bz, err := tx.GetSignBytes(ctx.ChainID(), acc.GetAccountNumber(), 0)
	require.NoError(t, err)
	ms := multisig.NewMultisig(len(pubs))
	for _, i := range []int{0, 1} {
		sig, err := privs[i].Sign(bz)
		require.NoError(t, err)
		require.NoError(t, ms.AddSignatureFromPubKey(sig, pubs[i], pubs))
	}
	tx.Signatures = []std.Signature{{PubKey: key, Signature: ms.Marshal()}}
	require.True(t, key.VerifyBytes(bz, ms.Marshal()), "the curve leaves alone satisfy the key")

	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})
	assert.Nil(t, env.acck.GetAccount(ctx, addr).GetPubKey())
}

// The adoption rules, over the key shapes a first-time signer or a session
// creator can present and each combination of the three switches. Only the
// hybrid shapes pass with standalone keys disallowed, the default.
func TestCheckMLDSA65Adoption(t *testing.T) {
	t.Parallel()

	ed := ed25519.GenPrivKey().PubKey()
	secp := secp256k1.GenPrivKey().PubKey()
	ml := mldsa65.GenPrivKey().PubKey()
	ml2 := mldsa65.GenPrivKey().PubKey()
	ms := func(k int, keys ...crypto.PubKey) crypto.PubKey {
		return multisig.NewPubKeyMultisigThreshold(k, keys)
	}
	// Own keys: a multisig refuses a key repeated at any depth.
	hybrid := ms(2, ed25519.GenPrivKey().PubKey(), mldsa65.GenPrivKey().PubKey())

	off := DefaultParams()
	hybridOnly := off
	hybridOnly.MLDSA65Enabled = true
	standalone := hybridOnly
	standalone.MLDSA65StandaloneAllowed = true
	halted := standalone
	halted.MLDSA65VerifyHalted = true

	tests := []struct {
		name   string
		key    crypto.PubKey
		hybrid bool // passes hybridOnly
	}{
		{"ed25519", ed, true},
		{"secp256k1", secp, true},
		{"curve multisig", ms(1, ed, secp), true},
		{"ml-dsa alone", ml, false},
		{"ml-dsa 1-of-1", ms(1, ml), false},
		{"2-of-2 ed25519 and ml-dsa", ms(2, ed, ml), true},
		{"2-of-2 secp256k1 and ml-dsa", ms(2, secp, ml), true},
		{"1-of-2 ed25519 or ml-dsa", ms(1, ed, ml), false},
		{"2-of-3 with two ml-dsa", ms(2, ed, ml, ml2), false},
		{"3-of-3 with two ml-dsa", ms(3, ed, ml, ml2), true},
		{"2-of-3 with two curve keys", ms(2, ed, secp, ml), false},
		{"2-of-3 with two secp256k1", ms(2, secp, secp256k1.GenPrivKey().PubKey(), ml), false},
		{"3-of-3 with two curve keys", ms(3, ed, secp, ml), true},
		{"1-of-2 ed25519 or hybrid", ms(1, ed, hybrid), false},
		{"2-of-2 ed25519 and hybrid", ms(2, ed, hybrid), true},
		{"1-of-2 ml-dsa or hybrid", ms(1, ml, hybrid), false},
		{"2-of-2 ml-dsa and hybrid", ms(2, ml, hybrid), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			curveOnly := !ContainsMLDSA65(tt.key)
			check := func(p Params, ok bool) {
				t.Helper()
				err := CheckMLDSA65Adoption(tt.key, p)
				if ok {
					assert.NoError(t, err)
				} else {
					require.Error(t, err)
					assert.IsType(t, std.InvalidPubKeyError{}, abciResult(err).Error)
				}
			}
			check(off, curveOnly)
			check(hybridOnly, tt.hybrid)
			check(standalone, true)
			check(halted, curveOnly)
		})
	}
}

func TestConsumeSignatureVerificationGas(t *testing.T) {
	t.Parallel()

	params := DefaultParams()
	mldsaHalted := params
	mldsaHalted.MLDSA65VerifyHalted = true
	msg := []byte{1, 2, 3, 4}

	pkSet1, sigSet1 := generatePubKeysAndSignatures(5, msg, false)
	multisigKey1 := multisig.NewPubKeyMultisigThreshold(2, pkSet1)
	multisignature1 := multisig.NewMultisig(len(pkSet1))
	expectedCost1 := expectedGasCostByKeys(pkSet1[:2])
	for i := range 2 {
		multisignature1.AddSignatureFromPubKey(sigSet1[i], pkSet1[i], pkSet1)
	}
	// Every constituent signed: more than the threshold, which is refused.
	multisignatureAll := multisig.NewMultisig(len(pkSet1))
	for i := range pkSet1 {
		multisignatureAll.AddSignatureFromPubKey(sigSet1[i], pkSet1[i], pkSet1)
	}

	type args struct {
		meter  store.GasMeter
		sig    []byte
		pubkey crypto.PubKey
		params Params
	}
	tests := []struct {
		name        string
		args        args
		gasConsumed int64
		shouldErr   bool
	}{
		{"PubKeyEd25519", args{store.NewInfiniteGasMeter(), nil, ed25519.GenPrivKey().PubKey(), params}, DefaultSigVerifyCostED25519, false},
		{"PubKeySecp256k1", args{store.NewInfiniteGasMeter(), nil, secp256k1.GenPrivKey().PubKey(), params}, DefaultSigVerifyCostSecp256k1, false},
		// Adoption off does not stop verification of a bound key.
		{"PubKeyMLDSA65", args{store.NewInfiniteGasMeter(), nil, mldsa65.GenPrivKey().PubKey(), params}, DefaultSigVerifyCostMLDSA65, false},
		{"PubKeyMLDSA65 halted", args{store.NewInfiniteGasMeter(), nil, mldsa65.GenPrivKey().PubKey(), mldsaHalted}, 0, true},
		{"Multisig", args{store.NewInfiniteGasMeter(), amino.MustMarshal(multisignature1), multisigKey1, params}, expectedCost1, false},
		{"Multisig signed past its threshold", args{store.NewInfiniteGasMeter(), amino.MustMarshal(multisignatureAll), multisigKey1, params}, 0, true},
		{"unknown key", args{store.NewInfiniteGasMeter(), nil, nil, params}, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			res := DefaultSigVerificationGasConsumer(tt.args.meter, tt.args.sig, tt.args.pubkey, tt.args.params)

			if tt.shouldErr {
				require.False(t, res.IsOK())
			} else {
				require.True(t, res.IsOK())
			}
			// Error rows too: an over-signed level is refused before its
			// constituents are charged.
			require.Equal(t, tt.gasConsumed, tt.args.meter.GasConsumed(), fmt.Sprintf("%d != %d", tt.gasConsumed, tt.args.meter.GasConsumed()))
		})
	}
}

func generatePubKeysAndSignatures(n int, msg []byte, keyTypeed25519 bool) (pubkeys []crypto.PubKey, signatures [][]byte) {
	pubkeys = make([]crypto.PubKey, n)
	signatures = make([][]byte, n)
	for i := range n {
		var privkey crypto.PrivKey
		if rand.Int63()%2 == 0 {
			privkey = ed25519.GenPrivKey()
		} else {
			privkey = secp256k1.GenPrivKey()
		}
		pubkeys[i] = privkey.PubKey()
		signatures[i], _ = privkey.Sign(msg)
	}
	return
}

func expectedGasCostByKeys(pubkeys []crypto.PubKey) int64 {
	cost := int64(0)
	for _, pubkey := range pubkeys {
		pubkeyType := strings.ToLower(fmt.Sprintf("%T", pubkey))
		switch {
		case strings.Contains(pubkeyType, "ed25519"):
			cost += DefaultParams().SigVerifyCostED25519
		case strings.Contains(pubkeyType, "secp256k1"):
			cost += DefaultParams().SigVerifyCostSecp256k1
		default:
			panic("unexpected key type")
		}
	}
	return cost
}

func TestCountSubkeys(t *testing.T) {
	t.Parallel()

	genPubKeys := func(n int) []crypto.PubKey {
		var ret []crypto.PubKey
		for range n {
			ret = append(ret, secp256k1.GenPrivKey().PubKey())
		}
		return ret
	}
	singleKey := secp256k1.GenPrivKey().PubKey()
	singleLevelMultiKey := multisig.NewPubKeyMultisigThreshold(4, genPubKeys(5))
	multiLevelSubKey1 := multisig.NewPubKeyMultisigThreshold(4, genPubKeys(5))
	multiLevelSubKey2 := multisig.NewPubKeyMultisigThreshold(4, genPubKeys(5))
	multiLevelMultiKey := multisig.NewPubKeyMultisigThreshold(2, []crypto.PubKey{
		multiLevelSubKey1, multiLevelSubKey2, secp256k1.GenPrivKey().PubKey(),
	})
	type args struct {
		pub crypto.PubKey
	}
	tests := []struct {
		name string
		args args
		want int
	}{
		{"single key", args{singleKey}, 1},
		{"single level multikey", args{singleLevelMultiKey}, 5},
		{"multi level multikey", args{multiLevelMultiKey}, 11},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			require.Equal(t, tt.want, std.CountSubKeys(tt.args.pub))
		})
	}
}

func TestAnteHandlerSigLimitExceeded(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	// keys and addresses
	priv1, _, addr1 := tu.KeyTestPubAddr()
	priv2, _, addr2 := tu.KeyTestPubAddr()
	priv3, _, addr3 := tu.KeyTestPubAddr()
	priv4, _, addr4 := tu.KeyTestPubAddr()
	priv5, _, addr5 := tu.KeyTestPubAddr()
	priv6, _, addr6 := tu.KeyTestPubAddr()
	priv7, _, addr7 := tu.KeyTestPubAddr()
	priv8, _, addr8 := tu.KeyTestPubAddr()

	// set the accounts
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	acc1.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, acc1)
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	acc2.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)

	var tx std.Tx
	msg := tu.NewTestMsg(addr1, addr2, addr3, addr4, addr5, addr6, addr7, addr8)
	msgs := []std.Msg{msg}
	fee := tu.NewTestFee()

	// test rejection logic
	privs, accnums, seqs := []crypto.PrivKey{priv1, priv2, priv3, priv4, priv5, priv6, priv7, priv8},
		[]uint64{0, 0, 0, 0, 0, 0, 0, 0}, []uint64{0, 0, 0, 0, 0, 0, 0, 0}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.TooManySignaturesError{})
}

func TestEnsureSufficientMempoolFees(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	ctx := env.ctx.WithMinGasPrices(
		[]std.GasPrice{
			{Gas: 100000, Price: std.Coin{Denom: "photino", Amount: 5}},
			{Gas: 100000, Price: std.Coin{Denom: "stake", Amount: 1}},
		},
	)

	testCases := []struct {
		input      std.Fee
		expectedOK bool
	}{
		{std.NewFee(200000, std.Coin{}), false},
		{std.NewFee(200000, std.NewCoin("photino", 5)), false},
		{std.NewFee(200000, std.NewCoin("stake", 1)), false},
		{std.NewFee(200000, std.NewCoin("stake", 2)), true},
		{std.NewFee(200000, std.NewCoin("photino", 10)), true},
		{std.NewFee(200000, std.NewCoin("stake", 2)), true},
		{std.NewFee(200000, std.NewCoin("atom", 5)), false},
	}
	// Do not set the block gas price
	ctx = ctx.WithValue(GasPriceContextKey{}, std.GasPrice{})

	for i, tc := range testCases {
		res := EnsureSufficientMempoolFees(ctx, tc.input)
		require.Equal(
			t, tc.expectedOK, res.IsOK(),
			"unexpected result; tc #%d, input: %v, log: %v", i, tc.input, res.Log,
		)
	}
}

// Test custom SignatureVerificationGasConsumer
func TestCustomSignatureVerificationGasConsumer(t *testing.T) {
	t.Parallel()

	// setup
	env := setupTestEnv()
	// setup an ante handler that only accepts PubKeyEd25519
	anteHandler := NewAnteHandler(env.acck, env.bankk, func(meter store.GasMeter, sig []byte, pubkey crypto.PubKey, params Params) sdk.Result {
		switch pubkey := pubkey.(type) {
		case ed25519.PubKeyEd25519:
			meter.ConsumeGas(params.SigVerifyCostED25519, "ante verify: ed25519")
			return sdk.Result{}
		default:
			return abciResult(std.ErrInvalidPubKey(fmt.Sprintf("unrecognized public key type: %T", pubkey)))
		}
	}, defaultAnteOptions())
	ctx := env.ctx

	// verify that an secp256k1 account gets rejected
	priv1, _, addr1 := tu.KeyTestPubAddr()
	acc1 := env.acck.NewAccountWithAddress(ctx, addr1)
	_ = acc1.SetCoins(std.NewCoins(std.NewCoin("atom", 150)))
	env.acck.SetAccount(ctx, acc1)

	var tx std.Tx
	msg := tu.NewTestMsg(addr1)
	privs, accnums, seqs := []crypto.PrivKey{priv1}, []uint64{0}, []uint64{0}
	fee := tu.NewTestFee()
	msgs := []std.Msg{msg}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkInvalidTx(t, anteHandler, ctx, tx, false, std.InvalidPubKeyError{})

	// verify that an ed25519 account gets accepted
	priv2 := ed25519.GenPrivKey()
	pub2 := priv2.PubKey()
	addr2 := pub2.Address()
	acc2 := env.acck.NewAccountWithAddress(ctx, addr2)
	require.NoError(t, acc2.SetCoins(std.NewCoins(std.NewCoin("atom", 150))))
	require.NoError(t, acc2.SetAccountNumber(1))
	env.acck.SetAccount(ctx, acc2)
	msg = tu.NewTestMsg(addr2)
	privs, accnums, seqs = []crypto.PrivKey{priv2}, []uint64{1}, []uint64{0}
	fee = tu.NewTestFee()
	msgs = []std.Msg{msg}
	tx = tu.NewTestTx(t, ctx.ChainID(), msgs, privs, accnums, seqs, fee)
	checkValidTx(t, anteHandler, ctx, tx, false)
}

func TestEnsureBlockGasPrice(t *testing.T) {
	p1, err := std.ParseGasPrice("3ugnot/10gas") // 0.3ugnot
	require.NoError(t, err)

	p2, err := std.ParseGasPrice("400ugnot/2000gas") // 0.2ugnot
	require.NoError(t, err)

	userFeeCases := []struct {
		minGasPrice   std.GasPrice
		blockGasPrice std.GasPrice
		input         std.Fee
		expectedOK    bool
	}{
		// user's gas wanted and gas fee: 0.1ugnot to 0.5ugnot
		// validator's minGasPrice: 0.3 ugnot
		// block gas price: 0.2ugnot

		{p1, p2, std.NewFee(100, std.NewCoin("ugnot", 10)), false},
		{p1, p2, std.NewFee(100, std.NewCoin("ugnot", 20)), false},
		{p1, p2, std.NewFee(100, std.NewCoin("ugnot", 30)), true},
		{p1, p2, std.NewFee(100, std.NewCoin("ugnot", 40)), true},
		{p1, p2, std.NewFee(100, std.NewCoin("ugnot", 50)), true},

		// validator's minGasPrice: 0.2 ugnot
		// block gas price2: 0.3ugnot
		{p2, p1, std.NewFee(100, std.NewCoin("ugnot", 10)), false},
		{p2, p1, std.NewFee(100, std.NewCoin("ugnot", 20)), false},
		{p2, p1, std.NewFee(100, std.NewCoin("ugnot", 30)), true},
		{p2, p1, std.NewFee(100, std.NewCoin("ugnot", 40)), true},
		{p2, p1, std.NewFee(100, std.NewCoin("ugnot", 50)), true},
	}

	// setup
	env := setupTestEnv()
	ctx := env.ctx
	// validator min gas price // 0.3 ugnot per gas
	for i, c := range userFeeCases {
		ctx = ctx.WithMinGasPrices(
			[]std.GasPrice{c.minGasPrice},
		)
		ctx = ctx.WithValue(GasPriceContextKey{}, c.blockGasPrice)

		res := EnsureSufficientMempoolFees(ctx, c.input)
		require.Equal(
			t, c.expectedOK, res.IsOK(),
			"unexpected result; case #%d, input: %v, log: %v", i, c.input, res.Log,
		)
	}
}

func TestInvalidUserFee(t *testing.T) {
	minGasPrice, err := std.ParseGasPrice("3ugnot/10gas") // 0.3ugnot
	require.NoError(t, err)

	blockGasPrice, err := std.ParseGasPrice("400ugnot/2000gas") // 0.2ugnot
	require.NoError(t, err)

	userFee1 := std.NewFee(0, std.NewCoin("ugnot", 50))
	userFee2 := std.NewFee(100, std.NewCoin("uatom", 50))

	// setup
	env := setupTestEnv()
	ctx := env.ctx

	ctx = ctx.WithMinGasPrices(
		[]std.GasPrice{minGasPrice},
	)
	ctx = ctx.WithValue(GasPriceContextKey{}, blockGasPrice)
	res1 := EnsureSufficientMempoolFees(ctx, userFee1)
	require.False(t, res1.IsOK())
	assert.Contains(t, res1.Log, "GasPrice.Gas cannot be zero;")

	res2 := EnsureSufficientMempoolFees(ctx, userFee2)
	require.False(t, res2.IsOK())
	assert.Contains(t, res2.Log, "Gas price denominations should be equal;")
}

// TestSetGasMeter_SkipGasMeteringKey verifies that setting the
// SkipGasMeteringKey context value causes SetGasMeter to return an infinite
// gas meter, even for non-genesis heights. Used by gnoland's
// GasReplayMode="source" to preserve source-chain outcomes during hardfork
// replay.
func TestSetGasMeter_SkipGasMeteringKey(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	ctx := env.ctx // default height 1 (not genesis)

	t.Run("default meters gas", func(t *testing.T) {
		t.Parallel()
		got := SetGasMeter(ctx, 1000)
		// Bounded meter: consuming >1000 should panic.
		require.Panics(t, func() {
			got.GasMeter().ConsumeGas(2000, "test")
		})
	})

	t.Run("SkipGasMeteringKey yields infinite meter", func(t *testing.T) {
		t.Parallel()
		skipCtx := ctx.WithValue(SkipGasMeteringKey{}, true)
		got := SetGasMeter(skipCtx, 1000)
		// Infinite meter: should handle consumption way beyond gasLimit.
		require.NotPanics(t, func() {
			got.GasMeter().ConsumeGas(1_000_000_000, "test")
		})
	})

	t.Run("SkipGasMeteringKey=false uses bounded meter", func(t *testing.T) {
		t.Parallel()
		noSkipCtx := ctx.WithValue(SkipGasMeteringKey{}, false)
		got := SetGasMeter(noSkipCtx, 1000)
		require.Panics(t, func() {
			got.GasMeter().ConsumeGas(2000, "test")
		})
	})

	t.Run("genesis height stays infinite regardless of key", func(t *testing.T) {
		t.Parallel()
		header := ctx.BlockHeader().(*bft.Header)
		header.Height = 0
		genCtx := ctx.WithBlockHeader(header)
		got := SetGasMeter(genCtx, 1000)
		require.NotPanics(t, func() {
			got.GasMeter().ConsumeGas(10_000_000, "test")
		})
	})
}

// TestAnteHandlerGenesisReplaySkip verifies the genesis-replay signature
// skip: a tx whose signature no longer matches its body (as happens to a
// --patch-txs-rewritten historical tx) is skipped ONLY when the node ran
// with --skip-genesis-sig-verification (VerifyGenesisSignatures == false)
// AND the ctx carries GenesisReplayKey{}. Neither alone bypasses
// verification, so a normally-configured node (flag unset) always verifies.
func TestAnteHandlerGenesisReplaySkip(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	// Non-genesis block height: the BlockHeight()==0 gate does not apply,
	// mirroring a historical/patched replay tx whose height is overridden > 0.
	ctx := env.ctx
	header := ctx.BlockHeader().(*bft.Header)
	header.Height = 100
	ctx = ctx.WithBlockHeader(header)

	priv, _, addr := tu.KeyTestPubAddr()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc)

	// Sign over the WRONG sequence (99) so the signature won't verify
	// against the tx as reconstructed at the ante (sequence 0) — mirrors
	// the invalidation a --patch-txs body rewrite causes.
	msg := tu.NewTestMsg(addr)
	fee := tu.NewTestFee()
	signPayload, err := std.GetSignaturePayload(std.SignDoc{
		ChainID:       ctx.ChainID(),
		AccountNumber: 0,
		Sequence:      99,
		Fee:           fee,
		Msgs:          []std.Msg{msg},
	})
	require.NoError(t, err)
	tx := tu.NewTestTxWithSignBytes([]std.Msg{msg}, []crypto.PrivKey{priv}, fee, signPayload, "")

	ctxReplay := ctx.WithValue(GenesisReplayKey{}, true)

	// flag OFF (VerifyGenesisSignatures=true): the replay key is present
	// but the operator did not opt in — signature is verified and rejected.
	verifyHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, defaultAnteOptions())
	checkInvalidTx(t, verifyHandler, ctxReplay, tx, false, std.UnauthorizedError{})

	// flag ON (VerifyGenesisSignatures=false) but WITHOUT the replay key:
	// not a replay tx, so it is still verified and rejected.
	skipHandler := NewAnteHandler(env.acck, env.bankk, DefaultSigVerificationGasConsumer, AnteOptions{VerifyGenesisSignatures: false})
	checkInvalidTx(t, skipHandler, ctx, tx, false, std.UnauthorizedError{})

	// flag ON AND replay key set: signature verification is skipped.
	checkValidTx(t, skipHandler, ctxReplay, tx, false)
	// The skipped signature still stores its key, so a VM banker later tells
	// this account for a user's.
	require.Equal(t, priv.PubKey(), env.acck.GetAccount(ctx, addr).GetPubKey())

	// A skipped signature carrying a key its signer's address does not
	// commit to stores nothing.
	_, _, other := tu.KeyTestPubAddr()
	otherAcc := env.acck.NewAccountWithAddress(ctx, other)
	otherAcc.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, otherAcc)
	otherTx := tu.NewTestTxWithSignBytes([]std.Msg{tu.NewTestMsg(other)}, []crypto.PrivKey{priv}, fee, signPayload, "")
	checkValidTx(t, skipHandler, ctxReplay, otherTx, false)
	require.Nil(t, env.acck.GetAccount(ctx, other).GetPubKey())

	// A skipped signature carrying no key is accepted and stores nothing.
	_, _, keyless := tu.KeyTestPubAddr()
	keylessAcc := env.acck.NewAccountWithAddress(ctx, keyless)
	keylessAcc.SetCoins(tu.NewTestCoins())
	env.acck.SetAccount(ctx, keylessAcc)
	keylessTx := tu.NewTestTxWithSignBytes([]std.Msg{tu.NewTestMsg(keyless)}, []crypto.PrivKey{priv}, fee, signPayload, "")
	keylessTx.Signatures[0].PubKey = nil
	checkValidTx(t, skipHandler, ctxReplay, keylessTx, false)
	require.Nil(t, env.acck.GetAccount(ctx, keyless).GetPubKey())

	// flag OFF and no replay key (a fully normal node): the feature is
	// inert — the invalid signature is verified and rejected.
	checkInvalidTx(t, verifyHandler, ctx, tx, false, std.UnauthorizedError{})
}

// splitTierBank reports a balance the account object does not carry, which is what
// a fee denom looks like once non-gas balances live in their own store keys.
//
// This package's DummyBankKeeper keeps every balance in the account object, so
// with it DeductFees reading through the bank cannot be told apart from reading
// acc.GetCoins() directly: reverting the fee check to the account object passes
// this whole package and fails only in gno.land, where fixtures happen to pay
// fees in atom. That is what this stub exists to close.
type splitTierBank struct {
	BankKeeperI
	denom  string
	amount int64
	sent   std.Coins
}

func (b *splitTierBank) GetCoin(_ sdk.Context, _ crypto.Address, denom string) int64 {
	if denom == b.denom {
		return b.amount
	}
	return 0
}

func (b *splitTierBank) SendCoinsUnrestricted(_ sdk.Context, _, _ crypto.Address, amt std.Coins) error {
	b.sent = amt
	return nil
}

// TestDeductFeesReadsTheBankNotTheAccountObject pins the reason BankKeeperI needs
// GetCoin at all: the fee denom is whatever the transaction names, and a balance
// for it need not be in the account object.
func TestDeductFeesReadsTheBankNotTheAccountObject(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	ctx := env.ctx
	addr := crypto.AddressFromPreimage([]byte("fee-payer"))
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	env.acck.SetAccount(ctx, acc)
	collector := crypto.AddressFromPreimage([]byte("fee-collector"))
	fees := std.Coins{{Denom: "atom", Amount: 150}}

	require.Zero(t, acc.GetCoins().AmountOf("atom"),
		"precondition: the account object must carry none of the fee denom")

	funded := &splitTierBank{BankKeeperI: env.bankk, denom: "atom", amount: 150}
	res := DeductFees(funded, ctx, acc, collector, fees)
	require.False(t, res.IsErr(), "a fee covered by a split-tier balance must be accepted: %s", res.Log)
	require.Equal(t, fees, funded.sent)

	// One short, so this cannot pass against a DeductFees that checks nothing.
	short := &splitTierBank{BankKeeperI: env.bankk, denom: "atom", amount: 149}
	res = DeductFees(short, ctx, acc, collector, fees)
	require.True(t, res.IsErr())
	require.Contains(t, res.Log, "insufficient funds to pay for fees; 149atom < 150atom")
	require.Empty(t, short.sent, "a refused fee must not be sent")
}

// Simulate normally skips signature verification so gas can be estimated
// without a key. RequireSigForSimulate opts a message type out of that, for
// messages whose authorization is derived from the signer: `.app/simulate` is
// a public query that executes the messages, so the skip would otherwise let
// an unauthenticated caller name somebody else's address.
func TestAnteHandlerRequireSigForSimulate(t *testing.T) {
	t.Parallel()

	// A tx signed over the wrong account number: the signature is present and
	// correctly counted (tx.ValidateBasic passes) but does not verify.
	badlySignedTx := func(ctx sdk.Context, priv crypto.PrivKey, addr crypto.Address) std.Tx {
		return tu.NewTestTx(t, ctx.ChainID(), []std.Msg{tu.NewTestMsg(addr)},
			[]crypto.PrivKey{priv}, []uint64{1}, []uint64{0}, tu.NewTestFee())
	}

	tests := []struct {
		name     string
		requires func(std.Tx) bool
		wantPass bool
	}{
		{"nil predicate keeps the skip", nil, true},
		{"predicate declines: skip retained", func(std.Tx) bool { return false }, true},
		{"predicate selects: verification enforced", func(std.Tx) bool { return true }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := setupTestEnv()
			opts := defaultAnteOptions()
			opts.RequireSigForSimulate = tt.requires
			anteHandler := NewAnteHandler(env.acck, env.bankk,
				DefaultSigVerificationGasConsumer, opts)
			ctx := env.ctx

			priv, _, addr := tu.KeyTestPubAddr()
			acc := env.acck.NewAccountWithAddress(ctx, addr)
			acc.SetCoins(tu.NewTestCoins())
			require.NoError(t, acc.SetAccountNumber(0))
			env.acck.SetAccount(ctx, acc)

			tx := badlySignedTx(ctx, priv, addr)
			if tt.wantPass {
				checkValidTx(t, anteHandler, ctx, tx, true)
			} else {
				checkInvalidTx(t, anteHandler, ctx, tx, true, std.UnauthorizedError{})
			}
		})
	}
}

// A correctly signed tx must still simulate cleanly when the predicate selects
// it -- the point is to verify the signature, not to refuse simulation.
func TestAnteHandlerRequireSigForSimulateAcceptsValidSig(t *testing.T) {
	t.Parallel()

	env := setupTestEnv()
	opts := defaultAnteOptions()
	opts.RequireSigForSimulate = func(std.Tx) bool { return true }
	anteHandler := NewAnteHandler(env.acck, env.bankk,
		DefaultSigVerificationGasConsumer, opts)
	ctx := env.ctx

	priv, _, addr := tu.KeyTestPubAddr()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc)

	tx := tu.NewTestTx(t, ctx.ChainID(), []std.Msg{tu.NewTestMsg(addr)},
		[]crypto.PrivKey{priv}, []uint64{0}, []uint64{0}, tu.NewTestFee())
	checkValidTx(t, anteHandler, ctx, tx, true)
}

// The node's minimum and the block minimum are one rule, and both now go through
// GasPrice.IsGTE. When this cross-multiplied inline it did not inherit IsGTE's
// guards: a negative gas_wanted flips the sign of one side, so a fee of nothing
// compared as sufficient and the transaction entered the mempool.
//
// Nothing was exploitable -- SetGasMeter runs two lines later and NewGasMeter
// panics on a negative limit -- but the two implementations disagreed on the
// same inputs, and only one of them had been fixed.
func TestMempoolFeeRefusesNonPositiveGasWanted(t *testing.T) {
	t.Parallel()

	minGP, err := std.ParseGasPrice("1ugnot/1000gas")
	require.NoError(t, err)
	ctx := sdk.NewContext(sdk.RunTxModeCheck, nil, &bft.Header{ChainID: "test"}, nil).
		WithMinGasPrices([]std.GasPrice{minGP}).
		// No block gas price, so the node minimum is the only rule in play.
		WithValue(GasPriceContextKey{}, std.GasPrice{})

	feeOf := func(gasWanted, amount int64) std.Fee {
		return std.Fee{GasWanted: gasWanted, GasFee: std.Coin{Denom: "ugnot", Amount: amount}}
	}

	// Controls: the rule still works for real gas, in both directions.
	require.True(t, EnsureSufficientMempoolFees(ctx, feeOf(1000, 10)).IsOK(),
		"paying above the minimum must be accepted")
	require.False(t, EnsureSufficientMempoolFees(ctx, feeOf(1000, 0)).IsOK(),
		"paying nothing for real gas must be refused")

	// A fee of nothing must not become sufficient by negating the gas.
	for _, gasWanted := range []int64{-1, -1000, math.MinInt64} {
		require.False(t, EnsureSufficientMempoolFees(ctx, feeOf(gasWanted, 0)).IsOK(),
			"gas_wanted %d must be refused", gasWanted)
	}
}

// A TRANSACTION SIGNED BY AN OLDER CLIENT STILL ENTERS THE CHAIN. The fee moved
// to the shape the Ledger Cosmos app will parse, and clients build the signature
// payload themselves -- wallets, the genesis tooling, anything holding a key.
// They cannot all ship on the day the node does, and signatures already written
// into a genesis file cannot ship at all. So the handler verifies against the
// current rendering and falls back to the previous one.
//
// See std.VerifySignaturePayload for why taking both is safe rather than merely
// convenient: the two fee key sets are disjoint, so a signature still authorises
// exactly one transaction.
func TestAnteHandlerAcceptsLegacySignBytes(t *testing.T) {
	t.Parallel()

	e := newSingleSignerEnv(t)

	// Signed over the gas_wanted/gas_fee rendering, which is what a client
	// that builds the payload itself may still produce.
	legacyBytes, err := std.GetSignaturePayloadLegacy(e.signDoc())
	require.NoError(t, err)

	// Guard the guard: if the two renderings ever coincide, this test would
	// pass without exercising the fallback at all.
	currentBytes, err := std.GetSignaturePayload(e.signDoc())
	require.NoError(t, err)
	require.NotEqual(t, currentBytes, legacyBytes,
		"the two renderings are identical, so this test proves nothing")

	tx := tu.NewTestTxWithSignBytes(e.msgs, []crypto.PrivKey{e.priv}, e.fee, legacyBytes, "")
	checkValidTx(t, e.anteHandler, e.ctx, tx, false)
}

// AND THE FALLBACK IS NOT A BYPASS. Accepting a second rendering must not widen
// what a signature authorises: bytes signed over one sign doc must still be
// refused against a different one, and nonsense must still be refused outright.
// A fallback that swallowed the failure would pass every test above and this is
// the one that would catch it.
func TestAnteHandlerStillRejectsBadSignatures(t *testing.T) {
	t.Parallel()

	t.Run("signed over a different chain id", func(t *testing.T) {
		t.Parallel()

		e := newSingleSignerEnv(t)
		doc := e.signDoc()
		doc.ChainID = "some-other-chain"
		wrong, err := std.GetSignaturePayloadLegacy(doc)
		require.NoError(t, err)
		tx := tu.NewTestTxWithSignBytes(e.msgs, []crypto.PrivKey{e.priv}, e.fee, wrong, "")
		checkInvalidTx(t, e.anteHandler, e.ctx, tx, false, std.UnauthorizedError{})
	})

	t.Run("signed over a different sequence", func(t *testing.T) {
		t.Parallel()

		e := newSingleSignerEnv(t)
		doc := e.signDoc()
		doc.Sequence = 99
		wrong, err := std.GetSignaturePayloadLegacy(doc)
		require.NoError(t, err)
		tx := tu.NewTestTxWithSignBytes(e.msgs, []crypto.PrivKey{e.priv}, e.fee, wrong, "")
		checkInvalidTx(t, e.anteHandler, e.ctx, tx, false, std.UnauthorizedError{})
	})

	t.Run("not a signature at all", func(t *testing.T) {
		t.Parallel()

		e := newSingleSignerEnv(t)
		tx := std.NewTx(e.msgs, e.fee, []std.Signature{{
			PubKey: e.priv.PubKey(), Signature: []byte("nope"),
		}}, "")
		checkInvalidTx(t, e.anteHandler, e.ctx, tx, false, std.UnauthorizedError{})
	})
}

// A SIGNATURE MATCHING NEITHER RENDERING ENCODES THE MSGS ONCE. CheckTx rejects
// it without collecting the fee, so a second full encoding of attacker-sized msgs
// for the legacy fallback would be work nobody pays for.
func TestAnteHandlerBadSignatureEncodesMsgsOnce(t *testing.T) {
	// Not parallel: the allocation count reads the whole process.
	e := newSingleSignerEnv(t)

	// Encoding renders every coin through fmt, so each encoding of these msgs
	// costs at least one allocation per coin.
	send := make(std.Coins, 10000)
	for i := range send {
		send[i] = std.NewCoin("ugnot", int64(i+1))
	}
	e.msgs = []std.Msg{tu.MockMsgCall{Caller: e.msgs[0].GetSigners()[0], Send: send}}
	tx := std.NewTx(e.msgs, e.fee, []std.Signature{{
		PubKey: e.priv.PubKey(), Signature: make([]byte, 64),
	}}, "")

	encode := func() {
		_, err := std.GetSignaturePayload(e.signDoc())
		require.NoError(t, err)
	}
	encode() // Fills the codec's type cache, which is not per-encoding work.
	oneEncoding := allocations(encode)
	rejection := allocations(func() {
		checkInvalidTx(t, e.anteHandler, e.ctx, tx, false, std.UnauthorizedError{})
	})

	require.Greater(t, oneEncoding, uint64(len(send)))
	require.Less(t, rejection, oneEncoding*3/2,
		"rejecting took %d allocations, one encoding of the msgs %d", rejection, oneEncoding)
}

// A BAD SIGNATURE AFTER VALID ONES ALSO ENCODES THE MSGS ONCE. Each signer's
// payload differs only in its account number and sequence, so encoding the
// msgs once per signer would let seven accounts multiply the unpaid work.
func TestAnteHandlerBadLastSignatureEncodesMsgsOnce(t *testing.T) {
	// Not parallel: the allocation count reads the whole process.
	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk,
		DefaultSigVerificationGasConsumer, defaultAnteOptions())

	const signers = 7 // DefaultTxSigLimit
	var privs []crypto.PrivKey
	var msgs []std.Msg
	for i := range signers {
		priv, _, addr := tu.KeyTestPubAddr()
		acc := env.acck.NewAccountWithAddress(env.ctx, addr)
		acc.SetCoins(tu.NewTestCoins())
		require.NoError(t, acc.SetAccountNumber(uint64(i)))
		env.acck.SetAccount(env.ctx, acc)
		privs = append(privs, priv)
		msgs = append(msgs, tu.MockMsgCall{Caller: addr})
	}
	send := make(std.Coins, 10000)
	for i := range send {
		send[i] = std.NewCoin("ugnot", int64(i+1))
	}
	msgs[0] = tu.MockMsgCall{Caller: msgs[0].GetSigners()[0], Send: send}

	fee := tu.NewTestFee()
	fee.GasWanted = 1_000_000
	tx := std.NewTx(msgs, fee, nil, "")
	for i, priv := range privs {
		sig := std.Signature{PubKey: priv.PubKey(), Signature: make([]byte, 64)}
		if i < signers-1 {
			signBytes, err := tx.GetSignBytes(env.ctx.ChainID(), uint64(i), 0)
			require.NoError(t, err)
			sig.Signature, err = priv.Sign(signBytes)
			require.NoError(t, err)
		}
		tx.Signatures = append(tx.Signatures, sig)
	}

	encode := func() {
		_, err := tx.GetSignBytes(env.ctx.ChainID(), 0, 0)
		require.NoError(t, err)
	}
	encode() // Fills the codec's type cache, which is not per-encoding work.
	oneEncoding := allocations(encode)
	rejection := allocations(func() {
		checkInvalidTx(t, anteHandler, env.ctx, tx, false, std.UnauthorizedError{})
	})

	require.Greater(t, oneEncoding, uint64(len(send)))
	require.Less(t, rejection, oneEncoding*3/2,
		"rejecting took %d allocations, one encoding of the msgs %d", rejection, oneEncoding)
}

// allocations returns the number of heap allocations the process made while f
// ran.
func allocations(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.Mallocs - before.Mallocs
}

// singleSignerEnv is a funded account with number 0 and sequence 0, the handler
// that judges its transactions, and a message and fee for it to sign. Every test
// builds its own: the ante handler writes to the store before it reaches
// signature verification, and the store is not safe for concurrent use.
type singleSignerEnv struct {
	anteHandler sdk.AnteHandler
	ctx         sdk.Context
	priv        crypto.PrivKey
	msgs        []std.Msg
	fee         std.Fee
}

func newSingleSignerEnv(t *testing.T) singleSignerEnv {
	t.Helper()

	env := setupTestEnv()
	anteHandler := NewAnteHandler(env.acck, env.bankk,
		DefaultSigVerificationGasConsumer, defaultAnteOptions())
	ctx := env.ctx

	priv, _, addr := tu.KeyTestPubAddr()
	acc := env.acck.NewAccountWithAddress(ctx, addr)
	acc.SetCoins(tu.NewTestCoins())
	require.NoError(t, acc.SetAccountNumber(0))
	env.acck.SetAccount(ctx, acc)

	return singleSignerEnv{
		anteHandler: anteHandler,
		ctx:         ctx,
		priv:        priv,
		msgs:        []std.Msg{tu.NewTestMsg(addr)},
		fee:         tu.NewTestFee(),
	}
}

// signDoc is the document the account's next transaction is signed over.
func (e singleSignerEnv) signDoc() std.SignDoc {
	return std.SignDoc{
		ChainID:       e.ctx.ChainID(),
		AccountNumber: 0,
		Sequence:      0,
		Fee:           e.fee,
		Msgs:          e.msgs,
	}
}
