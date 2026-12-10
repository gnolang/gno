package auth

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"slices"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/overflow"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	"github.com/gnolang/gno/tm2/pkg/std"
	"github.com/gnolang/gno/tm2/pkg/store"
)

// simulation signature values used to estimate gas consumption
var simSecp256k1Pubkey secp256k1.PubKeySecp256k1

func init() {
	// This decodes a valid hex string into a sepc256k1Pubkey for use in transaction simulation
	bz, _ := hex.DecodeString("035AD6810A47F073553FF30D2FCC7E0D3B1C0B74B61A1AAA2582344037151E143A")
	copy(simSecp256k1Pubkey[:], bz)
}

// SignatureVerificationGasConsumer is the type of function that is used to both consume gas when verifying signatures
// and also to accept or reject different types of PubKey's. This is where apps can define their own PubKey
type SignatureVerificationGasConsumer = func(meter store.GasMeter, sig []byte, pubkey crypto.PubKey, params Params) sdk.Result

type AnteOptions struct {
	// If verifyGenesisSignatures is false, does not check signatures when Height==0.
	// This is useful for development, and maybe production chains.
	// Always check your settings and inspect genesis transactions.
	VerifyGenesisSignatures bool

	// RequireSigForSimulate reports whether tx must have its signatures
	// cryptographically verified even in simulate mode.
	//
	// Simulate normally skips verification so a caller can estimate gas
	// without holding a key. That is safe only for messages whose
	// authorization does not depend on who signed: `.app/simulate` is a
	// public query that executes the messages, so for a message authorized
	// by signer identity the skip would let an unauthenticated caller name
	// somebody else's address and have it accepted. Applications set this
	// for those message types.
	//
	// A missing or miscounted signature is already refused for every mode by
	// tx.ValidateBasic below, so this only closes the verification gap.
	//
	// Note for callers that estimate gas without signing: a tx containing a
	// message selected by this predicate must carry a real signature, not a
	// pubkey-only placeholder.
	RequireSigForSimulate func(tx std.Tx) bool
}

// NewAnteHandler returns an AnteHandler that checks and increments sequence
// numbers, checks signatures & account numbers, and deducts fees from the first
// signer.
func NewAnteHandler(ak AccountKeeper, bank BankKeeperI, sigGasConsumer SignatureVerificationGasConsumer, opts AnteOptions) sdk.AnteHandler {
	return func(
		ctx sdk.Context, tx std.Tx, simulate bool,
	) (newCtx sdk.Context, res sdk.Result, abort bool) {
		// Ensure that the gas wanted is not greater than the max allowed.
		consParams := ctx.ConsensusParams()
		if consParams.Block.MaxGas == -1 {
			// no gas bounds (not recommended)
		} else if consParams.Block.MaxGas < tx.Fee.GasWanted {
			// tx gas-wanted too large.
			res = abciResult(std.ErrInvalidGasWanted(
				fmt.Sprintf(
					"invalid gas-wanted; got: %d block-max-gas: %d",
					tx.Fee.GasWanted, consParams.Block.MaxGas,
				),
			))
			return ctx, res, true
		}

		// Ensure that the provided fees meet a minimum threshold for the validator,
		// if this is a CheckTx. This is only for local mempool purposes, and thus
		// is only run upon checktx.
		if ctx.IsCheckTx() && !simulate {
			res := EnsureSufficientMempoolFees(ctx, tx.Fee)
			if !res.IsOK() {
				return ctx, res, true
			}
		}

		newCtx = SetGasMeter(ctx, tx.Fee.GasWanted)

		// AnteHandlers must have their own defer/recover in order for the BaseApp
		// to know how much gas was used! This is because the GasMeter is created in
		// the AnteHandler, but if it panics the context won't be set properly in
		// runTx's recover call.
		defer func() {
			if r := recover(); r != nil {
				switch ex := r.(type) {
				case store.OutOfGasError:
					gasUsed := newCtx.GasMeter().GasConsumed()
					maxGas := int64(-1)
					if cp := newCtx.ConsensusParams(); cp != nil && cp.Block != nil {
						maxGas = cp.Block.MaxGas
					}
					log := store.OutOfGasLog(gasUsed, tx.Fee.GasWanted, maxGas, ex.Descriptor, true)
					res = abciResult(std.ErrOutOfGas(log))

					res.GasWanted = tx.Fee.GasWanted
					res.GasUsed = gasUsed
					abort = true
				default:
					panic(r)
				}
			}
		}()

		// Get params from context.
		params := ctx.Value(AuthParamsContextKey{}).(Params)
		if res := ValidateSigCount(tx, params); !res.IsOK() {
			return newCtx, res, true
		}

		if err := tx.ValidateBasic(); err != nil {
			return newCtx, abciResult(err), true
		}

		// A signature's public key is optional once its account has stored
		// one, and the sign payload does not include it, so a relayer could
		// strip it and restate the tx under a new hash. Require it before any
		// fee or sequence change, except in simulation and at genesis
		// (replayed history included), where nothing is relayed.
		if !simulate && ctx.BlockHeight() != 0 && !IsGenesisReplay(ctx) {
			for i, sig := range tx.GetSignatures() {
				if sig.PubKey == nil {
					return newCtx, abciResult(std.ErrInvalidPubKey(
						fmt.Sprintf("signature %d has no public key", i))), true
				}
			}
		}

		// Mulp, not a bare multiply: TxSizeCostPerByte is only validated positive,
		// so an absurd one wraps. Some wraps land negative and the meter refuses
		// them, but others land small and positive -- a 4096-byte transaction
		// charged 4096 gas for its size, silently. Panic on the overflow instead,
		// as the same per-byte multiply does in gno.land/pkg/sdk/vm.
		newCtx.GasMeter().ConsumeGas(
			overflow.Mulp(params.TxSizeCostPerByte, store.Gas(len(newCtx.TxBytes()))), "txSize")

		if res := ValidateMemo(tx, params); !res.IsOK() {
			return newCtx, res, true
		}

		signerAddrs := tx.GetSigners()
		signerAccs := make([]std.Account, len(signerAddrs))
		stdSigs := tx.GetSignatures()
		isGenesis := ctx.BlockHeight() == 0
		sessionAccounts := map[crypto.Address]std.DelegatedAccount{}

		// ——— Phase 1: Resolve all signers ———

		for i, signerAddr := range signerAddrs {
			signerAccs[i], res = GetSignerAcc(newCtx, ak, signerAddr)
			if !res.IsOK() {
				return newCtx, res, true
			}
			// A frozen account may not sign anything, including through a
			// session: signerAddr is the master either way. Checked before fees
			// are deducted, so it cannot spend itself down on gas either.
			if fa, ok := signerAccs[i].(std.AccountFreezer); ok && fa.IsFrozen() {
				return newCtx, abciResult(std.ErrUnauthorized(
					fmt.Sprintf("account %s is frozen", signerAddr))), true
			}

			if !stdSigs[i].SessionAddr.IsZero() {
				// So may a frozen session key, though it signs as its master.
				// Its bit is on the account at the key's own address, which the
				// freeze creates when there is none: the session account lives
				// under its master and cannot be found from that address. Read
				// unmetered, like GetParams, so a session tx costs no more gas.
				sessionAcc := ak.GetAccount(newCtx.WithGasMeter(nil), stdSigs[i].SessionAddr)
				if fa, ok := sessionAcc.(std.AccountFreezer); ok && fa.IsFrozen() {
					return newCtx, abciResult(std.ErrUnauthorized(
						fmt.Sprintf("session key %s is frozen", stdSigs[i].SessionAddr))), true
				}
				sa := ak.GetSessionAccount(newCtx, signerAddr, stdSigs[i].SessionAddr)
				if sa == nil {
					return newCtx, abciResult(std.ErrUnauthorized("unknown session")), true
				}
				da := sa.(std.DelegatedAccount)
				if da.GetExpiresAt() > 0 && newCtx.BlockTime().Unix() >= da.GetExpiresAt() {
					return newCtx, abciResult(std.ErrSessionExpired(fmt.Sprintf(
						"session expired: expires_at=%d, block_time=%d",
						da.GetExpiresAt(), newCtx.BlockTime().Unix()))), true
				}
				sessionAccounts[signerAddr] = da
			}
		}

		// ——— Phase 2: Pre-check session outflow, then deduct gas fees ———

		// Phase 2a: If the first signer is a session, pre-check its total
		// declared outflow (gas fee + each msg's SpendForSigner) against
		// the session's remaining SpendLimit BEFORE any deduction. This
		// rejects obviously-over-limit session-signed txs without charging
		// gas, preventing a mempool-gas-bleed attack where a compromised
		// session could submit many doomed txs and bleed gas from master
		// on each ante Phase 2 commit.
		//
		// Msgs that don't implement std.SpendEstimator are skipped here;
		// the bank.Keeper.SendCoins session hook still catches their
		// actual outflow at execution time, so correctness is unchanged —
		// this pre-check is purely a gas-efficiency optimization.
		if da, ok := sessionAccounts[signerAddrs[0]]; ok {
			total := sessionSpendTotal(tx, signerAddrs[0])
			if err := CheckSessionSpend(da, total, newCtx.BlockTime().Unix()); err != nil {
				return newCtx, abciResult(err), true
			}
		}

		// Phase 2b: Deduct gas fees from first signer (always master).
		if !tx.Fee.GasFee.IsZero() {
			// Gas fees count against session spend limits.
			if da, ok := sessionAccounts[signerAddrs[0]]; ok {
				if err := DeductSessionSpend(da, std.Coins{tx.Fee.GasFee}, newCtx.BlockTime().Unix()); err != nil {
					return newCtx, abciResult(err), true
				}
				// SpendUsed updated on in-memory da; persisted in Phase 3.
			}
			res = DeductFees(bank, newCtx, signerAccs[0], ak.FeeCollectorAddress(ctx), std.Coins{tx.Fee.GasFee})
			if !res.IsOK() {
				return newCtx, res, true
			}
			// reload the account as fees have been deducted
			signerAccs[0] = ak.GetAccount(newCtx, signerAddrs[0])
		}

		// ——— Phase 3: Verify signatures, increment sequences ———

		// Simulate normally skips verification; see RequireSigForSimulate
		// for why some messages cannot afford that. Nothing below changes
		// the predicate's answer, so it is asked once, not once per signature.
		verifySig := !simulate ||
			(opts.RequireSigForSimulate != nil && opts.RequireSigForSimulate(tx))

		// The last payload built and the account number and sequence it was
		// built for: each signer's differs from it in those two values only.
		var prevSignBytes []byte
		var prevAccNum, prevAccSeq uint64

		for i, sig := range stdSigs {
			if isGenesis && !opts.VerifyGenesisSignatures {
				continue
			}
			// Hardfork genesis replay: historical and patched txs carry a
			// BlockHeight > 0 overridden for faithful re-execution, so the
			// isGenesis check above misses them. When the operator opted
			// into --skip-genesis-sig-verification, skip their signature
			// check too — the whole replayed genesis is vouched for by its
			// agreed sha256, and a rewritten (patched) body can no longer
			// verify by design. isGenesis is left untouched so the
			// accNum/accSeq sign-bytes logic below still uses source values.
			if !opts.VerifyGenesisSignatures {
				if IsGenesisReplay(ctx) {
					// The signer's address commits to this key, and the VM
					// banker tells a user account by it. An ML-DSA-65 key the
					// adoption rules refuse is not stored: binding it is
					// exactly what those rules keep out of state.
					if acc := signerAccs[i]; acc.GetPubKey() == nil && sig.PubKey != nil && sig.PubKey.Address() == acc.GetAddress() &&
						CheckMLDSA65Adoption(sig.PubKey, params) == nil {
						acc.SetPubKey(sig.PubKey)
						ak.SetAccount(newCtx, acc)
					}
					continue
				}
			}

			da, isSession := sessionAccounts[signerAddrs[i]]

			// Pick the account that holds the pubkey + sequence.
			var sigAcc std.Account
			if isSession {
				sigAcc = da.(std.Account)
			} else {
				sigAcc = signerAccs[i]
			}

			// Resolve pubkey.
			pubKey := sig.PubKey
			if pubKey == nil {
				// No pubkey in signature — use stored key.
				pubKey = sigAcc.GetPubKey()
			} else if sigAcc.GetPubKey() == nil {
				// First tx: set pubkey on account.
				//
				// Asymmetry between master and session accounts is intentional.
				// For MASTER accounts, we MUST verify that the supplied pubkey
				// hashes to the signer address, because master addresses are
				// derived lazily on first interaction — the first signer to
				// claim a never-seen address can fix its pubkey, so we must
				// reject an address-mismatched pubkey to prevent pubkey squats.
				//
				// For SESSION accounts, the address was set at CREATION time
				// via keeper.NewSessionAccount using msg.SessionKey.Address()
				// (see auth/keeper.go:NewSessionAccount). The handler already
				// enforced that sessionAddr == msg.SessionKey.Address() and
				// rejected collisions with existing accounts. So by the time
				// we reach this branch for a session, sigAcc.GetAddress() is
				// guaranteed to equal the pubkey's derived address — there's
				// nothing to verify.
				if !isSession {
					// For master accounts, verify pubkey matches address.
					if pubKey.Address() != sigAcc.GetAddress() {
						return newCtx, abciResult(std.ErrInvalidPubKey(
							fmt.Sprintf("PubKey does not match Signer address %s", sigAcc.GetAddress()))), true
					}
					// Binding a key is adoption. A session key was adopted
					// by MsgCreateSession, which applied the same rules.
					if err := CheckMLDSA65Adoption(pubKey, params); err != nil {
						return newCtx, abciResult(err), true
					}
				}
				sigAcc.SetPubKey(pubKey)
			} else {
				// Both sig.PubKey and stored pubkey exist — they must match.
				if !bytes.Equal(pubKey.Bytes(), sigAcc.GetPubKey().Bytes()) {
					return newCtx, abciResult(std.ErrUnauthorized("signature verification failed; verify correct account, sequence, and chain-id")), true
				}
				pubKey = sigAcc.GetPubKey()
			}
			if pubKey == nil {
				return newCtx, abciResult(std.ErrInvalidPubKey("PubKey not found")), true
			}

			// Sign bytes: sigAcc's own AccountNumber and Sequence.
			// At genesis, both are zero regardless of actual values.
			var accNum, accSeq uint64
			if !isGenesis {
				accNum = sigAcc.GetAccountNumber()
				accSeq = sigAcc.GetSequence()
			}
			// Built only when verified: the build is unmetered and simulate skips
			// verification. verifySig is true on every consensus path. Only the
			// first signer encodes the msgs, so a bad signature after valid ones
			// costs one encoding, not one per signer.
			var signBytes []byte
			if verifySig {
				var err error
				if prevSignBytes == nil {
					signBytes, err = tx.GetSignBytes(
						newCtx.ChainID(),
						accNum,
						accSeq,
					)
				} else {
					signBytes, err = std.GetSignaturePayloadFrom(
						tx.SignDoc(newCtx.ChainID(), accNum, accSeq),
						prevSignBytes, prevAccNum, prevAccSeq,
					)
				}
				if err != nil {
					return newCtx, abciResult(std.ErrInternal("getting sign bytes")), true
				}
				prevSignBytes, prevAccNum, prevAccSeq = signBytes, accNum, accSeq
			}

			if res := sigGasConsumer(newCtx.GasMeter(), sig.Signature, pubKey, params); !res.IsOK() {
				return newCtx, res, true
			}

			if verifySig && !pubKey.VerifyBytes(signBytes, sig.Signature) {
				// Either payload rendering is accepted; std.VerifySignaturePayload
				// holds the argument for why that is safe.
				//
				// Spelled out here rather than delegated to that helper because
				// the payload is built above, before gas is charged, and
				// delegating would reorder those steps on the consensus path.
				// The legacy encoding cannot fail once the one above succeeded
				// -- the two differ only in the fee's plain fields -- so lerr
				// carries nothing the first marshal did not already report.
				// Gas was charged above for one verification, so the legacy
				// payload reuses signBytes rather than encoding the msgs again.
				legacySignBytes, lerr := std.GetSignaturePayloadLegacyFrom(
					tx.SignDoc(newCtx.ChainID(), accNum, accSeq),
					signBytes,
				)
				if lerr != nil || !pubKey.VerifyBytes(legacySignBytes, sig.Signature) {
					return newCtx, abciResult(std.ErrUnauthorized("signature verification failed; verify correct account, sequence, and chain-id")), true
				}
			}
			if isSession {
				sigAcc.SetSequence(sigAcc.GetSequence() + 1)
				ak.SetSessionAccount(newCtx, signerAddrs[i], sigAcc)
			} else {
				sigAcc.SetSequence(sigAcc.GetSequence() + 1)
				ak.SetAccount(newCtx, signerAccs[i])
			}
		}

		// ——— Phase 4: Propagate session accounts in context ———

		if len(sessionAccounts) > 0 {
			newCtx = newCtx.WithValue(std.SessionAccountsContextKey{}, sessionAccounts)
		}

		return newCtx, sdk.Result{GasWanted: tx.Fee.GasWanted}, false
	}
}

// GetSignerAcc returns an account for a given address that is expected to sign
// a transaction.
func GetSignerAcc(ctx sdk.Context, ak AccountKeeper, addr crypto.Address) (std.Account, sdk.Result) {
	if acc := ak.GetAccount(ctx, addr); acc != nil {
		return acc, sdk.Result{}
	}
	return nil, abciResult(std.ErrUnknownAddress(fmt.Sprintf("account %s does not exist", addr)))
}

// ValidateSigCount validates that the transaction has a valid cumulative total
// amount of signatures.
func ValidateSigCount(tx std.Tx, params Params) sdk.Result {
	stdSigs := tx.GetSignatures()

	sigCount := 0
	for i := range stdSigs {
		sigCount += std.CountSubKeys(stdSigs[i].PubKey)
		if int64(sigCount) > params.TxSigLimit {
			return abciResult(std.ErrTooManySignatures(
				fmt.Sprintf("signatures: %d, limit: %d", sigCount, params.TxSigLimit),
			))
		}
	}

	return sdk.Result{}
}

// ValidateMemo validates the memo size.
func ValidateMemo(tx std.Tx, params Params) sdk.Result {
	memoLength := len(tx.GetMemo())
	if int64(memoLength) > params.MaxMemoBytes {
		return abciResult(std.ErrMemoTooLarge(
			fmt.Sprintf(
				"maximum number of bytes is %d but received %d bytes",
				params.MaxMemoBytes, memoLength,
			),
		))
	}

	return sdk.Result{}
}

// DefaultSigVerificationGasConsumer is the default implementation of
// SignatureVerificationGasConsumer. It consumes gas for signature verification
// based upon the public key type. The cost is fetched from the given params
// and is matched by the concrete type.
func DefaultSigVerificationGasConsumer(
	meter store.GasMeter, sig []byte, pubkey crypto.PubKey, params Params,
) sdk.Result {
	switch pubkey := pubkey.(type) {
	case ed25519.PubKeyEd25519:
		meter.ConsumeGas(params.SigVerifyCostED25519, "ante verify: ed25519")
		return sdk.Result{}

	case secp256k1.PubKeySecp256k1:
		meter.ConsumeGas(params.SigVerifyCostSecp256k1, "ante verify: secp256k1")
		return sdk.Result{}

	case mldsa65.PubKeyMLDSA65:
		// The verification stop, checked before any gas is charged. Every
		// signer key reaches this function on its way to VerifyBytes: the key
		// carried in the signature, the one stored on the account, a session
		// key, and each signed multisig leaf through the recursion below.
		// Adoption (mldsa65_enabled) is not checked here: a bound key keeps
		// verifying while adoption is paused.
		if params.MLDSA65VerifyHalted {
			return abciResult(errMLDSA65Halted())
		}
		meter.ConsumeGas(params.SigVerifyCostMLDSA65, "ante verify: mldsa65")
		return sdk.Result{}

	case multisig.PubKeyMultisigThreshold:
		// Bound the depth and the total size of the recursion below before
		// decoding anything: the key alone decides both, and each level costs a
		// decode of whatever signature bytes remain. ValidateSigCount bounds
		// neither, because std.CountSubKeys counts leaves: a chain of 1-of-1
		// keys has exactly one however deep it runs, and a constituent holding
		// no keys at all has none however many of them are listed.
		if err := pubkey.ValidateStructure(); err != nil {
			return abciResult(std.ErrInvalidPubKey(err.Error()))
		}
		// Unsigned leaves never reach the recursion below, so while
		// verification is halted a key holding an ML-DSA-65 constituent is
		// refused as a whole here, whether or not that constituent signed.
		// ValidateStructure above bounds the walk.
		if params.MLDSA65VerifyHalted && ContainsMLDSA65(pubkey) {
			return abciResult(errMLDSA65Halted())
		}

		var multisignature multisig.Multisignature
		// sig is the signature field of an untrusted transaction, so this must
		// not be MustUnmarshal: arbitrary bytes there would panic out of the
		// ante handler, whose own recover only handles OutOfGasError, and be
		// caught by runTx's blanket recover as an ErrInternal with a stack
		// trace. The amino error is not reported back because it renders the
		// offending buffer as hex, and the buffer is caller-sized. Canonical,
		// as in PubKeyMultisigThreshold.VerifyBytes: the transaction's own
		// canonical check sees these bytes as opaque.
		if err := amino.UnmarshalCanonical(sig, &multisignature); err != nil {
			return abciResult(std.ErrUnauthorized("signature is not a valid multisignature"))
		}

		return consumeMultisignatureVerificationGas(meter, multisignature, pubkey, params)

	default:
		return abciResult(std.ErrInvalidPubKey(fmt.Sprintf("unrecognized public key type: %T", pubkey)))
	}
}

// ContainsMLDSA65 reports whether pubkey is an ML-DSA-65 key or holds one as a
// multisig constituent at any depth.
func ContainsMLDSA65(pubkey crypto.PubKey) bool {
	switch pk := pubkey.(type) {
	case mldsa65.PubKeyMLDSA65:
		return true
	case multisig.PubKeyMultisigThreshold:
		if slices.ContainsFunc(pk.PubKeys, ContainsMLDSA65) {
			return true
		}
	}
	return false
}

// SatisfiableByMLDSA65Only reports whether ML-DSA-65 signatures alone can
// satisfy pubkey: it is an ML-DSA-65 key, or a multisig with at least
// threshold constituents that are. Call it on a key whose structure is
// already bounded (multisig ValidateStructure) or built locally.
func SatisfiableByMLDSA65Only(pubkey crypto.PubKey) bool {
	return satisfiableBy(pubkey, true)
}

// SatisfiableWithoutMLDSA65 reports whether curve signatures alone can
// satisfy pubkey, the mirror of SatisfiableByMLDSA65Only. A key holding an
// ML-DSA-65 constituent for which both are false is a hybrid: every way to
// sign with it needs an ML-DSA-65 signature and a curve signature. Signing
// is monotone, so "every satisfying set of signers holds an ML-DSA-65 leaf"
// is "the curve leaves alone do not satisfy it", and the same the other way.
func SatisfiableWithoutMLDSA65(pubkey crypto.PubKey) bool {
	return satisfiableBy(pubkey, false)
}

// satisfiableBy reports whether the leaves that are ML-DSA-65 keys (mldsa
// true) or the leaves that are not (mldsa false) can meet pubkey's threshold
// on their own.
func satisfiableBy(pubkey crypto.PubKey, mldsa bool) bool {
	switch pk := pubkey.(type) {
	case mldsa65.PubKeyMLDSA65:
		return mldsa
	case multisig.PubKeyMultisigThreshold:
		var n uint
		for _, sub := range pk.PubKeys {
			if satisfiableBy(sub, mldsa) {
				n++
			}
		}
		return n >= pk.K
	}
	return !mldsa
}

// CheckMLDSA65Adoption returns the error for binding pubkey to an account or
// a session, or nil. Keys holding no ML-DSA-65 constituent always pass. One
// that does needs adoption enabled, verification not halted, and, unless
// standalone keys are allowed, the hybrid shape: no way to satisfy it with
// ML-DSA-65 signatures alone, and none with curve signatures alone. Only
// adoption checks the shape, so allowing standalone keys and later
// disallowing them strands nobody.
func CheckMLDSA65Adoption(pubkey crypto.PubKey, params Params) error {
	// The key may come from an untrusted tx: bound the walks below first,
	// as DefaultSigVerificationGasConsumer does before its own.
	if ms, ok := pubkey.(multisig.PubKeyMultisigThreshold); ok {
		if err := ms.ValidateStructure(); err != nil {
			return std.ErrInvalidPubKey(err.Error())
		}
	}
	if !ContainsMLDSA65(pubkey) {
		return nil
	}
	if !params.MLDSA65Enabled {
		return std.ErrInvalidPubKey(
			"new ML-DSA-65 keys are not accepted on this chain: auth param mldsa65_enabled is false")
	}
	if params.MLDSA65VerifyHalted {
		return errMLDSA65Halted()
	}
	if !params.MLDSA65StandaloneAllowed && (SatisfiableByMLDSA65Only(pubkey) || SatisfiableWithoutMLDSA65(pubkey)) {
		return std.ErrInvalidPubKey(
			"ML-DSA-65 key must be a hybrid: a multisig that requires both an ML-DSA-65 and a curve signature (auth param mldsa65_standalone_allowed is false)")
	}
	return nil
}

func errMLDSA65Halted() error {
	return std.ErrInvalidPubKey(
		"ML-DSA-65 verification is halted on this chain: auth param mldsa65_verify_halted is true")
}

// consumeMultisignatureVerificationGas consumes gas for each signed subkey of
// pubkey.
//
// The returned result MUST be checked by the caller: it is what rejects subkeys
// whose type is not recognized as a signing key type. Dropping it would let a
// key type that VerifyBytes handles but this function does not (e.g. a mock key
// with trivially forgeable signatures) reach PubKeyMultisigThreshold.VerifyBytes
// as a constituent key, forging the multisig signature as a whole.
func consumeMultisignatureVerificationGas(meter store.GasMeter,
	sig multisig.Multisignature, pubkey multisig.PubKeyMultisigThreshold,
	params Params,
) sdk.Result {
	// Establish the shape of the signature against the key before walking it: a
	// bit array whose ExtraBitsStored runs past the end of its Elems decodes
	// perfectly well, so the amino error above does not catch it, and then makes
	// Size() report more bits than are stored — which the walk below indexes.
	// One implementation, shared with PubKeyMultisigThreshold.VerifyBytes, so
	// that the two cannot come to disagree about which shapes are walkable.
	if err := sig.ValidateBasic(pubkey); err != nil {
		return abciResult(std.ErrUnauthorized(err.Error()))
	}

	size := sig.BitArray.Size()
	sigIndex := 0
	for i := range size {
		if sig.BitArray.GetIndex(i) {
			if res := DefaultSigVerificationGasConsumer(meter, sig.Sigs[sigIndex], pubkey.PubKeys[i], params); !res.IsOK() {
				return res
			}
			sigIndex++
		}
	}
	return sdk.Result{}
}

// DeductFees deducts fees from the given account.
//
// NOTE: We could use the CoinKeeper (in addition to the AccountKeeper, because
// the CoinKeeper doesn't give us accounts), but it seems easier to do this.
func DeductFees(bk BankKeeperI, ctx sdk.Context, acc std.Account, collector crypto.Address, fees std.Coins) sdk.Result {
	if !fees.IsValid() {
		return abciResult(std.ErrInsufficientFee(fmt.Sprintf("invalid fee amount: %s", fees)))
	}

	// Verify the account has enough funds to pay for fees, one fee denom at a
	// time. Read through the bank rather than acc.GetCoins(): a balance does not
	// necessarily live in the account object, since realm-issued denoms have
	// their own keys, and the fee denom is whatever the transaction names.
	// Reading only the fee denoms also keeps this independent of how many other
	// denoms the payer happens to hold.
	addr := acc.GetAddress()
	for _, fee := range fees {
		if balance := bk.GetCoin(ctx, addr, fee.Denom); balance < fee.Amount {
			return abciResult(std.ErrInsufficientFunds(
				fmt.Sprintf("insufficient funds to pay for fees; %d%s < %s", balance, fee.Denom, fee),
			))
		}
	}

	// Sending coins is unrestricted to pay for gas fees
	err := bk.SendCoinsUnrestricted(ctx, addr, collector, fees)
	if err != nil {
		return abciResult(err)
	}

	return sdk.Result{}
}

// EnsureSufficientMempoolFees verifies that the given transaction has supplied
// enough fees to cover a proposer's minimum fees. A result object is returned
// indicating success or failure.
//
// Contract: This should only be called during CheckTx as it cannot be part of
// consensus.
func EnsureSufficientMempoolFees(ctx sdk.Context, fee std.Fee) sdk.Result {
	minGasPrices := ctx.MinGasPrices()
	blockGasPrice := ctx.Value(GasPriceContextKey{}).(std.GasPrice)
	feeGasPrice := std.GasPrice{
		Gas: fee.GasWanted,
		Price: std.Coin{
			Amount: fee.GasFee.Amount,
			Denom:  fee.GasFee.Denom,
		},
	}
	// check the block gas price
	if blockGasPrice.Price.IsValid() && !blockGasPrice.Price.IsZero() {
		ok, err := feeGasPrice.IsGTE(blockGasPrice)
		if err != nil {
			return abciResult(std.ErrInsufficientFee(
				err.Error(),
			))
		}
		if !ok {
			return abciResult(std.ErrInsufficientFee(
				fmt.Sprintf(
					"insufficient fees; got: {Gas-Wanted: %d, Gas-Fee %s}, fee required: %+v as block gas price", feeGasPrice.Gas, feeGasPrice.Price, blockGasPrice,
				),
			))
		}
	}
	// check min gas price set by the node.
	if len(minGasPrices) == 0 {
		// no minimum gas price (not recommended)
		// TODO: allow for selective filtering of 0 fee txs.
		return sdk.Result{}
	} else {
		fgw := big.NewInt(fee.GasWanted)
		fgd := fee.GasFee.Denom

		for _, gp := range minGasPrices {
			if fgd != gp.Price.Denom {
				continue
			}
			// Decided by GasPrice.IsGTE, the same comparison the block minimum
			// above uses, so one implementation owns the rule. Cross-multiplying
			// here instead meant this copy did not inherit IsGTE's guards: a
			// negative gas_wanted flips the sign of one side, and a fee of nothing
			// then compares as sufficient.
			ok, err := feeGasPrice.IsGTE(gp)
			if err != nil {
				return abciResult(std.ErrInsufficientFee(err.Error()))
			}
			if ok {
				return sdk.Result{}
			}
			// What the fee should have been, for the message. ParseGasPrice
			// refuses a non-positive gp.Gas and IsGTE has already refused a
			// non-positive gas_wanted, so this cannot divide by zero.
			required := new(big.Int).Quo(
				new(big.Int).Mul(fgw, big.NewInt(gp.Price.Amount)),
				big.NewInt(gp.Gas),
			)
			return abciResult(std.ErrInsufficientFee(
				fmt.Sprintf(
					"insufficient fees; got: {Gas-Wanted: %d, Gas-Fee %s}, fee required: %d with %+v as minimum gas price set by the node", feeGasPrice.Gas, feeGasPrice.Price, required, gp,
				),
			))
		}
	}

	return abciResult(std.ErrInsufficientFee(
		fmt.Sprintf(
			"insufficient fees; got: {Gas-Wanted: %d, Gas-Fee %s}, required (one of): %q", feeGasPrice.Gas, feeGasPrice.Price, minGasPrices,
		),
	))
}

// SkipGasMeteringKey is a context key used to bypass gas metering for
// historical tx replay during chain upgrades. When set on the context,
// SetGasMeter installs an infinite gas meter even for non-genesis blocks.
// Used by gnoland's GasReplayMode="source" during genesis replay to
// preserve source-chain outcomes when gas requirements have changed.
type SkipGasMeteringKey struct{}

// GenesisReplayKey is a context key marking a tx delivery as part of InitChain.
// It is set for EVERY such tx, including a fresh chain's own genesis txs -- not
// only history replayed from a previous chain. The hardfork case is why it
// exists: replayed txs carry a BlockHeight > 0 (overridden for faithful
// re-execution), so a ctx.BlockHeight()==0 check under-reports them. But
// callers depend on the broad reading too, so do not narrow it to the hardfork
// case. See IsGenesisReplay.
//
// It never bypasses signature verification on its own: the ante skips
// verification for a replay tx only when the node was also started with
// --skip-genesis-sig-verification (VerifyGenesisSignatures=false). In a
// normally-configured node that flag is unset, so this key has no effect
// on signature verification. Set only by gnoland's InitChainer per-tx
// delivery wrapper.
type GenesisReplayKey struct{}

// IsGenesisReplay reports whether ctx is delivering a transaction as part of
// InitChain, rather than live traffic.
//
// Note the wording: it is true for EVERY tx delivered during InitChain, which
// includes a fresh chain's own genesis txs, not only history replayed from a
// previous chain. gnoland's delivery wrapper sets it unconditionally. Callers
// that want "this is replayed history specifically" must also test the tx's
// metadata; nothing here distinguishes the two, and a fresh launch relies on
// the broad reading -- gno.land's code-submission gate exempts genesis MsgRun
// through exactly this predicate, which is how a chain seeds its first DAO
// members before any allowlist exists.
//
// The predicate belongs beside the key: four places now branch on it — this
// package's ante, gno.land's code-submission gate, and the vm keeper's inert
// and enable paths — and each open-coded `ctx.Value(...).(bool)` is a chance to
// get the key type or the comma-ok wrong silently, in a direction that fails
// open.
func IsGenesisReplay(ctx sdk.Context) bool {
	replay, _ := ctx.Value(GenesisReplayKey{}).(bool)
	return replay
}

// SetGasMeter returns a new context with a gas meter set from a given context.
func SetGasMeter(ctx sdk.Context, gasLimit int64) sdk.Context {
	// Height 0 runs unmetered: consumption is uncapped, so a genesis tx whose
	// gas_wanted is too low still runs to completion instead of being dropped.
	// The fee is charged either way -- genesis txs carry a real gas_fee, and
	// Phase 2b does not exempt them.
	//
	// Simulation is NOT exempt, despite being the case people expect to be.
	// This function is not told whether it is simulating -- there is one call
	// site and it is unconditional -- so a simulated tx above height 0 runs
	// under a real basicGasMeter(GasWanted) like any other. Anything reasoning
	// about what `.app/simulate` can afford has to account for that.
	if ctx.BlockHeight() == 0 {
		return ctx.WithGasMeter(store.NewInfiniteGasMeter())
	}

	// Historical tx replay in source-gas mode: bypass the new VM's gas meter
	// so source-chain outcomes are preserved regardless of gas-metering changes.
	if skip, _ := ctx.Value(SkipGasMeteringKey{}).(bool); skip {
		return ctx.WithGasMeter(store.NewInfiniteGasMeter())
	}

	return ctx.WithGasMeter(store.NewGasMeter(gasLimit))
}

func abciResult(err error) sdk.Result {
	return sdk.ABCIResultFromError(err)
}
