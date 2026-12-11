package multisig

import (
	"chain"
	"math"
	"strconv"
	"strings"
)

// Safe is one M-of-N treasury. The hosting realm keeps the pointer
// private: the exported methods mutate, so handing the pointer to
// another realm would hand over the treasury.
type Safe struct {
	id        int64
	name      string
	creator   address
	hostPkg   string
	hostAddr  address
	subpath   string
	addr      address
	signers   []address
	threshold int
	delay     int64
	paused    bool
	nonce     int64
	nextID    int64
	props     []*proposal
	denoms    []string
	tokens    []string
}

// New validates a safe but does not bind its sub-realm address.
// The host is rlm, which must be the current realm: a caller cannot
// name some other realm and have Address match that realm's
// sub-address. The leading int matches the other methods so this
// stays a plain function of a pure package. signersCSV is a
// comma-separated list of bech32 addresses. MsgCall cannot pass a
// slice, so the factory accepts the same encoding.
func New(_ int, rlm realm, creator address, name, signersCSV string, threshold int, delay int64) (*Safe, error) {
	if !rlm.IsCurrent() {
		return nil, ErrStaleRealm
	}
	hostPkg := rlm.PkgPath()
	hostAddr := rlm.Address()
	if !validRealmPath(hostPkg) {
		return nil, ErrHost
	}
	if !hostAddr.IsValid() || hostAddr != chain.PackageAddress(hostPkg) {
		return nil, ErrHost
	}
	var err error
	creator, err = canonicalAddress(creator)
	if err != nil {
		return nil, err
	}
	if !validText(name, 1, MaxNameLen) || strings.TrimSpace(name) == "" {
		return nil, ErrName
	}
	if delay < 0 || delay > MaxDelay {
		return nil, ErrDelay
	}
	signers, err := parseSigners(signersCSV)
	if err != nil {
		return nil, err
	}
	if threshold < 1 || threshold > len(signers) {
		return nil, ErrThreshold
	}
	for _, s := range signers {
		if s == hostAddr {
			return nil, ErrSelf
		}
	}
	return &Safe{
		name:      name,
		creator:   creator,
		hostPkg:   hostPkg,
		hostAddr:  hostAddr,
		signers:   signers,
		threshold: threshold,
		delay:     delay,
	}, nil
}

// Bind assigns id and the sub-realm address s/<id>. It never calls Sub.
func (s *Safe) Bind(id int64) (address, error) {
	if s == nil {
		return "", ErrUnbound
	}
	if s.subpath != "" {
		return "", ErrBound
	}
	if id <= 0 {
		return "", ErrHost
	}
	sub := "s/" + strconv.FormatInt(id, 10)
	if len(s.hostPkg)+1+len(sub) > MaxTargetLen {
		return "", ErrHost
	}
	addr := chain.DerivePkgSubAddr(s.hostPkg, sub)
	for _, signer := range s.signers {
		if signer == addr {
			return "", ErrSelf
		}
	}
	s.id = id
	s.subpath = sub
	s.addr = addr
	chain.Emit(
		"SafeCreated",
		"safe", strconv.FormatInt(id, 10),
		"name", s.name,
		"creator", s.creator.String(),
		"threshold", strconv.Itoa(s.threshold),
		"signers", strconv.Itoa(len(s.signers)),
		"delay", strconv.FormatInt(s.delay, 10),
		"address", addr.String(),
	)
	return addr, nil
}

// ID is the factory id, or 0 before Bind.
func (s *Safe) ID() int64 { return s.id }

// Name is the display name.
func (s *Safe) Name() string { return s.name }

// Creator is the address that created the safe. It is not an authority.
func (s *Safe) Creator() address { return s.creator }

// HostPkg is the factory realm path.
func (s *Safe) HostPkg() string { return s.hostPkg }

// Subpath is the cur.Sub argument, empty before Bind.
func (s *Safe) Subpath() string { return s.subpath }

// Address is the treasury account. Coins and GRC20 sent here are the
// safe's funds.
func (s *Safe) Address() address { return s.addr }

// Threshold is the number of current signers required.
func (s *Safe) Threshold() int { return s.threshold }

// Delay is the timelock applied to proposals created from now on.
func (s *Safe) Delay() int64 { return s.delay }

// Paused reports whether spend proposals are blocked.
func (s *Safe) Paused() bool { return s.paused }

// Nonce counts successful executions. Proposal ids are never reused.
func (s *Safe) Nonce() int64 { return s.nonce }

// SignerCount is the current signer set size.
func (s *Safe) SignerCount() int { return len(s.signers) }

// SignerAt returns the signer at index, or an invalid address.
func (s *Safe) SignerAt(i int) address {
	if i < 0 || i >= len(s.signers) {
		return ""
	}
	return s.signers[i]
}

// IsSigner reports whether addr is a current signer.
func (s *Safe) IsSigner(addr address) bool { return s.isSigner(addr) }

// Signers returns a copy of the signer set.
func (s *Safe) Signers() []address {
	out := make([]address, len(s.signers))
	copy(out, s.signers)
	return out
}

// ProposalCount is how many proposals are still retained. Finished
// proposals past MaxRetained are dropped, so this is not a lifetime count.
func (s *Safe) ProposalCount() int { return len(s.props) }

// Recent returns up to limit retained proposals, newest first.
func (s *Safe) Recent(limit int) []ProposalView {
	if s == nil || limit <= 0 || len(s.props) == 0 {
		return nil
	}
	if limit > len(s.props) {
		limit = len(s.props)
	}
	out := make([]ProposalView, limit)
	n := len(s.props)
	for i := 0; i < limit; i++ {
		out[i] = s.props[n-1-i].view()
	}
	return out
}

// PendingCount is the number of stored-pending proposals, including
// ones that are past their deadline until the next write sweeps them.
func (s *Safe) PendingCount() int {
	n := 0
	for _, p := range s.props {
		if p.status == StatusPending {
			n++
		}
	}
	return n
}

// View copies proposal id.
func (s *Safe) View(id int64) (ProposalView, error) {
	p, err := s.prop(id)
	if err != nil {
		return ProposalView{}, err
	}
	return p.view(), nil
}

// ApprovalCount counts approvals that still belong to current signers.
func (s *Safe) ApprovalCount(id int64) (int, error) {
	p, err := s.prop(id)
	if err != nil {
		return 0, err
	}
	return s.countApprovals(p), nil
}

// HasApproval reports whether addr approved and is still a signer.
func (s *Safe) HasApproval(id int64, addr address) (bool, error) {
	p, err := s.prop(id)
	if err != nil {
		return false, err
	}
	return s.isSigner(addr) && hasAddr(p.approvals, addr), nil
}

// Executable reports whether Execute would pass the status, time, vote,
// and governance precondition checks. It does not check balances.
func (s *Safe) Executable(id, now int64) (bool, error) {
	p, err := s.prop(id)
	if err != nil {
		return false, err
	}
	if now < 0 {
		return false, nil
	}
	return s.checkReady(p, now) == nil, nil
}

// WatchedDenoms returns a copy of the display denom list.
func (s *Safe) WatchedDenoms() []string {
	out := make([]string, len(s.denoms))
	copy(out, s.denoms)
	return out
}

// WatchedTokens returns a copy of the display token-key list.
func (s *Safe) WatchedTokens() []string {
	out := make([]string, len(s.tokens))
	copy(out, s.tokens)
	return out
}

// WatchDenom adds denom to the render list. Any current signer may
// call it. It does not move funds.
func (s *Safe) WatchDenom(_ int, rlm realm, denom string) error {
	if _, err := s.auth(0, rlm); err != nil {
		return err
	}
	if !validDenom(denom) {
		return ErrDenom
	}
	if hasString(s.denoms, denom) {
		return nil
	}
	if len(s.denoms) >= MaxWatched {
		return ErrWatch
	}
	s.denoms = append(s.denoms, denom)
	chain.Emit("DenomWatched", "safe", s.idStr(), "denom", denom)
	return nil
}

// WatchToken adds a grc20 registry key to the render list.
func (s *Safe) WatchToken(_ int, rlm realm, tokenKey string) error {
	if _, err := s.auth(0, rlm); err != nil {
		return err
	}
	if !validSymbol(tokenKey, MaxTokenLen) {
		return ErrToken
	}
	if hasString(s.tokens, tokenKey) {
		return nil
	}
	if len(s.tokens) >= MaxWatched {
		return ErrWatch
	}
	s.tokens = append(s.tokens, tokenKey)
	chain.Emit("TokenWatched", "safe", s.idStr(), "token", tokenKey)
	return nil
}

// UnwatchDenom removes denom from the render list.
func (s *Safe) UnwatchDenom(_ int, rlm realm, denom string) error {
	if _, err := s.auth(0, rlm); err != nil {
		return err
	}
	s.denoms = dropString(s.denoms, denom)
	return nil
}

// UnwatchToken removes tokenKey from the render list.
func (s *Safe) UnwatchToken(_ int, rlm realm, tokenKey string) error {
	if _, err := s.auth(0, rlm); err != nil {
		return err
	}
	s.tokens = dropString(s.tokens, tokenKey)
	return nil
}

// ProposeCoin queues a native-coin transfer.
func (s *Safe) ProposeCoin(_ int, rlm realm, to address, denom string, amount, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{
		kind: KindCoin, memo: memo, expiresAt: expiresAt,
		to: to, denom: denom, amount: amount,
	}, now)
}

// ProposeGRC20 queues a GRC20 transfer of a registry key.
func (s *Safe) ProposeGRC20(_ int, rlm realm, to address, tokenKey string, amount, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{
		kind: KindGRC20, memo: memo, expiresAt: expiresAt,
		to: to, tokenKey: tokenKey, amount: amount,
	}, now)
}

// ProposeCall queues a one-shot authorization for targetPkg.
// Execution does not call targetPkg. The target pulls the payload
// with Consume.
func (s *Safe) ProposeCall(_ int, rlm realm, targetPkg, payload string, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{
		kind: KindCall, memo: memo, expiresAt: expiresAt,
		targetPkg: targetPkg, payload: payload,
	}, now)
}

// ProposeAddSigner queues a signer addition.
func (s *Safe) ProposeAddSigner(_ int, rlm realm, signer address, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{
		kind: KindAddSigner, memo: memo, expiresAt: expiresAt, signer: signer,
	}, now)
}

// ProposeRemoveSigner queues a signer removal.
func (s *Safe) ProposeRemoveSigner(_ int, rlm realm, signer address, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{
		kind: KindRemoveSigner, memo: memo, expiresAt: expiresAt, signer: signer,
	}, now)
}

// ProposeThreshold queues a threshold change.
func (s *Safe) ProposeThreshold(_ int, rlm realm, threshold int, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{
		kind: KindThreshold, memo: memo, expiresAt: expiresAt, newThreshold: threshold,
	}, now)
}

// ProposeDelay queues a timelock change for future proposals.
func (s *Safe) ProposeDelay(_ int, rlm realm, delay, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{
		kind: KindDelay, memo: memo, expiresAt: expiresAt, newDelay: delay,
	}, now)
}

// ProposePause queues a pause of spend proposals.
func (s *Safe) ProposePause(_ int, rlm realm, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{kind: KindPause, memo: memo, expiresAt: expiresAt}, now)
}

// ProposeUnpause queues an unpause.
func (s *Safe) ProposeUnpause(_ int, rlm realm, expiresAt int64, memo string, now int64) (int64, error) {
	return s.propose(0, rlm, draft{kind: KindUnpause, memo: memo, expiresAt: expiresAt}, now)
}

// Approve records the caller's vote. The first time the current
// signers reach the threshold, the timelock starts.
func (s *Safe) Approve(_ int, rlm realm, id, now int64) error {
	caller, err := s.auth(0, rlm)
	if err != nil {
		return err
	}
	if now < 0 {
		return ErrExpiry
	}
	s.sweep(now)
	p, err := s.prop(id)
	if err != nil {
		return err
	}
	if err := checkPending(p); err != nil {
		return err
	}
	if hasAddr(p.approvals, caller) {
		return ErrDuplicateApproval
	}
	if hasAddr(p.rejections, caller) {
		return ErrRejected
	}
	p.approvals = append(p.approvals, caller)
	s.refreshArm(p, now)
	chain.Emit(
		"ProposalApproved",
		"safe", s.idStr(),
		"proposal", strconv.FormatInt(id, 10),
		"signer", caller.String(),
		"approvals", strconv.Itoa(s.countApprovals(p)),
		"armed_at", strconv.FormatInt(p.armedAt, 10),
	)
	return nil
}

// Revoke removes the caller's vote. Dropping under the threshold
// clears the timelock so it starts again if the proposal is re-armed.
func (s *Safe) Revoke(_ int, rlm realm, id, now int64) error {
	caller, err := s.auth(0, rlm)
	if err != nil {
		return err
	}
	if now < 0 {
		return ErrExpiry
	}
	s.sweep(now)
	p, err := s.prop(id)
	if err != nil {
		return err
	}
	if err := checkPending(p); err != nil {
		return err
	}
	kind := "ProposalApprovalRevoked"
	if hasAddr(p.approvals, caller) {
		p.approvals = dropAddr(p.approvals, caller)
		s.refreshArm(p, now)
	} else if hasAddr(p.rejections, caller) {
		p.rejections = dropAddr(p.rejections, caller)
		kind = "ProposalRejectionRevoked"
	} else {
		return ErrNotApproved
	}
	chain.Emit(
		kind,
		"safe", s.idStr(),
		"proposal", strconv.FormatInt(id, 10),
		"signer", caller.String(),
		"approvals", strconv.Itoa(s.countApprovals(p)),
		"rejections", strconv.Itoa(s.countRejections(p)),
	)
	return nil
}

// Cancel withdraws an unarmed proposal. Only its proposer may do
// this. Any other signer uses Reject. An armed proposal stays until
// an approver revokes below the threshold, or it expires. Signers
// who did not approve cannot stop it during the timelock.
func (s *Safe) Cancel(_ int, rlm realm, id, now int64) error {
	caller, err := s.auth(0, rlm)
	if err != nil {
		return err
	}
	if now < 0 {
		return ErrExpiry
	}
	s.sweep(now)
	p, err := s.prop(id)
	if err != nil {
		return err
	}
	if err := checkPending(p); err != nil {
		return err
	}
	if p.armed || s.countApprovals(p) >= s.threshold {
		return ErrArmed
	}
	if caller != p.proposer {
		return ErrNotProposer
	}
	s.markCancelled(p, caller)
	return nil
}

// Reject votes against an unarmed proposal. Once len(signers)-threshold+1
// current signers have rejected, the proposal can no longer pass and
// is cancelled. One signer is never enough to block a removal: a
// removal is only valid when the threshold leaves at least one signer,
// which makes that blocking count at least 2.
func (s *Safe) Reject(_ int, rlm realm, id, now int64) error {
	caller, err := s.auth(0, rlm)
	if err != nil {
		return err
	}
	if now < 0 {
		return ErrExpiry
	}
	s.sweep(now)
	p, err := s.prop(id)
	if err != nil {
		return err
	}
	if err := checkPending(p); err != nil {
		return err
	}
	if p.armed || s.countApprovals(p) >= s.threshold {
		return ErrArmed
	}
	if hasAddr(p.approvals, caller) {
		return ErrApproved
	}
	if hasAddr(p.rejections, caller) {
		return ErrDuplicateRejection
	}
	p.rejections = append(p.rejections, caller)
	if s.countRejections(p) >= s.blocksNeeded() {
		s.markCancelled(p, caller)
		return nil
	}
	chain.Emit(
		"ProposalRejected",
		"safe", s.idStr(),
		"proposal", strconv.FormatInt(id, 10),
		"signer", caller.String(),
		"rejections", strconv.Itoa(s.countRejections(p)),
	)
	return nil
}

func (s *Safe) markCancelled(p *proposal, by address) {
	p.status = StatusCancelled
	chain.Emit(
		"ProposalCancelled",
		"safe", s.idStr(),
		"proposal", strconv.FormatInt(p.id, 10),
		"canceller", by.String(),
	)
}

// blocksNeeded is the smallest set of rejections that makes the
// proposal unable to reach the threshold. It is N-M+1.
func (s *Safe) blocksNeeded() int {
	n := len(s.signers) - s.threshold + 1
	if n < 1 {
		return 1
	}
	return n
}

// CheckExecute validates caller authority and proposal readiness without
// mutating state. A hosting realm calls this before checking balances so
// an underfunded spend fails without consuming the proposal.
func (s *Safe) CheckExecute(_ int, rlm realm, id, now int64) (Effect, error) {
	if _, err := s.auth(0, rlm); err != nil {
		return Effect{}, err
	}
	if s.subpath == "" {
		return Effect{}, ErrUnbound
	}
	if now < 0 {
		return Effect{}, ErrExpiry
	}
	p, err := s.prop(id)
	if err != nil {
		return Effect{}, err
	}
	if err := s.checkReady(p, now); err != nil {
		return Effect{}, err
	}
	return s.effect(p), nil
}

// Execute marks a ready proposal executed, applies any governance change,
// and returns the effect the hosting realm must perform.
func (s *Safe) Execute(_ int, rlm realm, id, now int64) (Effect, error) {
	caller, err := s.auth(0, rlm)
	if err != nil {
		return Effect{}, err
	}
	if s.subpath == "" {
		return Effect{}, ErrUnbound
	}
	if now < 0 {
		return Effect{}, ErrExpiry
	}
	s.sweep(now)
	p, err := s.prop(id)
	if err != nil {
		return Effect{}, err
	}
	if err := s.checkReady(p, now); err != nil {
		return Effect{}, err
	}
	eff := s.effect(p)
	var consumeBy int64
	if p.kind == KindCall {
		var ok bool
		consumeBy, ok = add64(now, ConsumeWindow)
		if !ok {
			return Effect{}, ErrExpiry
		}
	}
	// Mark executed before applyGovernance so KindRemoveSigner's
	// stripApproval leaves this proposal's historical approvals intact.
	p.status = StatusExecuted
	p.consumeBy = consumeBy
	s.nonce++
	s.applyGovernance(p)
	// Arming of other proposals changes only when the signer set or
	// the threshold changes. Spends skip that walk.
	if p.kind == KindAddSigner || p.kind == KindRemoveSigner || p.kind == KindThreshold {
		s.refreshAll(now)
	}
	chain.Emit(
		"ProposalExecuted",
		"safe", s.idStr(),
		"proposal", strconv.FormatInt(id, 10),
		"kind", p.kind.String(),
		"executor", caller.String(),
		"nonce", strconv.FormatInt(s.nonce, 10),
	)
	return eff, nil
}

// Consume lets targetPkg pull a call payload once. rlm.Previous()
// must be that package. expectAddr is the safe address the target
// trusts, and minThreshold is the weakest policy it accepts. Both
// are checked here so a target that fills them in with constants
// cannot be satisfied by an attacker's safe. The safe does not
// call the target.
func (s *Safe) Consume(_ int, rlm realm, id int64, expectAddr address, minThreshold int, now int64) (string, error) {
	if s == nil || s.subpath == "" {
		return "", ErrUnbound
	}
	if !rlm.IsCurrent() {
		return "", ErrStaleRealm
	}
	if now < 0 {
		return "", ErrExpiry
	}
	if s.paused {
		return "", ErrPaused
	}
	p, err := s.prop(id)
	if err != nil {
		return "", err
	}
	if p.kind != KindCall || p.status != StatusExecuted {
		return "", ErrNotConsumable
	}
	if p.consumed {
		return "", ErrConsumed
	}
	if rlm.Previous().PkgPath() != p.targetPkg {
		return "", ErrUnauthorized
	}
	expect, err := canonicalAddress(expectAddr)
	if err != nil || expect != s.addr {
		return "", ErrUnauthorized
	}
	if minThreshold < 1 || minThreshold > s.threshold {
		return "", ErrThreshold
	}
	if p.consumeBy == 0 || now >= p.consumeBy {
		return "", ErrExpired
	}
	p.consumed = true
	chain.Emit(
		"AuthorizationConsumed",
		"safe", s.idStr(),
		"proposal", strconv.FormatInt(id, 10),
		"target", p.targetPkg,
	)
	return p.payload, nil
}

func (s *Safe) propose(_ int, rlm realm, d draft, now int64) (int64, error) {
	caller, err := s.auth(0, rlm)
	if err != nil {
		return 0, err
	}
	if s.subpath == "" {
		return 0, ErrUnbound
	}
	if now < 0 {
		return 0, ErrExpiry
	}
	s.sweep(now)
	if s.pendingBy(caller) >= MaxPendingPerSigner {
		return 0, ErrTooManyBySigner
	}
	if s.PendingCount() >= MaxPending {
		return 0, ErrTooManyPending
	}
	d, err = s.prepareDraft(d)
	if err != nil {
		return 0, err
	}
	if err = s.validateDraft(d, now); err != nil {
		return 0, err
	}
	if len(s.props) >= MaxRetained {
		if !s.evictOne(now) {
			return 0, ErrHistory
		}
	}
	s.nextID++
	id := s.nextID
	p := &proposal{
		id: id, kind: d.kind, proposer: caller, createdAt: now,
		delay: s.delay, expiresAt: d.expiresAt, memo: d.memo,
		to: d.to, denom: d.denom, amount: d.amount, tokenKey: d.tokenKey,
		targetPkg: d.targetPkg, payload: d.payload, signer: d.signer,
		newThreshold: d.newThreshold, newDelay: d.newDelay,
		status: StatusPending,
	}
	s.props = append(s.props, p)
	chain.Emit(
		"ProposalCreated",
		"safe", s.idStr(),
		"proposal", strconv.FormatInt(id, 10),
		"kind", d.kind.String(),
		"proposer", caller.String(),
		"expires_at", strconv.FormatInt(d.expiresAt, 10),
		"delay", strconv.FormatInt(s.delay, 10),
	)
	return id, nil
}

func (s *Safe) validateDraft(d draft, now int64) error {
	if !validText(d.memo, 0, MaxMemoLen) {
		return ErrMemo
	}
	ready, ok := add64(now, s.delay)
	if !ok || d.expiresAt <= ready {
		return ErrExpiry
	}
	horizon, ok := add64(now, MaxLifetime)
	if !ok || d.expiresAt > horizon {
		return ErrExpiry
	}
	switch d.kind {
	case KindCoin:
		if err := s.validPay(d.to, d.amount); err != nil {
			return err
		}
		if !validDenom(d.denom) {
			return ErrDenom
		}
	case KindGRC20:
		if err := s.validPay(d.to, d.amount); err != nil {
			return err
		}
		if !validSymbol(d.tokenKey, MaxTokenLen) {
			return ErrToken
		}
	case KindCall:
		if !s.validCallTarget(d.targetPkg) {
			return ErrTarget
		}
		if !validText(d.payload, 0, MaxPayloadLen) {
			return ErrPayload
		}
	case KindAddSigner:
		return s.validNewSigner(d.signer)
	case KindRemoveSigner:
		return s.validRemoveSigner(d.signer)
	case KindThreshold:
		if d.newThreshold < 1 || d.newThreshold > len(s.signers) {
			return ErrThreshold
		}
	case KindDelay:
		if d.newDelay < 0 || d.newDelay > MaxDelay {
			return ErrDelay
		}
	case KindPause:
		if s.paused {
			return ErrAlreadyPaused
		}
	case KindUnpause:
		if !s.paused {
			return ErrNotPaused
		}
	default:
		return ErrKind
	}
	return nil
}

func (s *Safe) checkReady(p *proposal, now int64) error {
	if p.status == StatusExpired || (p.status == StatusPending && now >= p.expiresAt) {
		return ErrExpired
	}
	if p.status != StatusPending {
		return ErrNotPending
	}
	if s.paused && Spend(p.kind) {
		return ErrPaused
	}
	if s.countApprovals(p) < s.threshold {
		return ErrNotReady
	}
	if !p.armed {
		return ErrTimelock
	}
	// The longer of the delay captured at propose time and the safe's
	// delay now. Raising the delay holds spends that are already in
	// flight. Lowering it does not make them executable sooner.
	ready, ok := add64(p.armedAt, s.effectiveDelay(p.delay))
	if !ok || now < ready {
		return ErrTimelock
	}
	return s.validateGovernance(p)
}

func (s *Safe) effectiveDelay(snapshot int64) int64 {
	if s.delay > snapshot {
		return s.delay
	}
	return snapshot
}

// EffectiveDelay is the timelock Execute applies to proposal id:
// the longer of the delay stored on the proposal and the safe's
// current delay.
func (s *Safe) EffectiveDelay(id int64) (int64, error) {
	p, err := s.prop(id)
	if err != nil {
		return 0, err
	}
	return s.effectiveDelay(p.delay), nil
}

func (s *Safe) validateGovernance(p *proposal) error {
	switch p.kind {
	case KindCoin, KindGRC20, KindCall:
		return nil
	case KindAddSigner:
		return s.validNewSigner(p.signer)
	case KindRemoveSigner:
		return s.validRemoveSigner(p.signer)
	case KindThreshold:
		if p.newThreshold < 1 || p.newThreshold > len(s.signers) {
			return ErrThreshold
		}
	case KindDelay:
		if p.newDelay < 0 || p.newDelay > MaxDelay {
			return ErrDelay
		}
	case KindPause:
		if s.paused {
			return ErrAlreadyPaused
		}
	case KindUnpause:
		if !s.paused {
			return ErrNotPaused
		}
	default:
		return ErrKind
	}
	return nil
}

func (s *Safe) applyGovernance(p *proposal) {
	switch p.kind {
	case KindAddSigner:
		s.signers = append(s.signers, p.signer)
		chain.Emit("SignerAdded", "safe", s.idStr(), "signer", p.signer.String())
	case KindRemoveSigner:
		s.signers = dropAddr(s.signers, p.signer)
		s.stripApproval(p.signer)
		chain.Emit("SignerRemoved", "safe", s.idStr(), "signer", p.signer.String())
	case KindThreshold:
		s.threshold = p.newThreshold
		chain.Emit("ThresholdChanged", "safe", s.idStr(), "threshold", strconv.Itoa(s.threshold))
	case KindDelay:
		s.delay = p.newDelay
		chain.Emit("DelayChanged", "safe", s.idStr(), "delay", strconv.FormatInt(s.delay, 10))
	case KindPause:
		s.paused = true
		chain.Emit("SafePaused", "safe", s.idStr())
	case KindUnpause:
		s.paused = false
		chain.Emit("SafeUnpaused", "safe", s.idStr())
	}
}

func (s *Safe) effect(p *proposal) Effect {
	return Effect{
		Kind: p.kind, SafeID: s.id, PropID: p.id,
		To: p.to, Denom: p.denom, Amount: p.amount,
		TokenKey: p.tokenKey, TargetPkg: p.targetPkg, Payload: p.payload,
	}
}

func (s *Safe) validPay(to address, amount int64) error {
	canon, err := canonicalAddress(to)
	if err != nil {
		return err
	}
	if canon == s.addr || canon == s.hostAddr {
		return ErrSelf
	}
	if amount <= 0 {
		return ErrAmount
	}
	return nil
}

func (s *Safe) validNewSigner(signer address) error {
	canon, err := canonicalAddress(signer)
	if err != nil {
		return err
	}
	if canon == s.hostAddr || canon == s.addr {
		return ErrSelf
	}
	if s.isSigner(canon) {
		return ErrDuplicateSigner
	}
	if len(s.signers) >= MaxSigners {
		return ErrSignerCount
	}
	return nil
}

func (s *Safe) validRemoveSigner(signer address) error {
	canon, err := canonicalAddress(signer)
	if err != nil {
		return err
	}
	if !s.isSigner(canon) {
		return ErrUnknownSigner
	}
	if len(s.signers) == 1 || s.threshold > len(s.signers)-1 {
		return ErrLastSigner
	}
	return nil
}

func (s *Safe) auth(_ int, rlm realm) (address, error) {
	if s == nil {
		return "", ErrUnbound
	}
	if !rlm.IsCurrent() {
		return "", ErrStaleRealm
	}
	addr := rlm.Previous().Address()
	if !s.isSigner(addr) {
		return "", ErrNotSigner
	}
	return addr, nil
}

func (s *Safe) prop(id int64) (*proposal, error) {
	if s == nil {
		return nil, ErrUnbound
	}
	if id <= 0 {
		return nil, ErrUnknownProposal
	}
	for _, p := range s.props {
		if p.id == id {
			return p, nil
		}
	}
	return nil, ErrUnknownProposal
}

func checkPending(p *proposal) error {
	if p.status == StatusExpired {
		return ErrExpired
	}
	if p.status != StatusPending {
		return ErrNotPending
	}
	return nil
}

func (s *Safe) sweep(now int64) {
	for _, p := range s.props {
		if p.status == StatusPending && now >= p.expiresAt {
			p.status = StatusExpired
			chain.Emit(
				"ProposalExpired",
				"safe", s.idStr(),
				"proposal", strconv.FormatInt(p.id, 10),
			)
		}
	}
}

func (s *Safe) refreshArm(p *proposal, now int64) {
	if p.status != StatusPending {
		return
	}
	if s.countApprovals(p) >= s.threshold {
		if !p.armed {
			p.armed = true
			p.armedAt = now
		}
		return
	}
	p.armed = false
	p.armedAt = 0
}

func (s *Safe) refreshAll(now int64) {
	live := make(map[address]struct{}, len(s.signers))
	for _, signer := range s.signers {
		live[signer] = struct{}{}
	}
	for _, p := range s.props {
		s.refreshArmLive(p, now, live)
	}
}

func (s *Safe) refreshArmLive(p *proposal, now int64, live map[address]struct{}) {
	if p.status != StatusPending {
		return
	}
	n := 0
	for _, a := range p.approvals {
		if _, ok := live[a]; ok {
			n++
		}
	}
	if n >= s.threshold {
		if !p.armed {
			p.armed = true
			p.armedAt = now
		}
		return
	}
	p.armed = false
	p.armedAt = 0
}

// evictOne drops the oldest finished proposal. s.props is ordered by
// ascending id, so the first evictable record is the oldest. An executed
// call that has not been consumed stays: the target can still pull it.
func (s *Safe) evictOne(now int64) bool {
	for i, p := range s.props {
		if !evictable(p, now) {
			continue
		}
		dropped := p.id
		copy(s.props[i:], s.props[i+1:])
		s.props[len(s.props)-1] = nil
		s.props = s.props[:len(s.props)-1]
		chain.Emit(
			"ProposalForgotten",
			"safe", s.idStr(),
			"proposal", strconv.FormatInt(dropped, 10),
		)
		return true
	}
	return false
}

func evictable(p *proposal, now int64) bool {
	switch p.status {
	case StatusCancelled, StatusExpired:
		return true
	case StatusExecuted:
		if p.kind != KindCall || p.consumed {
			return true
		}
		return p.consumeBy != 0 && now >= p.consumeBy
	default:
		return false
	}
}

func (s *Safe) countApprovals(p *proposal) int {
	n := 0
	for _, a := range p.approvals {
		if s.isSigner(a) {
			n++
		}
	}
	return n
}

func (s *Safe) countRejections(p *proposal) int {
	n := 0
	for _, a := range p.rejections {
		if s.isSigner(a) {
			n++
		}
	}
	return n
}

// RejectionCount counts rejections that still belong to current signers.
func (s *Safe) RejectionCount(id int64) (int, error) {
	p, err := s.prop(id)
	if err != nil {
		return 0, err
	}
	return s.countRejections(p), nil
}

func (s *Safe) pendingBy(signer address) int {
	n := 0
	for _, p := range s.props {
		if p.status == StatusPending && p.proposer == signer {
			n++
		}
	}
	return n
}

func (s *Safe) stripApproval(signer address) {
	for _, p := range s.props {
		if p.status != StatusPending {
			continue
		}
		p.approvals = dropAddr(p.approvals, signer)
		p.rejections = dropAddr(p.rejections, signer)
	}
}

func (s *Safe) isSigner(addr address) bool { return hasAddr(s.signers, addr) }

func (s *Safe) idStr() string { return strconv.FormatInt(s.id, 10) }

func parseSigners(csv string) ([]address, error) {
	parts := strings.Split(csv, ",")
	if len(parts) > MaxSigners {
		return nil, ErrSignerCount
	}
	out := make([]address, 0, len(parts))
	for _, part := range parts {
		addr, err := canonicalAddress(address(strings.TrimSpace(part)))
		if err != nil {
			return nil, err
		}
		if hasAddr(out, addr) {
			return nil, ErrDuplicateSigner
		}
		out = append(out, addr)
	}
	return out, nil
}

// canonicalAddress accepts any case spelling address.IsValid accepts
// and returns the lowercase form the chain uses in Previous().Address().
// Comparing or storing the raw string would open a signer slot that
// can never authenticate.
func canonicalAddress(addr address) (address, error) {
	if !addr.IsValid() {
		return "", ErrInvalidAddress
	}
	canon := address(strings.ToLower(addr.String()))
	if !canon.IsValid() {
		return "", ErrInvalidAddress
	}
	return canon, nil
}

func (s *Safe) prepareDraft(d draft) (draft, error) {
	switch d.kind {
	case KindCoin, KindGRC20:
		to, err := canonicalAddress(d.to)
		if err != nil {
			return d, err
		}
		d.to = to
	case KindAddSigner, KindRemoveSigner:
		signer, err := canonicalAddress(d.signer)
		if err != nil {
			return d, err
		}
		d.signer = signer
	}
	return d, nil
}

func validText(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

// ValidDenom reports whether denom is accepted by the chain banker.
// GetCoin panics on anything else, so a stored denom has to pass
// before it is written or rendered.
func ValidDenom(denom string) bool { return validDenom(denom) }

func validDenom(s string) bool {
	if len(s) < 3 || len(s) > MaxDenomLen {
		return false
	}
	c0 := s[0]
	if (c0 < 'a' || c0 > 'z') && c0 != '/' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == ':' || c == '/' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func (s *Safe) validCallTarget(target string) bool {
	if !validTarget(target) {
		return false
	}
	host, _, _ := chain.SplitPkgSubPath(target)
	return host != s.hostPkg
}

func validSymbol(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '/' || c == ':' || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func validRealmPath(s string) bool {
	const prefix = "gno.land/r/"
	if len(s) <= len(prefix) || len(s) > MaxTargetLen || !strings.HasPrefix(s, prefix) {
		return false
	}
	rest := s[len(prefix):]
	start := 0
	for i := 0; i <= len(rest); i++ {
		if i == len(rest) || rest[i] == '/' {
			if i == start {
				return false
			}
			start = i + 1
			continue
		}
		c := rest[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '_' || c == '.' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func validSubpath(s string) bool {
	if s == "" {
		return false
	}
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '/' {
			seg := s[start:i]
			if len(seg) == 0 {
				return false
			}
			for j := 0; j < len(seg); j++ {
				c := seg[j]
				alnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
				if (j == 0 || j == len(seg)-1) && !alnum {
					return false
				}
				if !alnum && c != '_' && c != '.' && c != '-' {
					return false
				}
			}
			start = i + 1
		}
	}
	return true
}

func validTarget(s string) bool {
	if len(s) > MaxTargetLen {
		return false
	}
	host, sub, hasSub := chain.SplitPkgSubPath(s)
	if !validRealmPath(host) {
		return false
	}
	if hasSub && !validSubpath(sub) {
		return false
	}
	return true
}

func hasAddr(list []address, addr address) bool {
	for _, a := range list {
		if a == addr {
			return true
		}
	}
	return false
}

func dropAddr(list []address, addr address) []address {
	next := make([]address, 0, len(list))
	for _, a := range list {
		if a != addr {
			next = append(next, a)
		}
	}
	return next
}

func hasString(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func dropString(list []string, s string) []string {
	next := make([]string, 0, len(list))
	for _, item := range list {
		if item != s {
			next = append(next, item)
		}
	}
	return next
}

func add64(a, b int64) (int64, bool) {
	if a < 0 || b < 0 {
		return 0, false
	}
	if a > math.MaxInt64-b {
		return 0, false
	}
	return a + b, true
}
