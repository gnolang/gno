package consensus

import (
	"bytes"
	"fmt"
	"sync"
	"time"

	"github.com/gnolang/gno/tm2/pkg/amino"
	cstypes "github.com/gnolang/gno/tm2/pkg/bft/consensus/types"
	"github.com/gnolang/gno/tm2/pkg/bft/types"
	"github.com/gnolang/gno/tm2/pkg/bitarray"
	"github.com/gnolang/gno/tm2/pkg/crypto/merkle"
	"github.com/gnolang/gno/tm2/pkg/crypto/tmhash"
	"github.com/gnolang/gno/tm2/pkg/errors"
	"github.com/gnolang/gno/tm2/pkg/p2p"
)

// Under the CommitOutsideBody consensus parameter a block's parts carry a
// types.CommitRef in place of the block's LastCommit, and the node puts the
// commit back before it holds the block as its ProposalBlock:
//
//   - from the precommits of the last height it holds itself, cs.LastCommit;
//   - for any the ref names and the node lacks, or holds under other bytes,
//     from peers: a LastCommitRequestMessage names them by index, and each
//     comes back in a LastCommitSigMessage with a Merkle proof to
//     Header.LastCommitHash, so a precommit is taken only if it is the one the
//     proposer hashed.
//
// Until then the node holds the complete parts and no block, the state it is
// in while parts are still arriving: it prevotes nil when the propose step
// times out and does not finalize a commit.

// errLastCommitPending is decodeBlockParts' error for a block whose LastCommit
// the node cannot put together yet.
var errLastCommitPending = errors.New("the block's last commit is not complete")

// errStrayLastCommitRef is decodeBlockParts' error for parts that hold both a
// LastCommit and a LastCommitRef.
var errStrayLastCommitRef = errors.New("the block's parts hold a LastCommitRef beside its LastCommit")

// lastCommitFetch collects the precommits of one commit, the one hashing to
// hash, for the blocks of the current height that name it.
type lastCommitFetch struct {
	hash []byte             // Header.LastCommitHash, the root each sig is proven to
	sigs []*types.CommitSig // by validator index: the ones peers sent with a proof

	// localWrong is set once the node's own precommits, with every one it
	// lacked proven, do not hash to hash: a validator signed one precommit
	// twice. From then on only proven precommits count.
	localWrong bool

	// The block waiting, by the header of its parts, and what it lacks.
	parts types.PartSetHeader
	want  *bitarray.BitArray
}

// attachLastCommit sets the LastCommit of a block decoded from the parts under
// header. It returns errLastCommitPending when the node lacks some of it,
// having recorded what to ask peers for if the parts are the proposal's: a
// decode of other parts, as relockOnOwnPrecommit's, leaves what the proposal
// block waits for as it is.
func (cs *ConsensusState) attachLastCommit(block *types.Block, header types.PartSetHeader) error {
	ref := block.LastCommitRef
	if ref == nil {
		return nil
	}
	// State.ValidateBlock owns the rule; this keeps the node from asking peers
	// for the commit of a block it will refuse.
	if !cs.state.ConsensusParams.Block.CommitOutsideBody {
		return errors.New("wrong LastCommitRef: Block.CommitOutsideBody is off")
	}
	if err := ref.ValidateBasic(); err != nil {
		return fmt.Errorf("wrong LastCommitRef: %w", err)
	}
	size := ref.Signers.Size()
	if want := cs.state.LastValidators.Size(); size != want {
		return fmt.Errorf("wrong LastCommitRef: Signers holds %d bits for %d validators", size, want)
	}
	if size > 0 && len(block.LastCommitHash) != tmhash.Size {
		return errors.New("wrong Header.LastCommitHash: empty over a LastCommitRef with signers")
	}

	// One fetch per commit for the height: a block proposed again in a later
	// round finds the precommits fetched for it before.
	fetch := cs.commitFetches[string(block.LastCommitHash)]
	if fetch == nil {
		fetch = &lastCommitFetch{hash: block.LastCommitHash, sigs: make([]*types.CommitSig, size)}
		if cs.commitFetches == nil {
			cs.commitFetches = make(map[string]*lastCommitFetch)
		}
		cs.commitFetches[string(block.LastCommitHash)] = fetch
	}
	proposal := cs.ProposalBlockParts.HasHeader(header)

	for {
		sigs := make([]*types.CommitSig, size)
		want := bitarray.NewBitArray(size)
		proven := true
		for i := range size {
			if !ref.Signers.GetIndex(i) {
				continue
			}
			sigs[i] = fetch.sigs[i]
			if sigs[i] == nil {
				proven = false
				if !fetch.localWrong {
					sigs[i] = cs.lastPrecommit(ref.Round, i)
				}
			}
			want.SetIndex(i, sigs[i] == nil)
		}
		if proposal {
			cs.commitFetch = fetch
			fetch.parts, fetch.want = header, want
		}
		if !want.IsEmpty() {
			return errLastCommitPending
		}
		err := block.AttachLastCommit(sigs)
		if err == nil {
			return nil
		}
		if proven {
			// Each precommit is the one under LastCommitHash, so the ref and
			// the hash name different commits.
			return fmt.Errorf("wrong LastCommitRef: %w", err)
		}
		// One of the node's own differs from the proposer's: take none of them.
		fetch.localWrong = true
	}
}

// lastPrecommit returns the precommit the node holds from validator index for
// the last height, if it is one of round.
func (cs *ConsensusState) lastPrecommit(round, index int) *types.CommitSig {
	if cs.LastCommit == nil || cs.LastCommit.Round() != round || index >= cs.LastCommit.Size() {
		return nil
	}
	return cs.LastCommit.GetByIndex(index).CommitSig()
}

// addLastCommitSig takes a precommit a peer sent for one of the commits the
// node collects at this height, and decodes the waiting block once the
// proposal's commit lacks none. The proof is what admits it, so a precommit
// for a commit an earlier proposal named is kept too.
func (cs *ConsensusState) addLastCommitSig(msg *LastCommitSigMessage) error {
	fetch := cs.commitFetches[string(msg.LastCommitHash)]
	index := msg.Proof.Index
	if msg.Height != cs.Height || fetch == nil || index < 0 || index >= len(fetch.sigs) || fetch.sigs[index] != nil {
		// Late, a duplicate, or for a commit no block of this height names.
		return nil
	}
	if msg.Proof.Total != len(fetch.sigs) {
		return fmt.Errorf("last commit sig proof is for %d precommits, want %d", msg.Proof.Total, len(fetch.sigs))
	}
	leaf := msg.Sig.HashLeaf()
	if len(leaf) > types.MaxVoteBytes {
		return fmt.Errorf("last commit sig is too big: %d bytes, max: %d", len(leaf), types.MaxVoteBytes)
	}
	if err := msg.Proof.Verify(fetch.hash, leaf); err != nil {
		return fmt.Errorf("last commit sig %d does not prove to LastCommitHash: %w", index, err)
	}
	fetch.sigs[index] = msg.Sig
	fetch.want.SetIndex(index, false)

	if cs.lastCommitWaiting() != fetch || !fetch.want.IsEmpty() {
		return nil
	}
	return cs.handleCompleteProposalParts(cs.Height, cs.Round)
}

// lastCommitWaiting returns the fetch the node's complete proposal parts wait
// on to become a block, or nil. Parts under the same header can be incomplete
// again: a later round, or the commit step, starts them over.
func (cs *ConsensusState) lastCommitWaiting() *lastCommitFetch {
	fetch := cs.commitFetch
	if fetch == nil || cs.ProposalBlock != nil ||
		!cs.ProposalBlockParts.HasHeader(fetch.parts) || !cs.ProposalBlockParts.IsComplete() {
		return nil
	}
	return fetch
}

// lastCommitWant returns what the node's complete proposal parts wait for: the
// height of their block, its Header.LastCommitHash and the precommits of that
// commit to ask peers for. want is nil when they wait for nothing.
func (cs *ConsensusState) lastCommitWant() (height int64, hash []byte, want *bitarray.BitArray) {
	cs.mtx.RLock()
	defer cs.mtx.RUnlock()

	fetch := cs.lastCommitWaiting()
	if fetch == nil || fetch.want.IsEmpty() {
		return 0, nil, nil
	}
	return cs.Height, fetch.hash, fetch.want.Copy()
}

// countBits returns the number of bits set in bits.
func countBits(bits *bitarray.BitArray) (count int) {
	for i := range bits.Size() {
		if bits.GetIndex(i) {
			count++
		}
	}
	return count
}

// -----------------------------------------------------------------------------
// Reactor

const (
	// A node asks a peer for the precommits of a commit at most once per
	// lastCommitAskPeerGossips gossip sleeps.
	lastCommitAskPeerGossips = 10

	// For up to lastCommitParallelWant precommits it asks every peer that may
	// hold them, since what comes back twice is small. For more it asks one
	// peer per lastCommitAskGossips, and a peer not known to hold the block
	// only after lastCommitAskUnlikelyGossips without another being asked.
	lastCommitParallelWant       = 16
	lastCommitAskGossips         = 2
	lastCommitAskUnlikelyGossips = 6

	// A peer is sent the precommits of one commit, by count, per
	// lastCommitServeGossips, however many requests it makes.
	lastCommitServeGossips = 5
)

// lastCommitAsk paces a node's LastCommitRequestMessages for one commit: the
// first for a commit goes out at once, so that a node catching up height by
// height does not wait out the pace of the height before.
type lastCommitAsk struct {
	hash string
	last time.Time
}

// due reports whether a request for the commit hashing to hash may go out now.
func (ask *lastCommitAsk) due(hash []byte, now time.Time, interval time.Duration) bool {
	return ask.hash != string(hash) || now.Sub(ask.last) >= interval
}

// lastCommitAsks is a lastCommitAsk over all of a node's peers.
type lastCommitAsks struct {
	mtx sync.Mutex
	ask lastCommitAsk
}

func (asks *lastCommitAsks) due(hash []byte, now time.Time, interval time.Duration) bool {
	asks.mtx.Lock()
	defer asks.mtx.Unlock()
	return asks.ask.due(hash, now, interval)
}

func (asks *lastCommitAsks) asked(hash []byte, now time.Time) {
	asks.mtx.Lock()
	defer asks.mtx.Unlock()
	asks.ask = lastCommitAsk{hash: string(hash), last: now}
}

// peerLastCommit is a peer's part in fetching last commits, both ways.
type peerLastCommit struct {
	// What this node asked the peer for last, and how many precommits it
	// still takes from the peer for it.
	asked  lastCommitAsk
	height int64
	expect int

	// What is left to serve of the peer's last request.
	request *LastCommitRequestMessage
	commit  *types.Commit // the commit it names, once loaded
	proofs  []*merkle.SimpleProof
	next    int // the first validator index not yet looked at

	// The precommits sent to the peer since window started.
	window time.Time
	sent   int
}

// askedLastCommit records that this node asked the peer for want precommits of
// the commit hashing to hash, of the block at height.
func (ps *PeerState) askedLastCommit(height int64, hash []byte, want int, now time.Time) {
	ps.mtx.Lock()
	defer ps.mtx.Unlock()
	ps.lastCommit.asked = lastCommitAsk{hash: string(hash), last: now}
	ps.lastCommit.height, ps.lastCommit.expect = height, want
}

// lastCommitAskDue reports whether this node may ask the peer now.
func (ps *PeerState) lastCommitAskDue(hash []byte, now time.Time, interval time.Duration) bool {
	ps.mtx.Lock()
	defer ps.mtx.Unlock()
	return ps.lastCommit.asked.due(hash, now, interval)
}

// takeLastCommitSig reports whether msg is one of the precommits this node
// asked the peer for, by count, and counts it.
func (ps *PeerState) takeLastCommitSig(msg *LastCommitSigMessage) bool {
	ps.mtx.Lock()
	defer ps.mtx.Unlock()
	ask := &ps.lastCommit
	if ask.expect <= 0 || ask.height != msg.Height || ask.asked.hash != string(msg.LastCommitHash) {
		return false
	}
	ask.expect--
	return true
}

// setLastCommitRequest records a peer's request, replacing what is left of its
// last one.
func (ps *PeerState) setLastCommitRequest(msg *LastCommitRequestMessage) {
	ps.mtx.Lock()
	defer ps.mtx.Unlock()
	serve := &ps.lastCommit
	serve.request, serve.commit, serve.proofs, serve.next = msg, nil, nil, 0
}

// nextLastCommitSig returns the next message that serves the peer's request,
// and that request, or nil when nothing is left of it or the peer has been
// sent its share for now. load returns the commit a request names. The same
// message comes back until sentLastCommitSig counts it as sent. Only the
// peer's gossipDataRoutine calls either.
func (ps *PeerState) nextLastCommitSig(now time.Time, interval time.Duration,
	load func(height int64, hash []byte) *types.Commit,
) (*LastCommitSigMessage, *LastCommitRequestMessage) {
	ps.mtx.Lock()
	serve := &ps.lastCommit
	if now.Sub(serve.window) >= interval {
		serve.window, serve.sent = now, 0
	}
	request, loaded, height := serve.request, serve.commit != nil, ps.PRS.Height
	// One commit's worth per window: a request cannot be for more precommits
	// than its Want has bits.
	spent := request != nil && serve.sent >= request.Want.Size()
	ps.mtx.Unlock()
	if request == nil || spent {
		return nil, nil
	}

	var (
		commit *types.Commit
		proofs []*merkle.SimpleProof
	)
	// A peer asks for the last commit of the block it works on: one at its
	// own height, or the next if its step message is still on the way.
	if !loaded && (request.Height == height || request.Height == height+1) {
		commit = load(request.Height, request.LastCommitHash)
		if commit != nil && len(commit.Precommits) == request.Want.Size() {
			proofs = commit.SigProofs()
		}
	}

	ps.mtx.Lock()
	defer ps.mtx.Unlock()
	if serve.request != request {
		// Receive replaced it: the next call serves the new one.
		return nil, nil
	}
	if !loaded {
		if proofs == nil {
			serve.request = nil
			return nil, nil
		}
		serve.commit, serve.proofs = commit, proofs
	}
	for ; serve.next < len(serve.commit.Precommits); serve.next++ {
		index := serve.next
		if sig := serve.commit.Precommits[index]; sig != nil && request.Want.GetIndex(index) {
			return &LastCommitSigMessage{
				Height:         request.Height,
				LastCommitHash: request.LastCommitHash,
				Sig:            sig,
				Proof:          *serve.proofs[index],
			}, request
		}
	}
	serve.request, serve.commit, serve.proofs = nil, nil, nil
	return nil, nil
}

// sentLastCommitSig moves on from the message nextLastCommitSig returned last
// for request, unless Receive replaced the request since.
func (ps *PeerState) sentLastCommitSig(request *LastCommitRequestMessage) {
	ps.mtx.Lock()
	defer ps.mtx.Unlock()
	if serve := &ps.lastCommit; serve.request == request {
		serve.next++
		serve.sent++
	}
}

// loadLastCommit returns the LastCommit of the block at height whose
// Header.LastCommitHash is hash, if the node holds that block with its commit.
func (conR *ConsensusReactor) loadLastCommit(height int64, hash []byte) *types.Commit {
	rs := conR.conS.GetRoundState()
	if height == rs.Height {
		for _, block := range []*types.Block{rs.ProposalBlock, rs.LockedBlock, rs.ValidBlock} {
			if block != nil && block.LastCommit != nil && bytes.Equal(block.LastCommitHash, hash) {
				return block.LastCommit
			}
		}
		return nil
	}
	if height > rs.Height {
		return nil
	}
	meta := conR.conS.blockStore.LoadBlockMeta(height)
	if meta == nil || !bytes.Equal(meta.Header.LastCommitHash, hash) {
		return nil
	}
	return conR.conS.blockStore.LoadBlockCommit(height - 1)
}

// gossipLastCommit asks the peer for the precommits this node waits for, and
// sends it one precommit of the last commit it asked for. It reports whether
// it sent a precommit, as more may follow.
func (conR *ConsensusReactor) gossipLastCommit(peer p2p.PeerConn, ps *PeerState, rs *cstypes.RoundState, prs *cstypes.PeerRoundState) bool {
	gossip := conR.conS.config.PeerGossipSleepDuration
	now := time.Now()

	// Any peer at this height or above may hold the block with its commit,
	// and one that does not sends nothing back.
	if height, hash, want := conR.conS.lastCommitWant(); want != nil && prs.Height >= height &&
		ps.lastCommitAskDue(hash, now, lastCommitAskPeerGossips*gossip) {
		count := countBits(want)
		due := count <= lastCommitParallelWant
		if !due {
			// A peer past the height has the block in its store, and one
			// known to have every part is the likeliest to have its commit.
			pace := lastCommitAskUnlikelyGossips
			if prs.Height > height ||
				(rs.ProposalBlockParts.HasHeader(prs.ProposalBlockPartsHeader) && prs.ProposalBlockParts.IsFull()) {
				pace = lastCommitAskGossips
			}
			due = conR.lastCommitAsks.due(hash, now, time.Duration(pace)*gossip)
		}
		if due {
			msg := &LastCommitRequestMessage{Height: height, LastCommitHash: hash, Want: want}
			conR.Logger.Debug("Asking for last commit sigs", "peer", peer, "height", height, "want", want)
			// A request that did not go out leaves the peer and the pace free.
			if peer.Send(DataChannel, amino.MustMarshalAny(msg)) {
				ps.askedLastCommit(height, hash, count, now)
				conR.lastCommitAsks.asked(hash, now)
			}
		}
	}

	msg, request := ps.nextLastCommitSig(now, lastCommitServeGossips*gossip, conR.loadLastCommit)
	if msg == nil {
		return false
	}
	if peer.Send(DataChannel, amino.MustMarshalAny(msg)) {
		ps.sentLastCommitSig(request)
	} else {
		// The precommit stays next to send. Send fails at once to a peer whose
		// node info leaves out DataChannel.
		time.Sleep(gossip)
	}
	return true
}

// -----------------------------------------------------------------------------
// Messages

// LastCommitRequestMessage asks a peer for precommits of the LastCommit of the
// block at Height whose Header.LastCommitHash is LastCommitHash: the ones at
// the validator indexes set in Want.
type LastCommitRequestMessage struct {
	Height         int64
	LastCommitHash []byte
	Want           *bitarray.BitArray
}

// ValidateBasic performs basic validation.
func (m *LastCommitRequestMessage) ValidateBasic() error {
	if m.Height <= 0 {
		return errors.New("Non-positive Height")
	}
	if len(m.LastCommitHash) != tmhash.Size {
		return fmt.Errorf("wrong LastCommitHash size: %d, want %d", len(m.LastCommitHash), tmhash.Size)
	}
	if m.Want.Size() == 0 {
		return errors.New("Empty Want")
	}
	if m.Want.Size() > types.MaxVotesCount {
		return fmt.Errorf("want bit array is too big: %d, max: %d", m.Want.Size(), types.MaxVotesCount)
	}
	if err := m.Want.ValidateBasic(); err != nil {
		return fmt.Errorf("wrong Want: %w", err)
	}
	return nil
}

// String returns a string representation.
func (m *LastCommitRequestMessage) String() string {
	return fmt.Sprintf("[LastCommitRequest H:%v %X %v]", m.Height, m.LastCommitHash, m.Want)
}

// LastCommitSigMessage answers a LastCommitRequestMessage with one precommit
// of the commit, at validator index Proof.Index, and the proof that it is
// under LastCommitHash, the Header.LastCommitHash of the block at Height.
type LastCommitSigMessage struct {
	Height         int64
	LastCommitHash []byte
	Sig            *types.CommitSig
	Proof          merkle.SimpleProof
}

// ValidateBasic performs basic validation.
func (m *LastCommitSigMessage) ValidateBasic() error {
	if m.Height <= 0 {
		return errors.New("Non-positive Height")
	}
	if len(m.LastCommitHash) != tmhash.Size {
		return fmt.Errorf("wrong LastCommitHash size: %d, want %d", len(m.LastCommitHash), tmhash.Size)
	}
	if m.Sig == nil {
		return errors.New("nil Sig")
	}
	if err := m.Proof.ValidateBasic(); err != nil {
		return fmt.Errorf("wrong Proof: %w", err)
	}
	if m.Proof.Total <= 0 || m.Proof.Total > types.MaxVotesCount {
		return fmt.Errorf("proof is for %d precommits, want 1 to %d", m.Proof.Total, types.MaxVotesCount)
	}
	if m.Proof.Index >= m.Proof.Total {
		return fmt.Errorf("proof index %d out of range for total %d", m.Proof.Index, m.Proof.Total)
	}
	return nil
}

// String returns a string representation.
func (m *LastCommitSigMessage) String() string {
	return fmt.Sprintf("[LastCommitSig H:%v I:%v/%v]", m.Height, m.Proof.Index, m.Proof.Total)
}
