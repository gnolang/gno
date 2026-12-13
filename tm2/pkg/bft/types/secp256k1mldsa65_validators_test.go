package types

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/crypto"
	"github.com/gnolang/gno/tm2/pkg/crypto/ed25519"
	"github.com/gnolang/gno/tm2/pkg/crypto/mldsa65"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1"
	"github.com/gnolang/gno/tm2/pkg/crypto/secp256k1mldsa65"
)

var (
	ed25519TypeURL   = amino.GetTypeURL(ed25519.PubKeyEd25519{})
	compositeTypeURL = amino.GetTypeURL(secp256k1mldsa65.PubKeySecp256k1MLDSA65{})
	mldsa65TypeURL   = amino.GetTypeURL(mldsa65.PubKeyMLDSA65{})
)

// mixedValidators returns a set of n validators of equal power, the first
// nPQ of which use composite secp256k1 + ML-DSA-65 keys and the rest ed25519,
// with their private validators ordered as the set orders them, which
// MakeCommit relies on.
func mixedValidators(tb testing.TB, n, nPQ int) (*ValidatorSet, []PrivValidator) {
	tb.Helper()

	byAddr := make(map[crypto.Address]PrivValidator, n)
	vals := make([]*Validator, 0, n)
	for i := range n {
		secret := fmt.Appendf(nil, "mixed-validator-%d", i)
		var priv crypto.PrivKey
		if i < nPQ {
			priv = secp256k1mldsa65.GenPrivKeyFromSecret(secret)
		} else {
			priv = ed25519.GenPrivKeyFromSecret(secret)
		}
		pv := NewMockPVWithPrivKey(priv)
		byAddr[priv.PubKey().Address()] = pv
		vals = append(vals, NewValidator(priv.PubKey(), 10))
	}
	set := NewValidatorSet(vals)
	ordered := make([]PrivValidator, n)
	for i, v := range set.Validators {
		ordered[i] = byAddr[v.Address]
	}
	return set, ordered
}

func makeMixedCommit(tb testing.TB, chainID string, height int64, set *ValidatorSet, pvs []PrivValidator) (BlockID, *Commit) {
	tb.Helper()

	blockID := makeBlockID(tmhashSum("block"), 1, tmhashSum("parts"))
	voteSet := NewVoteSet(chainID, height, 0, PrecommitType, set)
	commit, err := MakeCommit(blockID, height, 0, voteSet, pvs)
	require.NoError(tb, err)
	return blockID, commit
}

func tmhashSum(s string) []byte { return crypto.Sha256([]byte(s)) }

// The composite key is a known validator key type, and still off by default:
// a chain allows it only by listing it in its genesis consensus params.
// Standalone ML-DSA-65 is not a validator key type at all.
func TestValidatorParamsComposite(t *testing.T) {
	t.Parallel()

	def := DefaultValidatorParams()
	assert.True(t, def.IsValidPubKeyTypeURL(ed25519TypeURL))
	assert.False(t, def.IsValidPubKeyTypeURL(compositeTypeURL), "composite must be off by default")

	tests := []struct {
		name    string
		types   []string
		wantErr bool
	}{
		{"ed25519 only", []string{ed25519TypeURL}, false},
		{"composite only", []string{compositeTypeURL}, false},
		{"both", []string{ed25519TypeURL, compositeTypeURL}, false},
		{"standalone mldsa65 refused", []string{mldsa65TypeURL}, true},
		{"standalone mldsa65 next to ed25519 refused", []string{ed25519TypeURL, mldsa65TypeURL}, true},
		{"secp256k1 still refused", []string{"/tm.PubKeySecp256k1"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			params := DefaultConsensusParams()
			params.Validator = &abci.ValidatorParams{PubKeyTypeURLs: tt.types}
			err := ValidateConsensusParams(params)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// A composite validator's vote is accepted only with both component
// signatures: a vote carrying only the secp256k1 half or only the ML-DSA-65
// half, padded or not to the composite size, is rejected by Vote.Verify.
func TestCompositeVoteNeedsBothHalves(t *testing.T) {
	t.Parallel()

	const chainID = "pq-chain"
	set, pvs := mixedValidators(t, 1, 1)
	pub := set.Validators[0].PubKey.(secp256k1mldsa65.PubKeySecp256k1MLDSA65)
	priv := secp256k1mldsa65.GenPrivKeyFromSecret([]byte("mixed-validator-0")) // as mixedValidators derives it
	require.True(t, pub.Equals(priv.PubKey()))

	vote, err := MakeVote(1, makeBlockID(tmhashSum("b"), 1, tmhashSum("p")), set, pvs[0], chainID)
	require.NoError(t, err)
	require.Len(t, vote.Signature, secp256k1mldsa65.SignatureSize)
	require.NoError(t, vote.ValidateBasic())
	require.NoError(t, vote.Verify(chainID, pub))

	signBytes := vote.SignBytes(chainID)
	dm := append([]byte(secp256k1mldsa65.Domain), signBytes...)
	secpOnly, err := priv.Secp256k1().Sign(dm)
	require.NoError(t, err)
	mlOnly, err := priv.MLDSA65().Sign(dm)
	require.NoError(t, err)
	good := vote.Signature
	cat := func(a, b []byte) []byte { return append(bytes.Clone(a), b...) }

	tests := []struct {
		name string
		sig  []byte
	}{
		{"secp256k1 half alone", secpOnly},
		{"ML-DSA-65 half alone", mlOnly},
		{"secp256k1 half, ML-DSA-65 half zeroed", cat(secpOnly, make([]byte, mldsa65.SignatureSize))},
		{"ML-DSA-65 half, secp256k1 half zeroed", cat(make([]byte, secp256k1.SignatureSize), mlOnly)},
		{"secp256k1 half of the good vote, garbage ML-DSA-65", cat(good[:secp256k1.SignatureSize], bytes.Repeat([]byte{7}, mldsa65.SignatureSize))},
		{"garbage secp256k1, ML-DSA-65 half of the good vote", cat(bytes.Repeat([]byte{7}, secp256k1.SignatureSize), good[secp256k1.SignatureSize:])},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			bad := vote.Copy()
			bad.Signature = tt.sig
			assert.ErrorIs(t, bad.Verify(chainID, pub), ErrVoteInvalidSignature)
		})
	}
}

// A set of ed25519 and composite validators signs precommits, reaches +2/3
// and produces a commit that verifies, survives an amino round trip, and fails
// when either half of one composite signature is tampered with.
func TestMixedValidatorSetCommit(t *testing.T) {
	t.Parallel()

	const chainID, height = "mixed-chain", int64(7)
	set, pvs := mixedValidators(t, 4, 2)
	blockID, commit := makeMixedCommit(t, chainID, height, set, pvs)

	require.NoError(t, commit.ValidateBasic())
	require.NoError(t, set.VerifyCommit(chainID, blockID, height, commit))

	// Both key types signed, and their signatures have their own sizes.
	sizes := map[int]int{}
	for _, sig := range commit.Precommits {
		require.NotNil(t, sig)
		sizes[len(sig.Signature)]++
	}
	assert.Equal(t, map[int]int{ed25519.SignatureSize: 2, secp256k1mldsa65.SignatureSize: 2}, sizes)

	// The commit travels in the next block: it must decode to the same thing.
	var decoded Commit
	require.NoError(t, amino.Unmarshal(amino.MustMarshal(commit), &decoded))
	require.NoError(t, set.VerifyCommit(chainID, blockID, height, &decoded))

	// One bad composite signature among four equal powers leaves 3/4, still
	// past 2/3, so the commit verifies only if the bad vote is not counted:
	// VerifyCommit refuses any invalid signature outright. Each half counts.
	for i, v := range set.Validators {
		if _, ok := v.PubKey.(secp256k1mldsa65.PubKeySecp256k1MLDSA65); !ok {
			continue
		}
		for _, pos := range []int{0, secp256k1.SignatureSize + 1} {
			var bad Commit
			require.NoError(t, amino.Unmarshal(amino.MustMarshal(commit), &bad))
			bad.Precommits[i].Signature[pos] ^= 1
			assert.Error(t, set.VerifyCommit(chainID, blockID, height, &bad), "flipped byte %d", pos)
		}
		break
	}
}

// A composite signature passes Vote.ValidateBasic, and one byte more does not.
func TestVoteSignatureSizeComposite(t *testing.T) {
	t.Parallel()

	assert.Equal(t, secp256k1mldsa65.SignatureSize, MaxSignatureSize)

	const chainID = "mixed-chain"
	set, pvs := mixedValidators(t, 1, 1)
	vote, err := MakeVote(1, makeBlockID(tmhashSum("b"), 1, tmhashSum("p")), set, pvs[0], chainID)
	require.NoError(t, err)
	require.Len(t, vote.Signature, secp256k1mldsa65.SignatureSize)
	require.NoError(t, vote.ValidateBasic())

	vote.Signature = append(vote.Signature, 0)
	assert.Error(t, vote.ValidateBasic())
}

// BenchmarkCommit measures, for N validators all ed25519, all composite or
// half and half, the serialized size of a full commit and of an empty block
// carrying it, and the time VerifyCommit takes, which every node pays for
// every block.
func BenchmarkCommit(b *testing.B) {
	const chainID, height = "bench-chain", int64(10)
	for _, n := range []int{4, 30, 100, 150} {
		for _, mix := range []struct {
			name string
			nPQ  func(n int) int
		}{
			{"ed25519", func(int) int { return 0 }},
			{"mixed50", func(n int) int { return n / 2 }},
			{"composite", func(n int) int { return n }},
		} {
			b.Run(fmt.Sprintf("n=%d/%s", n, mix.name), func(b *testing.B) {
				set, pvs := mixedValidators(b, n, mix.nPQ(n))
				blockID, commit := makeMixedCommit(b, chainID, height, set, pvs)
				block := MakeBlock(height+1, nil, commit)

				b.ReportAllocs()
				for b.Loop() {
					if err := set.VerifyCommit(chainID, blockID, height, commit); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(len(amino.MustMarshal(commit))), "commit_bytes")
				b.ReportMetric(float64(block.Size()), "block_bytes")
				b.ReportMetric(float64(len(amino.MustMarshal(set))), "valset_bytes")
			})
		}
	}
}
