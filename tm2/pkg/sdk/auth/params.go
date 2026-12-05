package auth

import (
	"fmt"
	"strings"

	"github.com/gnolang/gno/tm2/pkg/amino"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/multisig"
	"github.com/gnolang/gno/tm2/pkg/sdk"
	sdkparams "github.com/gnolang/gno/tm2/pkg/sdk/params"
	"github.com/gnolang/gno/tm2/pkg/std"
)

type AuthParamsContextKey struct{}

// Default parameter values
const (
	DefaultMaxMemoBytes           int64 = 65536
	DefaultTxSigLimit             int64 = 7
	DefaultTxSizeCostPerByte      int64 = 10
	DefaultSigVerifyCostED25519   int64 = 590
	DefaultSigVerifyCostSecp256k1 int64 = 1000
	// DefaultSigVerifyCostMLDSA65 scales the ed25519 cost by measured
	// VerifyBytes time; see tm2/adr/pr6537_mldsa65_gas_cost.md.
	DefaultSigVerifyCostMLDSA65 int64 = 1400

	DefaultGasPricesChangeCompressor int64 = 10
	DefaultTargetGasRatio            int64 = 70 //  70% of the MaxGas in a block

	DefaultFeeCollectorName string = "fee_collector"
)

// MaxGasPriceComponent caps governance and dynamic gas price components at
// 10^12, keeping calcBlockGasPrice arithmetic safely within int64 range.
const MaxGasPriceComponent int64 = 1_000_000_000_000

// Params defines the parameters for the auth module.
type Params struct {
	MaxMemoBytes              int64            `json:"max_memo_bytes" yaml:"max_memo_bytes"`
	TxSigLimit                int64            `json:"tx_sig_limit" yaml:"tx_sig_limit"`
	TxSizeCostPerByte         int64            `json:"tx_size_cost_per_byte" yaml:"tx_size_cost_per_byte"`
	SigVerifyCostED25519      int64            `json:"sig_verify_cost_ed25519" yaml:"sig_verify_cost_ed25519"`
	SigVerifyCostSecp256k1    int64            `json:"sig_verify_cost_secp256k1" yaml:"sig_verify_cost_secp256k1"`
	GasPricesChangeCompressor int64            `json:"gas_price_change_compressor" yaml:"gas_price_change_compressor"`
	TargetGasRatio            int64            `json:"target_gas_ratio" yaml:"target_gas_ratio"`
	InitialGasPrice           std.GasPrice     `json:"initial_gasprice"`
	UnrestrictedAddrs         []crypto.Address `json:"unrestricted_addrs" yaml:"unrestricted_addrs"`
	FeeCollector              crypto.Address   `json:"fee_collector" yaml:"fee_collector"`
	// Last on purpose: amino's binary encoding numbers fields by position.
	SigVerifyCostMLDSA65 int64 `json:"sig_verify_cost_mldsa65" yaml:"sig_verify_cost_mldsa65"`
	// MLDSA65Enabled gates ADOPTION of the ML-DSA-65 account key type: while
	// false, no key that is or holds an ML-DSA-65 key is bound to an account
	// (the first tx of an address, genesis replay) or created as a session
	// key. Keys already bound keep verifying: pausing adoption never strands
	// funds. Off by default: docs/LAWS.md requires a GovDAO-approved
	// Cryptography Committee review before a new primitive is used, so a chain
	// turns it on at genesis or through a GovDAO proposal on
	// auth:p:mldsa65_enabled. The zero value is false, so params stored before
	// the field existed read as disabled. See
	// tm2/adr/pr6537_mldsa65_laws_relation.md.
	MLDSA65Enabled bool `json:"mldsa65_enabled" yaml:"mldsa65_enabled"`
	// MLDSA65VerifyHalted is the emergency stop for VERIFICATION: while true,
	// no ML-DSA-65 signature is accepted, from a new key or a bound one, so
	// accounts that need one cannot sign. Only for a break of ML-DSA-65 or of
	// its implementation; see the recovery section of
	// tm2/adr/pr6537_mldsa65_laws_relation.md.
	MLDSA65VerifyHalted bool `json:"mldsa65_verify_halted" yaml:"mldsa65_verify_halted"`
	// MLDSA65StandaloneAllowed admits, at adoption, a key that ML-DSA-65
	// signatures alone can satisfy. While false, the default, only a hybrid
	// is adopted: a multisig that cannot reach its threshold without a curve
	// signature, the additive form docs/LAWS.md:131 and :166 ask for.
	MLDSA65StandaloneAllowed bool `json:"mldsa65_standalone_allowed" yaml:"mldsa65_standalone_allowed"`
}

// NewParams creates a new Params object
func NewParams(maxMemoBytes, txSigLimit, txSizeCostPerByte,
	sigVerifyCostED25519, sigVerifyCostSecp256k1, sigVerifyCostMLDSA65, gasPricesChangeCompressor, targetGasRatio int64,
	feeCollector crypto.Address,
) Params {
	return Params{
		MaxMemoBytes:              maxMemoBytes,
		TxSigLimit:                txSigLimit,
		TxSizeCostPerByte:         txSizeCostPerByte,
		SigVerifyCostED25519:      sigVerifyCostED25519,
		SigVerifyCostSecp256k1:    sigVerifyCostSecp256k1,
		SigVerifyCostMLDSA65:      sigVerifyCostMLDSA65,
		GasPricesChangeCompressor: gasPricesChangeCompressor,
		TargetGasRatio:            targetGasRatio,
		FeeCollector:              feeCollector,
	}
}

// Equals returns a boolean determining if two Params types are identical.
func (p Params) Equals(p2 Params) bool {
	return amino.DeepEqual(p, p2)
}

// DefaultParams returns a default set of parameters.
func DefaultParams() Params {
	return NewParams(
		DefaultMaxMemoBytes,
		DefaultTxSigLimit,
		DefaultTxSizeCostPerByte,
		DefaultSigVerifyCostED25519,
		DefaultSigVerifyCostSecp256k1,
		DefaultSigVerifyCostMLDSA65,
		DefaultGasPricesChangeCompressor,
		DefaultTargetGasRatio,
		crypto.AddressFromPreimage([]byte(DefaultFeeCollectorName)),
	)
}

// String implements the stringer interface.
func (p Params) String() string {
	var builder strings.Builder
	sb := &builder // Pointer for use with fmt.Fprintf
	sb.WriteString("Params: \n")
	fmt.Fprintf(sb, "MaxMemoBytes: %d\n", p.MaxMemoBytes)
	fmt.Fprintf(sb, "TxSigLimit: %d\n", p.TxSigLimit)
	fmt.Fprintf(sb, "TxSizeCostPerByte: %d\n", p.TxSizeCostPerByte)
	fmt.Fprintf(sb, "SigVerifyCostED25519: %d\n", p.SigVerifyCostED25519)
	fmt.Fprintf(sb, "SigVerifyCostSecp256k1: %d\n", p.SigVerifyCostSecp256k1)
	fmt.Fprintf(sb, "SigVerifyCostMLDSA65: %d\n", p.SigVerifyCostMLDSA65)
	fmt.Fprintf(sb, "MLDSA65Enabled: %t\n", p.MLDSA65Enabled)
	fmt.Fprintf(sb, "MLDSA65VerifyHalted: %t\n", p.MLDSA65VerifyHalted)
	fmt.Fprintf(sb, "MLDSA65StandaloneAllowed: %t\n", p.MLDSA65StandaloneAllowed)
	fmt.Fprintf(sb, "GasPricesChangeCompressor: %d\n", p.GasPricesChangeCompressor)
	fmt.Fprintf(sb, "TargetGasRatio: %d\n", p.TargetGasRatio)
	fmt.Fprintf(sb, "FeeCollector: %s\n", p.FeeCollector.String())
	return sb.String()
}

func (p Params) Validate() error {
	if p.MaxMemoBytes <= 0 {
		return fmt.Errorf("invalid max memo bytes: %d", p.MaxMemoBytes)
	}
	if p.TxSigLimit <= 0 {
		return fmt.Errorf("invalid tx signature limit: %d", p.TxSigLimit)
	}
	// TxSigLimit bounds the leaves a transaction may present; multisig's
	// MaxTotalKeys bounds the whole key, and is a compile-time constant this
	// parameter cannot raise. A key spending L leaves and branching at every
	// level is L leaves plus at most L-1 threshold keys above them, so a limit
	// past that admits keys the signature check then rejects with
	// ErrInvalidPubKey — a shape the chain's own limit permits and its verifier
	// refuses. Reject the desynchronised parameter rather than the keys.
	if maxLeaves := int64((multisig.MaxTotalKeys + 1) / 2); p.TxSigLimit > maxLeaves {
		return fmt.Errorf(
			"invalid tx signature limit: %d exceeds %d, the most leaves multisig.MaxTotalKeys (%d) admits",
			p.TxSigLimit, maxLeaves, multisig.MaxTotalKeys)
	}
	if p.SigVerifyCostED25519 <= 0 {
		return fmt.Errorf("invalid ED25519 signature verification cost: %d", p.SigVerifyCostED25519)
	}
	if p.SigVerifyCostSecp256k1 <= 0 {
		return fmt.Errorf("invalid SECK256k1 signature verification cost: %d", p.SigVerifyCostSecp256k1)
	}
	if p.SigVerifyCostMLDSA65 <= 0 {
		return fmt.Errorf("invalid ML-DSA-65 signature verification cost: %d", p.SigVerifyCostMLDSA65)
	}
	if p.TxSizeCostPerByte <= 0 {
		return fmt.Errorf("invalid tx size cost per byte: %d", p.TxSizeCostPerByte)
	}
	if p.GasPricesChangeCompressor <= 0 {
		return fmt.Errorf("invalid gas prices change compressor: %d, it should be larger or equal to 1", p.GasPricesChangeCompressor)
	}
	if p.TargetGasRatio < 0 || p.TargetGasRatio > 100 {
		return fmt.Errorf("invalid target block gas ratio: %d, it should be between 0 and 100, 0 is unlimited", p.TargetGasRatio)
	}
	if p.FeeCollector.IsZero() {
		return fmt.Errorf("invalid fee collector, cannot be empty")
	}
	gp := p.InitialGasPrice
	// A gas price is either unset -- the value DefaultParams uses to leave
	// pricing disabled -- or a genuine ratio with both components positive.
	//
	// "Unset" has to mean "both components are zero" rather than equality with
	// std.GasPrice{}, because the params store is lossy for a zero amount: it
	// marshals a Coin through Coin.String(), which renders "" and drops the
	// denom. A price written as {Gas: 1000, Price: 0ugnot} reads back as
	// {Gas: 1000, Price: {Denom: "", Amount: 0}}, so a struct-equality test
	// accepts it on the way in and rejects it on the way out. WillSetParam
	// re-validates the whole struct it reads from the store, so that asymmetry
	// would panic every later write to any auth param, and ExportGenesis would
	// emit a genesis the node then refuses to load.
	unset := gp.Gas == 0 && gp.Price.Amount == 0
	if !unset {
		// Each degenerate half is a trap on its own. Gas == 0 makes
		// std.GasPrice.IsGTE error out on every fee comparison, so no
		// transaction can be priced at all. Price.Amount == 0 pins the block gas
		// price at zero for good: calcBlockGasPrice returns early on a zero
		// amount and nothing outside InitChainer ever writes a nonzero one back,
		// so a later proposal restoring a real price cannot take effect.
		if gp.Gas <= 0 || gp.Price.Amount <= 0 {
			return fmt.Errorf(
				"invalid initial gas price: gas and price amount must both be positive, got %d gas and %d",
				gp.Gas, gp.Price.Amount)
		}
		// Shape only. tm2 is the generic framework and does not know which
		// denomination the chain it is hosting collects fees in -- genesis names
		// it, the chain's own genesis validation asserts it (see
		// gnoland.validateAuthGenesis), and WillSetParam below keeps governance
		// from moving it afterwards.
		if err := std.ValidateDenom(gp.Price.Denom); err != nil {
			return fmt.Errorf("invalid initial gas price: %w", err)
		}
		if gp.Gas > MaxGasPriceComponent || gp.Price.Amount > MaxGasPriceComponent {
			return fmt.Errorf("invalid initial gas price: gas and price amount must not exceed %d", MaxGasPriceComponent)
		}
	}
	return nil
}

const (
	// feeCollectorPath the params path for the fee collector account address
	feeCollectorPath = "p:fee_collector"

	// frozenAddrsPath lists the accounts governance has frozen. It is not a
	// field of Params: the ante handler decodes Params on every transaction,
	// and this list can hold thousands of addresses that only matter when it
	// changes. The bit on each account is what enforcement reads.
	frozenAddrsPath = "p:frozen_addrs"
)

func (ak AccountKeeper) FeeCollectorAddress(ctx sdk.Context) crypto.Address {
	feeCollector := ak.GetParams(ctx).FeeCollector
	if feeCollector.IsZero() {
		panic("empty `fee_collector` param value")
	}
	return feeCollector
}

func (ak AccountKeeper) SetFeesCollectorAddress(ctx sdk.Context, addr crypto.Address) {
	ak.prmk.SetString(ctx, feeCollectorPath, addr.Bech32().String())
}

func (ak AccountKeeper) SetParams(ctx sdk.Context, params Params) error {
	if err := params.Validate(); err != nil {
		return err
	}
	ak.prmk.SetStruct(ctx, "p", params)
	return nil
}

func (ak AccountKeeper) GetParams(ctx sdk.Context) Params {
	params := Params{}
	// Bypass store-side gas metering for module config reads — these
	// are bootstrap-frequency, in-cache after the first hit, and the
	// caller (AnteHandler/handlers) hasn't necessarily applied the
	// gas config that we'd be metering against yet.
	ak.prmk.GetStruct(ctx.WithGasMeter(nil), "p", &params)
	return params.ApplyLegacyDefaults()
}

// ApplyLegacyDefaults fills fields added after chains were already running,
// so a genesis or stored params written before them still validate and do
// not make ML-DSA-65 verification free. Exported for tools that must judge a
// genesis the way the node boots it.
//
// MLDSA65Enabled is deliberately not filled: its zero value, false, is the
// intended default for params written before it existed.
func (p Params) ApplyLegacyDefaults() Params {
	if p.SigVerifyCostMLDSA65 == 0 {
		p.SigVerifyCostMLDSA65 = DefaultSigVerifyCostMLDSA65
	}
	return p
}

func (ak AccountKeeper) WillSetParam(ctx sdk.Context, key string, value any) {
	if key == frozenAddrsPath {
		// Not a Params field, so there is no struct to decode or revalidate.
		ak.applyFrozenAddrsChange(ctx, sdkparams.MustParamStrings("frozen_addrs", value))
		return
	}
	params := ak.GetParams(ctx)
	switch key {
	case "p:max_memo_bytes":
		params.MaxMemoBytes = sdkparams.MustParamInt64("max_memo_bytes", value)
	case "p:tx_sig_limit":
		params.TxSigLimit = sdkparams.MustParamInt64("tx_sig_limit", value)
	case "p:tx_size_cost_per_byte":
		params.TxSizeCostPerByte = sdkparams.MustParamInt64("tx_size_cost_per_byte", value)
	case "p:sig_verify_cost_ed25519":
		params.SigVerifyCostED25519 = sdkparams.MustParamInt64("sig_verify_cost_ed25519", value)
	case "p:sig_verify_cost_secp256k1":
		params.SigVerifyCostSecp256k1 = sdkparams.MustParamInt64("sig_verify_cost_secp256k1", value)
	case "p:sig_verify_cost_mldsa65":
		params.SigVerifyCostMLDSA65 = sdkparams.MustParamInt64("sig_verify_cost_mldsa65", value)
	case "p:mldsa65_enabled":
		params.MLDSA65Enabled = sdkparams.MustParamBool("mldsa65_enabled", value)
	case "p:mldsa65_verify_halted":
		params.MLDSA65VerifyHalted = sdkparams.MustParamBool("mldsa65_verify_halted", value)
	case "p:mldsa65_standalone_allowed":
		params.MLDSA65StandaloneAllowed = sdkparams.MustParamBool("mldsa65_standalone_allowed", value)
	case "p:gas_price_change_compressor":
		params.GasPricesChangeCompressor = sdkparams.MustParamInt64("gas_price_change_compressor", value)
	case "p:target_gas_ratio":
		params.TargetGasRatio = sdkparams.MustParamInt64("target_gas_ratio", value)
	case feeCollectorPath:
		s := sdkparams.MustParamString("fee_collector", value)
		addr, err := crypto.AddressFromString(s)
		if err != nil {
			panic(fmt.Sprintf("invalid fee_collector address: %v", err))
		}
		params.FeeCollector = addr
	case "p:initial_gasprice":
		s := sdkparams.MustParamString("initial_gasprice", value)
		gp, err := std.ParseGasPrice(s)
		if err != nil {
			panic(fmt.Sprintf("invalid initial_gasprice: %v", err))
		}
		// Governance may move the price, but not the denomination it is quoted
		// in. std.GasPrice.IsGTE refuses to compare prices across denoms, so a
		// switch makes EnsureSufficientMempoolFees reject every transaction --
		// including the proposal that would switch it back, which is why this
		// has to be caught before the write rather than repaired after it. The
		// denom is whatever genesis chose; a price that is still unset has none
		// to preserve, so first enabling pricing is free to pick one.
		if cur := params.InitialGasPrice; cur.Gas != 0 || cur.Price.Amount != 0 {
			if gp.Price.Denom != cur.Price.Denom {
				panic(fmt.Sprintf("invalid initial_gasprice: denomination must stay %q, got %q",
					cur.Price.Denom, gp.Price.Denom))
			}
		}
		params.InitialGasPrice = gp
	case "p:unrestricted_addrs":
		addrs := sdkparams.MustParamStrings("unrestricted_addrs", value)
		// Pass the fresh store-read params, NOT the ctx.Value(AuthParamsContextKey{})
		// snapshot, which is not refreshed between param writes in one transaction.
		ak.applyUnrestrictedAddrsChange(ctx, params, addrs)
	default:
		panic(fmt.Sprintf("unknown auth param key: %q", key))
	}
	if err := params.Validate(); err != nil {
		panic("invalid param: " + err.Error())
	}
}

func (ak AccountKeeper) applyUnrestrictedAddrsChange(ctx sdk.Context, params Params, newAddrs []string) {
	oldSet := make(map[string]struct{}, len(params.UnrestrictedAddrs))
	for _, addr := range params.UnrestrictedAddrs {
		oldSet[addr.String()] = struct{}{}
	}
	// Refuse a bad list before touching any account, with its first bad entry's
	// error: validators must agree on the refusal's text and on the gas it charges.
	newSet := make(map[string]struct{}, len(newAddrs))
	added := make([]crypto.Address, 0, len(newAddrs))
	for _, s := range newAddrs {
		if _, seen := newSet[s]; seen {
			continue // a repeated entry: its account is handled once
		}
		newSet[s] = struct{}{}
		if _, ok := oldSet[s]; ok {
			continue // in both, no change
		}
		addr, err := crypto.AddressFromString(s)
		if err != nil {
			panic(fmt.Sprintf("invalid address: %v", err))
		}
		added = append(added, addr)
	}
	for _, addr := range added {
		ak.setTokenLockWhitelisted(ctx, addr, true)
	}
	for _, addr := range params.UnrestrictedAddrs {
		s := addr.String()
		if _, ok := newSet[s]; ok {
			continue // in both, or a repeated entry already revoked
		}
		newSet[s] = struct{}{}
		ak.setTokenLockWhitelisted(ctx, addr, false)
	}
}

// setTokenLockWhitelisted grants or revokes addr's right to send a locked
// token, by the flag on its account; an address with no account is skipped.
func (ak AccountKeeper) setTokenLockWhitelisted(ctx sdk.Context, addr crypto.Address, whitelisted bool) {
	acc := ak.GetAccount(ctx, addr)
	uacc, ok := acc.(std.AccountUnrestricter)
	if !ok {
		return
	}
	uacc.SetTokenLockWhitelisted(whitelisted)
	ak.SetAccount(ctx, acc)
}

// applyFrozenAddrsChange sets the frozen bit on addresses entering the list and
// clears it on those leaving. It runs before the params keeper writes newAddrs,
// so the store still holds the previous list.
//
// Unlike the unrestricted list, nothing is skipped silently: an address with no
// account gets one, so coins it receives later arrive frozen, and an account
// that cannot carry the bit panics, failing the proposal.
//
// A freeze stops only what an address signs (see std.AccountFreezer). Listing
// an address that never signs, such as a package's, is accepted and stops
// nothing: telling one apart would mean walking every package ever deployed, a
// cost anyone can grow until no freeze fits in a block.
//
// The lists are walked in order, never a map: creating an account takes the
// next account number, so the order has to be the same on every node.
func (ak AccountKeeper) applyFrozenAddrsChange(ctx sdk.Context, newStrs []string) {
	var oldStrs []string
	ak.prmk.GetStrings(ctx, frozenAddrsPath, &oldStrs)
	oldAddrs, newAddrs := parseAddrs(oldStrs), parseAddrs(newStrs)

	setFrozen := func(addr crypto.Address, frozen bool) {
		acc := ak.GetAccount(ctx, addr)
		if acc == nil {
			if !frozen {
				return
			}
			acc = ak.NewAccountWithAddress(ctx, addr)
		}
		facc, ok := acc.(std.AccountFreezer)
		if !ok {
			panic(fmt.Sprintf("account %s cannot be frozen", addr))
		}
		facc.SetFrozen(frozen)
		ak.SetAccount(ctx, acc)
	}
	for _, addr := range addrsNotIn(newAddrs, oldAddrs) {
		setFrozen(addr, true)
	}
	for _, addr := range addrsNotIn(oldAddrs, newAddrs) {
		setFrozen(addr, false)
	}
}

func parseAddrs(ss []string) []crypto.Address {
	addrs := make([]crypto.Address, len(ss))
	for i, s := range ss {
		addr, err := crypto.AddressFromString(s)
		if err != nil {
			panic(fmt.Sprintf("invalid address: %v", err))
		}
		addrs[i] = addr
	}
	return addrs
}

// addrsNotIn returns the addresses of a absent from b, in a's order.
func addrsNotIn(a, b []crypto.Address) []crypto.Address {
	in := make(map[crypto.Address]struct{}, len(b))
	for _, addr := range b {
		in[addr] = struct{}{}
	}
	var out []crypto.Address
	for _, addr := range a {
		if _, ok := in[addr]; !ok {
			out = append(out, addr)
		}
	}
	return out
}
