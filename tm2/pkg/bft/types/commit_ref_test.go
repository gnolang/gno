package types

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gnolang/gno/tm2/pkg/amino"
	abci "github.com/gnolang/gno/tm2/pkg/bft/abci/types"
	"github.com/gnolang/gno/tm2/pkg/bitarray"
)

// refBlock returns a block at height 3 over a commit of ten validators, with
// a LastCommitRef, and that commit.
func refBlock(t *testing.T) (*Block, *Commit) {
	t.Helper()

	commit := randCommit()
	block := MakeBlock(3, []Tx{Tx("tx")}, commit)
	block.LastBlockID = commit.BlockID
	block.ValidatorsHash = bytes.Repeat([]byte{1}, 32)
	block.LastCommitRef = NewCommitRef(commit)
	require.NoError(t, block.ValidateBasic())
	return block, commit
}

// decodeParts decodes the block the parts carry, as consensus and the block
// store do.
func decodeParts(t *testing.T, parts *PartSet) *Block {
	t.Helper()

	block := new(Block)
	_, err := amino.UnmarshalSizedReader(parts.GetReader(), block, 0)
	require.NoError(t, err)
	return block
}

// The parts of a block with a LastCommitRef hold the ref and no signature, and
// the block hashes the same with or without its commit attached.
func TestBlockWithCommitRefLeavesCommitOutOfParts(t *testing.T) {
	t.Parallel()

	block, commit := refBlock(t)
	legacy := MakeBlock(3, []Tx{Tx("tx")}, commit)
	legacy.LastBlockID, legacy.ValidatorsHash = block.LastBlockID, block.ValidatorsHash

	parts := block.MakePartSet(BlockPartSizeBytes)
	var raw []byte
	for i := range parts.Total() {
		raw = append(raw, parts.GetPart(i).Bytes...)
	}
	for i, precommit := range commit.Precommits {
		require.False(t, bytes.Contains(raw, precommit.Signature), "the parts hold the signature of precommit %d", i)
	}
	assert.Equal(t, len(binary.AppendUvarint(nil, uint64(block.Size())))+block.Size(), parts.ByteSize(),
		"Size is the parts' size less the length prefix")
	assert.Less(t, parts.ByteSize()+len(commit.Precommits)*64, legacy.MakePartSet(BlockPartSizeBytes).ByteSize())

	decoded := decodeParts(t, parts)
	require.NotNil(t, decoded.LastCommitRef)
	require.Nil(t, decoded.LastCommit)
	assert.Equal(t, block.Hash(), decoded.Hash(), "the block hashes before its commit is attached")
	assert.Equal(t, legacy.Hash(), block.Hash(), "the ref is not part of the header")
	assert.ErrorContains(t, decoded.ValidateBasic(), "nil LastCommit")
	assert.Equal(t, parts.Header(), decoded.MakePartSet(BlockPartSizeBytes).Header())

	require.NoError(t, decoded.AttachLastCommit(commit.Precommits))
	require.NoError(t, decoded.ValidateBasic())
	assert.Equal(t, commit.BlockID, decoded.LastCommit.BlockID)
	assert.Equal(t, parts.Header(), decoded.MakePartSet(BlockPartSizeBytes).Header(),
		"the attached commit must stay out of the parts")
}

// The first block of a chain follows no commit: its ref has no signers, and
// still decodes as a ref, not as a missing one.
func TestBlockWithCommitRefAtInitialHeight(t *testing.T) {
	t.Parallel()

	block := MakeBlock(1, nil, NewCommit(BlockID{}, nil))
	block.ValidatorsHash = bytes.Repeat([]byte{1}, 32)
	block.LastCommitRef = NewCommitRef(block.LastCommit)
	require.NoError(t, block.ValidateBasic())

	decoded := decodeParts(t, block.MakePartSet(BlockPartSizeBytes))
	require.NotNil(t, decoded.LastCommitRef)
	require.Nil(t, decoded.LastCommit)
	require.NoError(t, decoded.AttachLastCommit(nil))
	require.NoError(t, decoded.ValidateBasic())
}

// AttachLastCommit takes only the commit Header.LastCommitHash and the ref name.
func TestAttachLastCommitRejectsOtherCommits(t *testing.T) {
	t.Parallel()

	block, commit := refBlock(t)
	sigs := func(change func([]*CommitSig)) []*CommitSig {
		sigs := make([]*CommitSig, len(commit.Precommits))
		for i, precommit := range commit.Precommits {
			sig := *precommit
			sigs[i] = &sig
		}
		change(sigs)
		return sigs
	}

	for _, tc := range []struct {
		name string
		sigs []*CommitSig
		want string
	}{
		{"one precommit missing", sigs(func(s []*CommitSig) { s[2] = nil }), "does not match Signers"},
		{"one precommit short", sigs(func([]*CommitSig) {})[1:], "Signers 10 bits"},
		{"another signature", sigs(func(s []*CommitSig) { s[2].Signature = bytes.Repeat([]byte{7}, 64) }), "Header.LastCommitHash"},
		{"another timestamp", sigs(func(s []*CommitSig) { s[2].Timestamp = s[2].Timestamp.Add(1) }), "Header.LastCommitHash"},
		{"another round", sigs(func(s []*CommitSig) {
			for _, sig := range s {
				sig.Round++
			}
		}), "round"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			decoded := decodeParts(t, block.MakePartSet(BlockPartSizeBytes))
			require.ErrorContains(t, decoded.AttachLastCommit(tc.sigs), tc.want)
			require.Nil(t, decoded.LastCommit)
		})
	}

	legacy := MakeBlock(3, nil, commit)
	require.ErrorContains(t, legacy.AttachLastCommit(commit.Precommits), "no LastCommitRef")
}

// ValidateBasic holds a block with a LastCommitRef to the commit the ref and
// the header name.
func TestBlockWithCommitRefValidateBasic(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		change func(*Block)
		want   string
	}{
		{"ref for another round", func(b *Block) { b.LastCommitRef.Round++ }, "round"},
		{"ref with one signer less", func(b *Block) { b.LastCommitRef.Signers.SetIndex(0, false) }, "does not match Signers"},
		{"ref for one validator more", func(b *Block) {
			b.LastCommitRef.Signers = bitarray.NewBitArray(11)
			b.LastCommitRef.Signers.SetIndex(0, true)
		}, "Signers 11 bits"},
		{"negative round", func(b *Block) { b.LastCommitRef.Round = -1 }, "negative Round"},
		{"no signer", func(b *Block) { b.LastCommitRef.Signers = bitarray.NewBitArray(10) }, "Signers is empty"},
		{"too many signers", func(b *Block) { b.LastCommitRef.Signers = bitarray.NewBitArray(MaxVotesCount + 1) }, "signers holds"},
		{"bit past the size", func(b *Block) { b.LastCommitRef.Signers.Elems[0] |= 1 << 10 }, "past its size"},
		{"elems short of the size", func(b *Block) { b.LastCommitRef.Signers.Bits = 65 }, "wrong Signers"},
		{"round without signers", func(b *Block) { b.LastCommitRef = &CommitRef{Round: 1} }, "non-zero Round"},
		{"commit for another block", func(b *Block) { b.LastCommit.BlockID = makeBlockIDRandom() }, "wrong LastCommit.BlockID"},
		{"oversized precommit", func(b *Block) {
			b.LastCommit.Precommits[0].Signature = make([]byte, MaxVoteBytes)
			b.LastCommit = NewCommit(b.LastCommit.BlockID, b.LastCommit.Precommits)
			b.LastCommitHash = b.LastCommit.Hash()
		}, "is too big"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			block, _ := refBlock(t)
			tc.change(block)
			require.ErrorContains(t, block.ValidateBasic(), tc.want)
		})
	}
}

// With CommitOutsideBody off the parameters hash as they did before the field
// existed, so that no header of an existing chain changes.
func TestConsensusParamsHashWithoutCommitOutsideBody(t *testing.T) {
	t.Parallel()

	params := DefaultConsensusParams()
	assert.Equal(t, "B8999A3FF98FCDDCE6035B77FFACF9416385173978BF5E10B130AF8EF26867B0",
		fmt.Sprintf("%X", params.Hash()))

	params.Block.CommitOutsideBody = true
	assert.NotEqual(t, "B8999A3FF98FCDDCE6035B77FFACF9416385173978BF5E10B130AF8EF26867B0", fmt.Sprintf("%X", params.Hash()))
}

// With CommitOutsideBody off the parameters' JSON has no such field, so that a
// client built before the field existed, which refuses unknown fields, still
// decodes /consensus_params and /genesis.
func TestConsensusParamsJSONWithoutCommitOutsideBody(t *testing.T) {
	t.Parallel()

	params := DefaultConsensusParams()
	bz, err := amino.MarshalJSON(params)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"Block": {"MaxTxBytes": "1000000", "MaxDataBytes": "2000000", "MaxBlockBytes": "0", "MaxGas": "3000000000", "TimeIotaMS": "100"},
		"Validator": {"PubKeyTypeURLs": ["/tm.PubKeyEd25519"]}
	}`, string(bz))

	params.Block.CommitOutsideBody = true
	bz, err = amino.MarshalJSON(params)
	require.NoError(t, err)
	assert.Contains(t, string(bz), `"CommitOutsideBody":true`)

	var decoded abci.ConsensusParams
	require.NoError(t, amino.UnmarshalJSON(bz, &decoded))
	assert.True(t, decoded.Block.CommitOutsideBody)
}

// A chain with CommitOutsideBody has to leave room for the commit beside a
// block in a fast-sync block response.
func TestConsensusParamsValidationCommitOutsideBody(t *testing.T) {
	t.Parallel()

	params := DefaultConsensusParams()
	params.Block.CommitOutsideBody = true
	require.NoError(t, ValidateConsensusParams(params))

	params.Block.MaxDataBytes = MaxBlockDataBytesLimit - MaxOutsideCommitBytes
	require.NoError(t, ValidateConsensusParams(params))

	params.Block.MaxDataBytes++
	require.ErrorContains(t, ValidateConsensusParams(params), "Block.CommitOutsideBody")

	params.Block.CommitOutsideBody = false
	require.NoError(t, ValidateConsensusParams(params))
}

// MaxOutsideCommitBytes covers the largest commit Block.ValidateBasic lets a
// LastCommitRef name.
func TestMaxOutsideCommitBytesCoversLargestCommit(t *testing.T) {
	t.Parallel()

	sig := &CommitSig{Type: PrecommitType, Signature: make([]byte, MaxSignatureSize)}
	for len(amino.MustMarshal(sig)) < MaxVoteBytes {
		sig.BlockID.Hash = append(sig.BlockID.Hash, 0xff)
	}
	require.Len(t, amino.MustMarshal(sig), MaxVoteBytes)

	precommits := make([]*CommitSig, MaxVotesCount)
	for i := range precommits {
		precommits[i] = sig
	}
	commit := NewCommit(makeBlockIDRandom(), precommits)
	require.NoError(t, commit.validateSigSizes())
	assert.LessOrEqual(t, int64(len(amino.MustMarshal(commit))), MaxOutsideCommitBytes)

	commit.Precommits = append(commit.Precommits, sig)
	require.ErrorContains(t, commit.validateSigSizes(), "too many precommits")
}
