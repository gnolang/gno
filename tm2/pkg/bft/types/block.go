package types

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	typesver "github.com/gnolang/gno/tm2/pkg/bft/types/version"
	"github.com/gnolang/gno/tm2/pkg/bitarray"
	"github.com/gnolang/gno/tm2/pkg/crypto/merkle"
	"github.com/gnolang/gno/tm2/pkg/crypto/tmhash"
	"github.com/gnolang/gno/tm2/pkg/errors"
)

// Block defines the atomic unit of a Tendermint blockchain.
//
// A block has one of two forms. Without a LastCommitRef, LastCommit is part of
// the block's parts. With one, the parts carry the ref only, and LastCommit is
// the commit the ref names, attached to the block in memory: it comes from the
// node's own precommits, from peers or from the block store, never from the
// parts. Either way Header.LastCommitHash is LastCommit.Hash(), and a block
// passes ValidateBasic only with its LastCommit in place.
//
// The amino form of a Block is not the form its parts carry: it includes an
// attached LastCommit, which is how a fast-sync block response carries the
// commit beside the block. MakePartSet and Size give the parts' form.
type Block struct {
	mtx           sync.Mutex
	Header        `json:"header"`
	Data          `json:"data"`
	LastCommit    *Commit    `json:"last_commit"`
	LastCommitRef *CommitRef `json:"last_commit_ref,omitempty"`
}

// ValidateBasic performs basic validation that doesn't involve state data.
// It checks the internal consistency of the block.
// Further validation is done using state#ValidateBlock.
func (b *Block) ValidateBasic() error {
	if b == nil {
		return errors.New("nil block")
	}
	b.mtx.Lock()
	defer b.mtx.Unlock()

	if err := b.validateHeaderBasic(); err != nil {
		return err
	}
	if !bytes.Equal(b.LastCommitHash, b.LastCommit.Hash()) {
		return fmt.Errorf("wrong Header.LastCommitHash. Expected %v, got %v",
			b.LastCommit.Hash(),
			b.LastCommitHash,
		)
	}
	if b.LastCommitRef != nil {
		// Nothing else bounds a commit kept outside the parts.
		if err := b.LastCommit.validateSigSizes(); err != nil {
			return fmt.Errorf("wrong LastCommit: %w", err)
		}
	}
	// NOTE: b.Data.Txs may be nil, but b.Data.Hash()
	// still works fine
	if !bytes.Equal(b.DataHash, b.Data.Hash()) {
		return fmt.Errorf(
			"wrong Header.DataHash. Expected %v, got %v",
			b.Data.Hash(),
			b.DataHash,
		)
	}
	return nil
}

// ValidateHeaderBasic is ValidateBasic without hashing LastCommit or Data.
func (b *Block) ValidateHeaderBasic() error {
	if b == nil {
		return errors.New("nil block")
	}
	b.mtx.Lock()
	defer b.mtx.Unlock()

	return b.validateHeaderBasic()
}

func (b *Block) validateHeaderBasic() error {
	if len(b.ChainID) > MaxChainIDLen {
		return fmt.Errorf("ChainID is too long. Max is %d, got %d", MaxChainIDLen, len(b.ChainID))
	}

	if b.Height < 0 {
		return errors.New("Negative Header.Height")
	} else if b.Height == 0 {
		return errors.New("Zero Header.Height")
	}

	// NOTE: Timestamp validation is subtle and handled elsewhere.

	newTxs := int64(len(b.Data.Txs))
	if b.NumTxs != newTxs {
		return fmt.Errorf("wrong Header.NumTxs. Expected %v, got %v",
			newTxs,
			b.NumTxs,
		)
	}

	if b.TotalTxs < b.NumTxs {
		return fmt.Errorf("Header.TotalTxs (%d) is less than Header.NumTxs (%d)", b.TotalTxs, b.NumTxs)
	}
	if b.TotalTxs < 0 {
		return errors.New("Negative Header.TotalTxs")
	}

	if err := b.LastBlockID.ValidateBasic(); err != nil {
		return fmt.Errorf("wrong Header.LastBlockID: %w", err)
	}

	// Validate the last commit. Always required to be non-nil: genesis blocks
	// must carry an empty-but-non-nil commit produced by
	// types.NewCommit(BlockID{}, nil), which Commit.ValidateBasic accepts via
	// an early-return for the zero-BlockID + zero-precommits shape. Stateful
	// ValidateBlock distinguishes genesis vs non-genesis via
	// block.Height == state.InitialHeight.
	if b.LastCommit == nil {
		return errors.New("nil LastCommit")
	}
	if err := b.LastCommit.ValidateBasic(); err != nil {
		return fmt.Errorf("wrong LastCommit: %w", err)
	}
	if err := ValidateHash(b.LastCommitHash); err != nil {
		return fmt.Errorf("wrong Header.LastCommitHash: %w", err)
	}
	// An empty hash over a non-empty body would make Hash compute it from that body.
	if len(b.LastCommitHash) == 0 && len(b.LastCommit.Precommits) > 0 {
		return errors.New("empty Header.LastCommitHash over a non-empty LastCommit")
	}
	if b.LastCommitRef != nil {
		if err := b.LastCommitRef.ValidateBasic(); err != nil {
			return fmt.Errorf("wrong LastCommitRef: %w", err)
		}
		if err := b.LastCommitRef.names(b.LastCommit); err != nil {
			return fmt.Errorf("wrong LastCommit for LastCommitRef: %w", err)
		}
		// Commit.Hash does not cover Commit.BlockID.
		if !b.LastCommit.BlockID.Equals(b.LastBlockID) {
			return fmt.Errorf("wrong LastCommit.BlockID. Expected %v, got %v", b.LastBlockID, b.LastCommit.BlockID)
		}
	}
	if err := ValidateHash(b.DataHash); err != nil {
		return fmt.Errorf("wrong Header.DataHash: %w", err)
	}
	if len(b.DataHash) == 0 && len(b.Data.Txs) > 0 {
		return errors.New("empty Header.DataHash over non-empty Data.Txs")
	}

	// Basic validation of hashes related to application data.
	// Will validate fully against state in state#ValidateBlock.
	if err := ValidateHash(b.ValidatorsHash); err != nil {
		return fmt.Errorf("wrong Header.ValidatorsHash: %w", err)
	}
	if err := ValidateHash(b.NextValidatorsHash); err != nil {
		return fmt.Errorf("wrong Header.NextValidatorsHash: %w", err)
	}
	if err := ValidateHash(b.ConsensusHash); err != nil {
		return fmt.Errorf("wrong Header.ConsensusHash: %w", err)
	}
	// NOTE: AppHash is arbitrary length
	if err := ValidateHash(b.LastResultsHash); err != nil {
		return fmt.Errorf("wrong Header.LastResultsHash: %w", err)
	}

	return nil
}

// fillHeader fills in any remaining header fields that are a function of the block data
func (b *Block) fillHeader() {
	if b.LastCommitHash == nil {
		b.LastCommitHash = b.LastCommit.Hash()
	}
	if b.DataHash == nil {
		b.DataHash = b.Data.Hash()
	}
}

// Hash computes and returns the block hash.
// If the block is incomplete, block hash is nil for safety.
func (b *Block) Hash() []byte {
	if b == nil {
		return nil
	}
	b.mtx.Lock()
	defer b.mtx.Unlock()

	// A block with a LastCommitRef hashes before its commit is attached: the
	// header already holds LastCommitHash.
	if b.LastCommit == nil && b.LastCommitRef == nil {
		return nil
	}
	b.fillHeader()
	return b.Header.Hash()
}

// AttachLastCommit sets LastCommit to the commit LastCommitRef names, made of
// sigs: one entry per validator, nil where the ref has no signer. It fails,
// and leaves the block as it was, unless that commit hashes to
// Header.LastCommitHash.
func (b *Block) AttachLastCommit(sigs []*CommitSig) error {
	b.mtx.Lock()
	defer b.mtx.Unlock()

	if b.LastCommitRef == nil {
		return errors.New("block has no LastCommitRef")
	}
	commit := NewCommit(b.LastBlockID, sigs)
	if err := b.LastCommitRef.names(commit); err != nil {
		return err
	}
	if !bytes.Equal(b.LastCommitHash, commit.Hash()) {
		return fmt.Errorf("commit hashes to %X, Header.LastCommitHash is %X", commit.Hash(), b.LastCommitHash)
	}
	b.LastCommit = commit
	return nil
}

// DropStrayCommitRef clears the LastCommitRef of a block decoded from parts
// that hold a LastCommit too, and reports whether it did. Parts that hold the
// commit hold no ref: one decoded beside it is a field past the block's end.
func (b *Block) DropStrayCommitRef() bool {
	if b.LastCommit == nil || b.LastCommitRef == nil {
		return false
	}
	b.LastCommitRef = nil
	return true
}

// inParts returns the block as its parts carry it: without the LastCommit a
// LastCommitRef names.
func (b *Block) inParts() *Block {
	if b.LastCommitRef == nil || b.LastCommit == nil {
		return b
	}
	return &Block{Header: b.Header, Data: b.Data, LastCommitRef: b.LastCommitRef}
}

// MakePartSet returns a PartSet containing parts of a serialized block.
// This is the form in which the block is gossipped to peers.
// CONTRACT: partSize is greater than zero.
func (b *Block) MakePartSet(partSize int) *PartSet {
	if b == nil {
		return nil
	}
	b.mtx.Lock()
	defer b.mtx.Unlock()

	// We prefix the byte length, so that unmarshaling
	// can easily happen via a reader.
	bz, err := amino.MarshalSized(b.inParts())
	if err != nil {
		panic(err)
	}
	return NewPartSetFromData(bz, partSize)
}

// HashesTo is a convenience function that checks if a block hashes to the given argument.
// Returns false if the block is nil or the hash is empty.
func (b *Block) HashesTo(hash []byte) bool {
	if len(hash) == 0 {
		return false
	}
	if b == nil {
		return false
	}
	return bytes.Equal(b.Hash(), hash)
}

// Size returns the size in bytes of the block as its parts carry it.
func (b *Block) Size() int {
	bz, err := amino.Marshal(b.inParts())
	if err != nil {
		return 0
	}
	return len(bz)
}

// String returns a string representation of the block
func (b *Block) String() string {
	return b.StringIndented("")
}

// StringIndented returns a string representation of the block
func (b *Block) StringIndented(indent string) string {
	if b == nil {
		return "nil-Block"
	}
	return fmt.Sprintf(`Block{
%s  %v
%s  %v
%s  %v
%s}#%v`,
		indent, b.Header.StringIndented(indent+"  "),
		indent, b.Data.StringIndented(indent+"  "),
		indent, b.LastCommit.StringIndented(indent+"  "),
		indent, b.Hash())
}

// StringShort returns a shortened string representation of the block
func (b *Block) StringShort() string {
	if b == nil {
		return "nil-Block"
	}
	return fmt.Sprintf("Block#%v", b.Hash())
}

//-----------------------------------------------------------------------------

// Header defines the structure of a Tendermint block header.
// NOTE: changes to the Header should be duplicated in:
// - header.Hash()
// - abci.Header
// - /docs/spec/blockchain/blockchain.md
type Header struct {
	// basic block info
	Version    string    `json:"version"`
	ChainID    string    `json:"chain_id"`
	Height     int64     `json:"height"`
	Time       time.Time `json:"time"`
	NumTxs     int64     `json:"num_txs"`
	TotalTxs   int64     `json:"total_txs"`
	AppVersion string    `json:"app_version"`

	// prev block info
	LastBlockID BlockID `json:"last_block_id"`

	// hashes of block data
	LastCommitHash []byte `json:"last_commit_hash"` // commit from validators from the last block
	DataHash       []byte `json:"data_hash"`        // transactions

	// hashes from the app output from the prev block
	ValidatorsHash     []byte `json:"validators_hash"`      // validators for the current block
	NextValidatorsHash []byte `json:"next_validators_hash"` // validators for the next block
	ConsensusHash      []byte `json:"consensus_hash"`       // consensus params for current block
	AppHash            []byte `json:"app_hash"`             // state after txs from the previous block
	LastResultsHash    []byte `json:"last_results_hash"`    // root hash of all results from the txs from the previous block

	// consensus info
	ProposerAddress Address `json:"proposer_address"` // original proposer of the block
}

// Implements abci.Header
func (h *Header) AssertABCIHeader()  {}
func (h *Header) GetChainID() string { return h.ChainID }
func (h *Header) GetHeight() int64   { return h.Height }
func (h *Header) GetTime() time.Time { return h.Time }

// MakeBlock returns a new block with an empty header, except what can be
// computed from itself.
// It populates the same set of fields validated by ValidateBasic.
func MakeBlock(height int64, txs []Tx, lastCommit *Commit) *Block {
	block := &Block{
		Header: Header{
			Height:   height,
			NumTxs:   int64(len(txs)),
			TotalTxs: int64(len(txs)),
		},
		Data: Data{
			Txs: txs,
		},
		LastCommit: lastCommit,
	}
	block.fillHeader()
	return block
}

func (h *Header) Copy() *Header {
	return amino.DeepCopy(h).(*Header)
}

// Populate the Header with state-derived data.
// Call this after MakeBlock to complete the Header.
func (h *Header) Populate(
	chainID string,
	timestamp time.Time, lastBlockID BlockID, totalTxs int64,
	appVersion string,
	valHash, nextValHash []byte,
	consensusHash, appHash, lastResultsHash []byte,
	proposerAddress Address,
) {
	h.Version = typesver.BlockVersion
	h.ChainID = chainID
	h.Time = timestamp
	h.LastBlockID = lastBlockID
	h.TotalTxs = totalTxs
	h.AppVersion = appVersion
	h.ValidatorsHash = valHash
	h.NextValidatorsHash = nextValHash
	h.ConsensusHash = consensusHash
	h.AppHash = appHash
	h.LastResultsHash = lastResultsHash
	h.ProposerAddress = proposerAddress
}

// Hash returns the hash of the header.
// It computes a Merkle tree from the header fields
// ordered as they appear in the Header.
// Returns nil if ValidatorHash is missing,
// since a Header is not valid unless there is
// a ValidatorsHash (corresponding to the validator set).
func (h *Header) Hash() []byte {
	if h == nil || len(h.ValidatorsHash) == 0 {
		return nil
	}
	return merkle.SimpleHashFromByteSlices([][]byte{
		bytesOrNil(h.Version),
		bytesOrNil(h.ChainID),
		bytesOrNil(h.Height),
		bytesOrNil(h.Time),
		bytesOrNil(h.NumTxs),
		bytesOrNil(h.TotalTxs),
		bytesOrNil(h.AppVersion),
		bytesOrNil(h.LastBlockID),
		bytesOrNil(h.LastCommitHash),
		bytesOrNil(h.DataHash),
		bytesOrNil(h.ValidatorsHash),
		bytesOrNil(h.NextValidatorsHash),
		bytesOrNil(h.ConsensusHash),
		bytesOrNil(h.AppHash),
		bytesOrNil(h.LastResultsHash),
		bytesOrNil(h.ProposerAddress),
	})
}

// StringIndented returns a string representation of the header
func (h *Header) StringIndented(indent string) string {
	if h == nil {
		return "nil-Header"
	}
	return fmt.Sprintf(`Header{
%s  Version:        %v
%s  ChainID:        %v
%s  Height:         %v
%s  Time:           %v
%s  NumTxs:         %v
%s  TotalTxs:       %v
%s  AppVersion:     %v
%s  LastBlockID:    %v
%s  LastCommit:     %v
%s  Data:           %v
%s  Validators:     %v
%s  NextValidators: %v
%s  App:            %v
%s  Consensus:      %v
%s  Results:        %v
%s  Proposer:       %v
%s}#%v`,
		indent, h.Version,
		indent, h.ChainID,
		indent, h.Height,
		indent, h.Time,
		indent, h.NumTxs,
		indent, h.TotalTxs,
		indent, h.AppVersion,
		indent, h.LastBlockID,
		indent, h.LastCommitHash,
		indent, h.DataHash,
		indent, h.ValidatorsHash,
		indent, h.NextValidatorsHash,
		indent, h.AppHash,
		indent, h.ConsensusHash,
		indent, h.LastResultsHash,
		indent, h.ProposerAddress,
		indent, h.Hash())
}

//-------------------------------------

// CommitSig is a vote included in a Commit.
// For now, it is identical to a vote,
// but in the future it will contain fewer fields
// to eliminate the redundancy in commits.
// See https://github.com/tendermint/tendermint/issues/1648.
type CommitSig Vote

// String returns the underlying Vote.String()
func (cs *CommitSig) String() string {
	return cs.toVote().String()
}

// toVote converts the CommitSig to a vote.
// TODO: deprecate for #1648. Converting to Vote will require
// access to ValidatorSet.
func (cs *CommitSig) toVote() *Vote {
	if cs == nil {
		return nil
	}
	v := Vote(*cs)
	return &v
}

//-------------------------------------

// Commit contains the evidence that a block was committed by a set of validators.
// NOTE: Commit is empty for height 1, but never nil.
type Commit struct {
	// NOTE: The Precommits are in order of address to preserve the bonded ValidatorSet order.
	// Any peer with a block can gossip precommits by index with a peer without recalculating the
	// active ValidatorSet.
	BlockID    BlockID      `json:"block_id"`
	Precommits []*CommitSig `json:"precommits" amino:"nil_elements"`

	// memoized in first call to corresponding method
	// NOTE: can't memoize in constructor because constructor
	// isn't used for unmarshaling
	height   int64
	round    int
	hash     []byte
	bitArray *bitarray.BitArray

	// memoized with hash: the size of the largest precommit's amino bytes
	maxLeafSize int
}

// NewCommit returns a new Commit with the given blockID and precommits.
// TODO: memoize ValidatorSet in constructor so votes can be easily reconstructed
// from CommitSig after #1648.
func NewCommit(blockID BlockID, precommits []*CommitSig) *Commit {
	return &Commit{
		BlockID:    blockID,
		Precommits: precommits,
	}
}

// Construct a VoteSet from the Commit and validator set. Panics
// if precommits from the commit can't be added to the voteset.
// Inverse of VoteSet.MakeCommit().
func CommitToVoteSet(chainID string, commit *Commit, vals *ValidatorSet) *VoteSet {
	height, round, typ := commit.Height(), commit.Round(), PrecommitType
	voteSet := NewVoteSet(chainID, height, round, typ, vals)
	for idx, precommit := range commit.Precommits {
		if precommit == nil {
			continue
		}
		vote := commit.GetVote(idx)
		// ValidatorAddress is not signed and is redundant with the
		// precommit's position, so take it from the set, not the wire.
		vote.ValidatorAddress, _ = vals.GetByIndex(idx)
		added, err := voteSet.AddVote(vote)
		if !added || err != nil {
			panic(fmt.Sprintf("Failed to reconstruct LastCommit: %v", err))
		}
	}
	return voteSet
}

// GetVote converts the CommitSig for the given valIdx to a Vote.
// Returns nil if the precommit at valIdx is nil.
// Panics if valIdx >= commit.Size().
func (commit *Commit) GetVote(valIdx int) *Vote {
	commitSig := commit.Precommits[valIdx]
	if commitSig == nil {
		return nil
	}

	// NOTE: this commitSig might be for a nil blockID,
	// so we can't just use commit.BlockID here.
	// For #1648, CommitSig will need to indicate what BlockID it's for !
	blockID := commitSig.BlockID
	commit.memoizeHeightRound()
	return &Vote{
		Type:             PrecommitType,
		Height:           commit.height,
		Round:            commit.round,
		BlockID:          blockID,
		Timestamp:        commitSig.Timestamp,
		ValidatorAddress: commitSig.ValidatorAddress,
		ValidatorIndex:   valIdx,
		Signature:        commitSig.Signature,
	}
}

// VoteSignBytes constructs the SignBytes for the given CommitSig.
// The only unique part of the SignBytes is the Timestamp - all other fields
// signed over are otherwise the same for all validators.
// Panics if valIdx >= commit.Size().
func (commit *Commit) VoteSignBytes(chainID string, valIdx int) []byte {
	return commit.GetVote(valIdx).SignBytes(chainID)
}

// memoizeHeightRound memoizes the height and round of the commit using
// the first non-nil vote.
// Should be called before any attempt to access `commit.height` or `commit.round`.
func (commit *Commit) memoizeHeightRound() {
	if len(commit.Precommits) == 0 {
		return
	}
	if commit.height > 0 {
		return
	}
	for _, precommit := range commit.Precommits {
		if precommit != nil {
			commit.height = precommit.Height
			commit.round = precommit.Round
			return
		}
	}
}

// Height returns the height of the commit
func (commit *Commit) Height() int64 {
	commit.memoizeHeightRound()
	return commit.height
}

// Round returns the round of the commit
func (commit *Commit) Round() int {
	commit.memoizeHeightRound()
	return commit.round
}

// Type returns the vote type of the commit, which is always VoteTypePrecommit
func (commit *Commit) Type() byte {
	return byte(PrecommitType)
}

// Size returns the number of votes in the commit
func (commit *Commit) Size() int {
	if commit == nil {
		return 0
	}
	return len(commit.Precommits)
}

// BitArray returns a BitArray of which validators voted in this commit
func (commit *Commit) BitArray() *bitarray.BitArray {
	if commit.bitArray == nil {
		commit.bitArray = bitarray.NewBitArray(len(commit.Precommits))
		for i, precommit := range commit.Precommits {
			// TODO: need to check the BlockID otherwise we could be counting conflicts,
			// not just the one with +2/3 !
			commit.bitArray.SetIndex(i, precommit != nil)
		}
	}
	return commit.bitArray
}

// GetByIndex returns the vote corresponding to a given validator index.
// Panics if `index >= commit.Size()`.
// Implements VoteSetReader.
func (commit *Commit) GetByIndex(valIdx int) *Vote {
	return commit.GetVote(valIdx)
}

// IsCommit returns true if there is at least one vote.
func (commit *Commit) IsCommit() bool {
	return len(commit.Precommits) != 0
}

// ValidateBasic performs basic validation that doesn't involve state data.
// Does not actually check the cryptographic signatures.
func (commit *Commit) ValidateBasic() error {
	// Genesis-shape: an empty-but-non-nil commit produced by
	// types.NewCommit(BlockID{}, nil). Treat as structurally valid;
	// stateful ValidateBlock distinguishes via
	// block.Height == state.InitialHeight.
	if commit.BlockID.IsZero() && len(commit.Precommits) == 0 {
		return nil
	}
	if commit.BlockID.IsZero() {
		return errors.New("Commit cannot be for nil block")
	}
	if len(commit.Precommits) == 0 {
		return errors.New("No precommits in commit")
	}
	// A commit has one entry per validator. A nil entry costs a peer 2 wire
	// bytes, so bound the count before Hash() walks them.
	if len(commit.Precommits) > MaxVotesCount {
		return fmt.Errorf("commit has too many precommits: %d, max: %d",
			len(commit.Precommits), MaxVotesCount)
	}
	height, round := commit.Height(), commit.Round()

	// Validate the precommits.
	for _, precommit := range commit.Precommits {
		// It's OK for precommits to be missing.
		if precommit == nil {
			continue
		}
		// Ensure that all votes are precommits.
		if precommit.Type != PrecommitType {
			return fmt.Errorf("invalid commit vote. Expected precommit, got %v",
				precommit.Type)
		}
		// Ensure that all heights are the same.
		if precommit.Height != height {
			return fmt.Errorf("invalid commit precommit height. Expected %v, got %v",
				height, precommit.Height)
		}
		// Ensure that all rounds are the same.
		if precommit.Round != round {
			return fmt.Errorf("invalid commit precommit round. Expected %v, got %v",
				round, precommit.Round)
		}
		// CanonicalizePartSetHeader panics on a Total outside the canonical
		// uint32 range, a check precommits in a Commit never reach.
		if total := precommit.BlockID.PartsHeader.Total; total < 0 || int64(total) > math.MaxUint32 {
			return fmt.Errorf("invalid commit precommit PartSetHeader.Total: %d out of canonical uint32 range", total)
		}
	}
	return nil
}

// Hash returns the hash of the commit
func (commit *Commit) Hash() []byte {
	if commit == nil {
		return nil
	}
	if commit.hash == nil {
		leaves := commit.leaves()
		for _, leaf := range leaves {
			commit.maxLeafSize = max(commit.maxLeafSize, len(leaf))
		}
		commit.hash = merkle.SimpleHashFromByteSlices(leaves)
	}
	return commit.hash
}

// leaves returns the leaves Hash is the Merkle root of: one per validator.
func (commit *Commit) leaves() [][]byte {
	leaves := make([][]byte, len(commit.Precommits))
	for i, precommit := range commit.Precommits {
		leaves[i] = precommit.HashLeaf()
	}
	return leaves
}

// SigProofs returns, by validator index, the proof that the precommit there
// is under Hash.
func (commit *Commit) SigProofs() []*merkle.SimpleProof {
	_, proofs := merkle.SimpleProofsFromByteSlices(commit.leaves())
	return proofs
}

// HashLeaf returns the precommit's leaf under Commit.Hash: its amino bytes,
// or nil for no precommit.
func (cs *CommitSig) HashLeaf() []byte {
	return bytesOrNil(cs)
}

// validateSigSizes checks that no precommit is larger than a vote can be, so
// that the commit is no larger than MaxOutsideCommitBytes.
func (commit *Commit) validateSigSizes() error {
	if len(commit.Precommits) > MaxVotesCount {
		return fmt.Errorf("commit has too many precommits: %d, max: %d", len(commit.Precommits), MaxVotesCount)
	}
	// Hash marshals every precommit, and keeps the largest one's size.
	if commit.Hash(); commit.maxLeafSize > MaxVoteBytes {
		return fmt.Errorf("a precommit is too big: %d bytes, max: %d", commit.maxLeafSize, MaxVoteBytes)
	}
	return nil
}

// StringIndented returns a string representation of the commit
func (commit *Commit) StringIndented(indent string) string {
	if commit == nil {
		return "nil-Commit"
	}
	precommitStrings := make([]string, len(commit.Precommits))
	for i, precommit := range commit.Precommits {
		precommitStrings[i] = precommit.String()
	}
	return fmt.Sprintf(`Commit{
%s  BlockID:    %v
%s  Precommits:
%s    %v
%s}#%v`,
		indent, commit.BlockID,
		indent,
		indent, strings.Join(precommitStrings, "\n"+indent+"    "),
		indent, commit.hash)
}

//-----------------------------------------------------------------------------

// CommitRef stands in a block's parts for its LastCommit, under the
// CommitOutsideBody consensus parameter. With Header.LastBlockID and
// Header.LastCommitHash it names one commit: Signers has a bit per validator
// of the last block, set where the commit holds a precommit, and Round is that
// commit's round.
type CommitRef struct {
	Round   int                `json:"round"`
	Signers *bitarray.BitArray `json:"signers"`
}

// NewCommitRef returns the ref that names commit.
func NewCommitRef(commit *Commit) *CommitRef {
	return &CommitRef{Round: commit.Round(), Signers: commit.BitArray().Copy()}
}

// ValidateBasic performs basic validation.
func (ref *CommitRef) ValidateBasic() error {
	if ref.Round < 0 {
		return errors.New("negative Round")
	}
	signers := ref.Signers
	if signers == nil {
		// The block at the chain's initial height follows no commit.
		if ref.Round != 0 {
			return errors.New("non-zero Round without Signers")
		}
		return nil
	}
	if signers.Bits <= 0 || signers.Bits > MaxVotesCount {
		return fmt.Errorf("Signers holds %d bits, want 1 to %d", signers.Bits, MaxVotesCount)
	}
	if err := signers.ValidateBasic(); err != nil {
		return fmt.Errorf("wrong Signers: %w", err)
	}
	// One encoding per set of signers: no bit past the last validator.
	if used := signers.Bits % 64; used != 0 && signers.Elems[len(signers.Elems)-1]>>used != 0 {
		return errors.New("Signers has a bit set past its size")
	}
	if signers.IsEmpty() {
		return errors.New("Signers is empty")
	}
	return nil
}

// names returns nil if commit is one this ref can name: a precommit exactly
// where Signers has a bit, in the ref's round.
func (ref *CommitRef) names(commit *Commit) error {
	if commit == nil {
		return errors.New("nil commit")
	}
	if len(commit.Precommits) != ref.Signers.Size() {
		return fmt.Errorf("commit has %d precommits, Signers %d bits", len(commit.Precommits), ref.Signers.Size())
	}
	for i, precommit := range commit.Precommits {
		if (precommit != nil) != ref.Signers.GetIndex(i) {
			return fmt.Errorf("precommit %d does not match Signers", i)
		}
	}
	if commit.Round() != ref.Round {
		return fmt.Errorf("commit is for round %d, ref for round %d", commit.Round(), ref.Round)
	}
	return nil
}

// String returns a string representation of the ref.
func (ref *CommitRef) String() string {
	if ref == nil {
		return "nil-CommitRef"
	}
	return fmt.Sprintf("CommitRef{R:%d %v}", ref.Round, ref.Signers)
}

//-----------------------------------------------------------------------------

// SignedHeader is a header along with the commits that prove it.
// It is the basis of the lite client.
type SignedHeader struct {
	*Header `json:"header"`
	Commit  *Commit `json:"commit"`
}

// ValidateBasic does basic consistency checks and makes sure the header
// and commit are consistent.
//
// NOTE: This does not actually check the cryptographic signatures.  Make
// sure to use a Verifier to validate the signatures actually provide a
// significantly strong proof for this header's validity.
func (sh SignedHeader) ValidateBasic(chainID string) error {
	// Make sure the header is consistent with the commit.
	if sh.Header == nil {
		return errors.New("SignedHeader missing header.")
	}
	if sh.Commit == nil {
		return errors.New("SignedHeader missing commit (precommit votes).")
	}

	// Check ChainID.
	if sh.ChainID != chainID {
		return fmt.Errorf("Header belongs to another chain '%s' not '%s'",
			sh.ChainID, chainID)
	}
	// Check Height.
	if sh.Commit.Height() != sh.Height {
		return fmt.Errorf("SignedHeader header and commit height mismatch: %v vs %v",
			sh.Height, sh.Commit.Height())
	}
	// Check Hash.
	hhash := sh.Hash()
	chash := sh.Commit.BlockID.Hash
	if !bytes.Equal(hhash, chash) {
		return fmt.Errorf("SignedHeader commit signs block %X, header is block %X",
			chash, hhash)
	}
	// ValidateBasic on the Commit.
	err := sh.Commit.ValidateBasic()
	if err != nil {
		return errors.Wrap(err, "commit.ValidateBasic failed during SignedHeader.ValidateBasic")
	}
	return nil
}

func (sh SignedHeader) String() string {
	return sh.StringIndented("")
}

// StringIndented returns a string representation of the SignedHeader.
func (sh SignedHeader) StringIndented(indent string) string {
	return fmt.Sprintf(`SignedHeader{
%s  %v
%s  %v
%s}`,
		indent, sh.Header.StringIndented(indent+"  "),
		indent, sh.Commit.StringIndented(indent+"  "),
		indent)
}

//-----------------------------------------------------------------------------

// Data contains the set of transactions included in the block
type Data struct {
	// Txs that will be applied by state @ block.Height+1.
	// NOTE: not all txs here are valid.  We're just agreeing on the order first.
	// This means that block.AppHash does not include these txs.
	Txs Txs `json:"txs"`

	// Volatile
	hash []byte
}

// Hash returns the hash of the data
func (data *Data) Hash() []byte {
	if data == nil {
		return (Txs{}).Hash()
	}
	if data.hash == nil {
		data.hash = data.Txs.Hash() // NOTE: leaves of merkle tree are TxIDs
	}
	return data.hash
}

// StringIndented returns a string representation of the transactions
func (data *Data) StringIndented(indent string) string {
	if data == nil {
		return "nil-Data"
	}
	txStrings := make([]string, min(len(data.Txs), 21))
	for i, tx := range data.Txs {
		if i == 20 {
			txStrings[i] = fmt.Sprintf("... (%v total)", len(data.Txs))
			break
		}
		txStrings[i] = fmt.Sprintf("%X (%d bytes)", tx.Hash(), len(tx))
	}
	return fmt.Sprintf(`Data{
%s  %v
%s}#%v`,
		indent, strings.Join(txStrings, "\n"+indent+"  "),
		indent, data.hash)
}

//--------------------------------------------------------------------------------

// BlockID defines the unique ID of a block as its Hash and its PartSetHeader
type BlockID struct {
	Hash        []byte        `json:"hash"`
	PartsHeader PartSetHeader `json:"parts"`
}

// Equals returns true if the BlockID matches the given BlockID
func (blockID BlockID) Equals(other BlockID) bool {
	return bytes.Equal(blockID.Hash, other.Hash) &&
		blockID.PartsHeader.Equals(other.PartsHeader)
}

// Key returns a machine-readable string representation of the BlockID
func (blockID BlockID) Key() string {
	bz, err := amino.Marshal(blockID.PartsHeader)
	if err != nil {
		panic(err)
	}
	return string(blockID.Hash) + string(bz)
}

// ValidateBasic performs basic validation.
func (blockID BlockID) ValidateBasic() error {
	// Hash can be empty in case of POLBlockID in Proposal.
	if err := ValidateHash(blockID.Hash); err != nil {
		return fmt.Errorf("wrong Hash")
	}
	if err := blockID.PartsHeader.ValidateBasic(); err != nil {
		return fmt.Errorf("wrong PartsHeader: %w", err)
	}
	return nil
}

// IsZero returns true if this is the BlockID of a nil block.
func (blockID BlockID) IsZero() bool {
	return len(blockID.Hash) == 0 &&
		blockID.PartsHeader.IsZero()
}

// IsComplete returns true if this is a valid BlockID of a non-nil block.
func (blockID BlockID) IsComplete() bool {
	return len(blockID.Hash) == tmhash.Size &&
		blockID.PartsHeader.Total > 0 &&
		len(blockID.PartsHeader.Hash) == tmhash.Size
}

// String returns a human readable string representation of the BlockID
func (blockID BlockID) String() string {
	return fmt.Sprintf(`%X:%v`, blockID.Hash, blockID.PartsHeader)
}
