// Package valkeys lets a validator announce its NEXT consensus signing key
// before switching to it, so the network can see who is ready for a
// coordinated key migration (for example ed25519 to ML-DSA-65).
//
// The migration has two steps:
//
//  1. Announce. The valoper, authenticated by its operator address or its
//     current signing address, publishes the next pubkey plus a proof of
//     possession: a signature by the NEXT key over ProofMessage. The
//     announcement can be replaced or withdrawn by the same callers until
//     it is activated.
//  2. Activate. The operator puts this realm on its valopers auth list once,
//     then calls Activate with the key it expects. Activate hands the announced key to
//     valopers.UpdateSigningKey, so the throttle, the signing-key
//     uniqueness registry, the front-running guard and the validator
//     pubkey-type allow-list of r/gnops/valopers all apply unchanged. The
//     rotation reaches consensus through r/sys/validators/v0, as a direct
//     UpdateSigningKey call would.
//
// The proof is verified on chain only for ed25519 keys, the one scheme gno
// exposes a verifier for (crypto/ed25519). For any other allowed key type,
// ML-DSA-65 included, the proof is stored as given and marked unverified:
// anyone can check it off chain against ProofMessage until a native
// verifier binding exists.
package valkeys

import (
	"chain"
	"chain/runtime"
	"crypto/bech32"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"gno.land/p/nt/avl/v0"
	"gno.land/p/nt/ufmt/v0"
	"gno.land/r/gnops/valopers"
	sysparams "gno.land/r/sys/params"
	validators "gno.land/r/sys/validators/v0"
)

const (
	// ProofDomain separates valkeys proofs from any other message a
	// consensus key may ever sign. Bump the suffix if the format changes.
	ProofDomain = "gno.land/r/gnops/valkeys/v1"

	// MaxProofBytes bounds the stored proof. ML-DSA-87 signatures are
	// 4627 bytes, the largest FIPS 204 level.
	MaxProofBytes = 8192

	typeURLEd25519 = "/tm.PubKeyEd25519"
)

// Status of an announcement.
type Status string

const (
	StatusAnnounced Status = "announced"
	StatusActivated Status = "activated"
	StatusWithdrawn Status = "withdrawn"
)

var (
	ErrNotAuthorized        = errors.New("valkeys: caller is neither the operator nor the current signing address")
	ErrMalformedPubKey      = errors.New("valkeys: malformed next pubkey")
	ErrDisallowedPubKeyType = errors.New("valkeys: next pubkey type is not allowed for validators")
	ErrSameKey              = errors.New("valkeys: next pubkey is the current signing pubkey")
	ErrKeyIsValidator       = errors.New("valkeys: next pubkey is already an active validator key")
	ErrMalformedProof       = errors.New("valkeys: proof must be a non-empty hex signature")
	ErrInvalidProof         = errors.New("valkeys: proof of possession does not verify")
	ErrNoAnnouncement       = errors.New("valkeys: no pending announcement for this operator")
	ErrStaleAnnouncement    = errors.New("valkeys: current signing key changed since the announcement, announce again")
	ErrNotOperator          = errors.New("valkeys: only the operator address can activate")
	ErrNextKeyMismatch      = errors.New("valkeys: announced next key differs from the expected one")
)

// Announcement is the public record of one valoper's next key.
type Announcement struct {
	Operator       address
	OldPubKey      string  // signing pubkey when announced
	OldSigningAddr address // signing address when announced
	NextPubKey     string
	NextTypeURL    string
	NextAddr       address
	Proof          string // hex signature by NextPubKey over ProofMessage
	ProofVerified  bool   // true only when checked on chain (ed25519)
	AnnouncedAt    int64
	Status         Status
	StatusAt       int64
}

// announcements: operator address -> *Announcement. One record per
// operator: a new announcement replaces the previous one.
var announcements = avl.NewTree()

// ProofMessage returns the exact bytes the NEXT key must sign. It binds
// the chain, the key being replaced and the key being introduced, so a
// proof cannot be replayed on another chain, for another validator, or
// after a rotation.
func ProofMessage(chainID string, oldSigningAddr address, nextPubKey string) string {
	return ProofDomain +
		"\nchain_id=" + chainID +
		"\nold_signing_address=" + oldSigningAddr.String() +
		"\nnew_pubkey=" + nextPubKey
}

// ProofMessageFor returns the message to sign for operator's current key on
// this chain. Convenience for `gnokey query vm/qeval`.
func ProofMessageFor(operator address, nextPubKey string) string {
	v := valopers.GetByAddr(operator)
	return ProofMessage(runtime.ChainID(), v.SigningAddress, nextPubKey)
}

// Announce publishes (or replaces) the operator's next signing pubkey.
// proofHex is the hex signature by nextPubKey over ProofMessageFor.
func Announce(cur realm, operator address, nextPubKey string, proofHex string) {
	v := assertCaller(0, cur, operator, false)

	typeURL, raw, err := decodePubKey(nextPubKey)
	if err != nil {
		panic(err)
	}
	nextAddr, err := chain.PubKeyAddress(nextPubKey)
	if err != nil {
		panic(ErrMalformedPubKey)
	}
	assertTypeAllowed(typeURL)
	if nextPubKey == v.SigningPubKey {
		panic(ErrSameKey)
	}
	if validators.IsValidator(nextAddr) {
		panic(ErrKeyIsValidator)
	}

	sig, err := hex.DecodeString(proofHex)
	if err != nil || len(sig) == 0 || len(sig) > MaxProofBytes {
		panic(ErrMalformedProof)
	}

	verified := false
	if typeURL == typeURLEd25519 {
		msg := ProofMessage(runtime.ChainID(), v.SigningAddress, nextPubKey)
		if len(raw) != 32 || !ed25519.Verify(raw, []byte(msg), sig) {
			panic(ErrInvalidProof)
		}
		verified = true
	}

	h := runtime.ChainHeight()
	announcements.Set(operator.String(), &Announcement{
		Operator:       operator,
		OldPubKey:      v.SigningPubKey,
		OldSigningAddr: v.SigningAddress,
		NextPubKey:     nextPubKey,
		NextTypeURL:    typeURL,
		NextAddr:       nextAddr,
		Proof:          strings.ToLower(proofHex),
		ProofVerified:  verified,
		AnnouncedAt:    h,
		Status:         StatusAnnounced,
		StatusAt:       h,
	})
	chain.Emit("ValkeyAnnounced",
		"operator", operator.String(),
		"next", nextPubKey,
		"verified", strconv.FormatBool(verified),
	)
}

// Withdraw cancels a pending announcement. The record stays visible with
// status withdrawn.
func Withdraw(cur realm, operator address) {
	assertCaller(0, cur, operator, false)
	a := mustPending(operator)
	a.Status = StatusWithdrawn
	a.StatusAt = runtime.ChainHeight()
	chain.Emit("ValkeyWithdrawn", "operator", operator.String())
}

// Activate is step 2: it rotates the operator's valopers signing key to
// the announced key, through valopers.UpdateSigningKey.
//
// Prerequisite, once per operator: put this realm on the valoper's auth
// list, valopers.AddToAuthList(operator, chain.PackageAddress(
// "gno.land/r/gnops/valkeys")). The realm only ever passes the key the
// operator announced, and only when the operator or its current signing
// address calls.
//
// Only the operator address may activate, not the current signing address:
// the consensus key sits hot on the node, and letting it rotate the
// validator would hand the operator's identity to whoever steals that
// key. expectedNextPubKey must equal the announced key, so a replacement
// announced in between cannot be activated by surprise.
//
// The node operator must swap the key on the node and reset its sign
// state for the height the rotation lands at (H+2), or the node refuses to
// start (measured on #6574).
func Activate(cur realm, operator address, expectedNextPubKey string) {
	v := assertCaller(0, cur, operator, true)
	a := mustPending(operator)
	if a.NextPubKey != expectedNextPubKey {
		panic(ErrNextKeyMismatch)
	}
	if v.SigningPubKey != a.OldPubKey {
		panic(ErrStaleAnnouncement)
	}

	valopers.UpdateSigningKey(cross(cur), operator, a.NextPubKey)

	a.Status = StatusActivated
	a.StatusAt = runtime.ChainHeight()
	chain.Emit("ValkeyActivated", "operator", operator.String(), "next", a.NextPubKey)
}

// GetAnnouncement returns a copy of operator's latest record.
func GetAnnouncement(operator address) (Announcement, bool) {
	raw := announcements.Get(operator.String())
	if raw == nil {
		return Announcement{}, false
	}
	return *(raw.(*Announcement)), true
}

// Render lists every announcement and how much of the active validator
// set has a pending one.
func Render(_ string) string {
	var sb strings.Builder
	sb.WriteString("# Validator next keys\n\n")
	sb.WriteString("Validators announce their next consensus key here before a coordinated switch. ")
	sb.WriteString("Proofs are verified on chain for ed25519 only; other types are stored for off-chain checking.\n\n")

	active := validators.GetValidators()
	ready := 0
	for _, val := range active {
		if hasPendingFor(val.Address) {
			ready++
		}
	}
	sb.WriteString(ufmt.Sprintf("**Ready:** %d of %d active validators have a pending announcement.\n\n", ready, len(active)))

	if announcements.Size() == 0 {
		sb.WriteString("No announcements yet.\n")
		return sb.String()
	}

	sb.WriteString("Keys are shown by their address; the full next pubkey is in GetAnnouncement.\n\n")
	sb.WriteString("| Valoper | Current key | Next key | Announced at | Proof | Status |\n")
	sb.WriteString("|---|---|---|---|---|---|\n")
	announcements.Iterate("", "", func(_ string, raw any) bool {
		a := raw.(*Announcement)
		// Valoper profiles are never deleted, so the lookup cannot miss.
		v := valopers.GetByAddr(a.Operator)
		proof := "unverified, off chain"
		if a.ProofVerified {
			proof = "verified"
		}
		sb.WriteString(ufmt.Sprintf("| [%s](/r/gnops/valopers:%s) | %s | %s %s | %d | %s | %s at %d |\n",
			v.Moniker, a.Operator.String(), v.SigningAddress.String(), a.NextAddr.String(), typeName(a.NextTypeURL),
			a.AnnouncedAt, proof, string(a.Status), a.StatusAt))
		return false
	})
	return sb.String()
}

// assertCaller authenticates the direct caller as the operator or, unless
// operatorOnly, the current consensus signing address of the profile.
func assertCaller(_ int, rlm realm, operator address, operatorOnly bool) valopers.Valoper {
	if !rlm.IsCurrent() {
		panic(ErrNotAuthorized)
	}
	v := valopers.GetByAddr(operator)
	caller := rlm.Previous().Address()
	if caller == v.AuthOwner() {
		return v
	}
	if operatorOnly {
		panic(ErrNotOperator)
	}
	if caller != v.SigningAddress {
		panic(ErrNotAuthorized)
	}
	return v
}

func mustPending(operator address) *Announcement {
	raw := announcements.Get(operator.String())
	if raw == nil {
		panic(ErrNoAnnouncement)
	}
	a := raw.(*Announcement)
	if a.Status != StatusAnnounced {
		panic(ErrNoAnnouncement)
	}
	return a
}

func hasPendingFor(signingAddr address) bool {
	found := false
	announcements.Iterate("", "", func(_ string, raw any) bool {
		a := raw.(*Announcement)
		if a.Status == StatusAnnounced && a.OldSigningAddr == signingAddr {
			found = true
			return true
		}
		return false
	})
	return found
}

func assertTypeAllowed(typeURL string) {
	allowed := sysparams.GetValsetPubKeyTypes()
	if len(allowed) == 0 {
		return
	}
	for _, t := range allowed {
		if t == typeURL {
			return
		}
	}
	panic(ErrDisallowedPubKeyType)
}

// decodePubKey splits a bech32 consensus pubkey into its amino type URL
// and, when the value is a single length-prefixed bytes field (as for
// ed25519), the raw key bytes.
func decodePubKey(pubKey string) (string, []byte, error) {
	_, data5, err := bech32.DecodeNoLimit(pubKey)
	if err != nil {
		return "", nil, ErrMalformedPubKey
	}
	data, err := bech32.ConvertBits(data5, 5, 8, false)
	if err != nil {
		return "", nil, ErrMalformedPubKey
	}
	// Any{ 0x0A <len> typeURL, 0x12 <varint len> value }
	if len(data) < 2 || data[0] != 0x0A {
		return "", nil, ErrMalformedPubKey
	}
	n := int(data[1])
	if n == 0 || len(data) < 2+n {
		return "", nil, ErrMalformedPubKey
	}
	typeURL := string(data[2 : 2+n])
	rest := data[2+n:]
	value, rest, ok := readBytesField(rest, 0x12)
	if !ok || len(rest) != 0 {
		return "", nil, ErrMalformedPubKey
	}
	raw, tail, ok := readBytesField(value, 0x0A)
	if !ok || len(tail) != 0 {
		// Not a single bytes field: keep the type, no raw key.
		return typeURL, nil, nil
	}
	return typeURL, raw, nil
}

// readBytesField reads one protobuf length-delimited field with the given tag.
func readBytesField(b []byte, tag byte) ([]byte, []byte, bool) {
	if len(b) < 2 || b[0] != tag {
		return nil, nil, false
	}
	l, i := 0, 1
	for shift := 0; ; shift += 7 {
		if i >= len(b) || shift > 28 {
			return nil, nil, false
		}
		c := b[i]
		i++
		l |= int(c&0x7f) << shift
		if c < 0x80 {
			break
		}
	}
	if l < 0 || len(b) < i+l {
		return nil, nil, false
	}
	return b[i : i+l], b[i+l:], true
}

func typeName(typeURL string) string {
	return "(" + strings.TrimPrefix(typeURL, "/tm.") + ")"
}
