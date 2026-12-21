# ADR: GovDAO grants for realms (`r/gov/grants/v0`, `r/gov/grants/wallet/v0`, `p/nt/grants/v0`)

## In short

- **Where coins go.** Coins leave the pool only by `Claim`, to the grantee's own address, or by a
  Return or Close vote, to the address that vote names and never more than it showed. Coins leave
  a wallet account only by its owner's journaled `Spend`, never while it is frozen.
- **Once approved**, a grant pays as voted unless GovDAO stops it. The first payment can be claimed
  as early as 14 days after approval: an advance needs nothing more; any other payment needs its
  report (and the verifier's sign-off, if the vote named one), then 14 days, and at least the
  grant's period after the previous payment.
- **Stopping a payment** takes a cancel or freeze vote, filed by a MsgRun-allowlisted member (3 on
  mainnet today), passed (4 of 6 today) and executed before someone claims: GovDAO has the 14 days
  after each report or sign-off, 28 if the member who files the cancellation holds the payment.
  What was paid stays paid; a freeze keeps a wallet account from spending what is still in it.
- **Trusted:** the sponsor's review, the MsgRun-allowlisted signers, the verifier if any (it can
  only withhold a payment, never speed one up), and whoever controls the grantee: an account's
  owner, or the grantee realm's code.

## Context

Projects and teams (a game shipping versions, a marketing team with a budget) want GovDAO funding
that is automated, transparent and accountable. The ask: the grantee is **code**, a realm, not a
person, and it pays for itself with progress reports. Sub-DAOs should be able to build on the same
package. Two concerns were raised: when the grantee's code is the grantee's own, it could divert
funds; and GovDAO must be able to review that code quickly, with automated help where possible.

Constraints found in the code (master and mainnet are byte-identical here):

- Only `gno.land/r/gov/dao/impl/v0` may spend the treasury (`AllowedDAOs`). Allowlisting any other
  realm would also let it replace the implementation.
- A GovDAO proposal carries a func value, so it can only be created from a member's MsgRun; on
  mainnet MsgRun is allowlisted.
- A third-party realm cannot read GovDAO membership or proposal status, and `Executor` is an open
  interface: a proposal's title, description and executor strings prove nothing about its code.
- `SimpleExecutor.Execute` only runs when invoked from `r/gov/dao`. A panic in its callback aborts
  execution and cannot be denied; a returned error can (`ExecuteOrRejectProposal`).
- Code at a public path cannot change. A **private** realm can be redeployed by its creator at
  the same path and address (#6164, #6171); a realm cannot detect that about another one, and the
  chain exposes no package source to compare.
- `cur.Sub(name)` mints a sub-realm identity `host#name` with an address of its own, which a
  banker can send from (as `r/nt/commondao` does).

## Decision

A pure lifecycle package, a GovDAO desk on it, and a wallet that hosts grantee accounts, with no
change to GovDAO.

- **Pool.** The desk's address holds the funds. Whoever holds the money GovDAO assigns to grants
  sends it there: a treasury payment proposal when the GovDAO treasury holds funds, or the holder
  of the Ecosystem Treasury account. Coins leave only to a grantee's address (derived from the
  caller) or, by proposal (`NewReturnRequest`, `NewCloseRequest`), to the address the vote names,
  normally where they came from, never more than the amount the proposal showed: funds that reach
  the pool while a close is voted stay for a return vote. Approval requires full coverage on
  top of what is committed, so every approved grant is payable.
- **Grantees are code, hosted by default.** `r/gov/grants/wallet/v0` holds one account per namespace
  (`gnogolf`, or `gnogolf/cup`), opened by whoever may deploy under that namespace (`r/sys/names`),
  owned by one address: a user, a multisig account, or a realm whose code calls the wallet (a
  handover takes the new owner's `AcceptOwnership`, so no account can be handed to an address that
  never acts, such as another account's), and identified as the sub-realm `wallet/v0#<name>` with
  its own address. Only the owner spends, each spend with a memo in the account's public journal.
  GovDAO reviews this code once, so a grant to an account needs no code review of its own: the
  review becomes "who owns it" (and, if the owner is a realm, that realm's code). The diversion
  concern is not removed: an owner can claim a due payment and spend it in the same transaction
  (`wallet/v0/filetests/z_claim_then_spend_filetest.gno`), so what bounds it is the payment sizes
  and the review window, as for any grantee; the shared code makes every spend public and leaves no
  other way out. The pages do not claim GovDAO reviewed the wallet; they link its source. A team may
  still apply from a realm of its own (`r/gnogolf/grant`); that realm's code must then be read, and
  every grant page says which case it is and prints the matching checklist.
- **One vote per grant, a report before every payment.** Payment *i* is due after a report on it, a
  14-day window, and at least the grant's period (≥ 30 days) after payment *i−1*. The one exception
  is an advance: a first payment of at most 20% of the grant, due 14 days after approval. A
  single-payment grant is therefore paid after its work is reported. A report on an advance not yet
  claimed is refused, since claiming it would discard the report; so is a report past its deadline,
  so a grantee cannot take back an expiry anyone may already call. Reports carry an optional link (a
  gno.land path or an https URL, restricted to characters that cannot end a markdown link, and
  without `$`, which on gnoweb opens a page that can prefill a transaction). The periods add up to
  at most a year; a slower grantee takes longer.
- **A named sponsor.** `NewApproveRequest` takes a review statement (who controls the grantee
  and how they are known, what was checked, any conflict of interest), checked as the approval
  will check it, and must be built in the sponsor's own MsgRun; the proposal shows the review in
  full and the grant keeps it with the address that built the request. GovDAO records the member
  who filed it as the proposal's author; a request built by one address and filed by another
  shows both.
- **An optional verifier.** `NewApproveRequest` can name a verifier, so GovDAO decides per grant
  whether payments follow the grantee's word or a check against evidence: a user, a multisig
  account, or a committee realm (for a DAO of `r/nt/commondao/v0`, the `dao/N` identity its
  executors cross with, not commondao's own address; the sponsor's review names it, since voters
  only see an address). Voters see it and the grant keeps it. A report on such a grant opens
  nothing: the verifier's `Verify` of the latest report on the next payment opens the review window,
  once, and that report is final. Silence is not consent: an unsigned report lets anyone expire the
  grant like an unreported one, which returns its reservation. A grant stores only when its current
  window opened (`OpenedAt`); which reports were signed off follows from the lifecycle
  (`SignedOff`), and each sign-off is a `GrantVerified` event, so no report carries a field every
  grant would pay storage for. The verifier cannot be the pool, the grantee or its host. Whether it
  is independent of whoever controls the grantee is for voters to judge: the desk cannot see a
  wallet account's owner (the wallet imports the desk) or a multisig's signers. GovDAO keeps the
  last word on stopping a payment, since its window still runs after the sign-off: a verifier that
  colludes leaves the grant where it would be without one. It cannot release a payment the verifier
  withholds: the grant then expires, or the grantee withdraws, and the team applies again. The
  advance is unaffected.
- **Brakes.**
  - *Cancel*, by proposal, at any time. It fails if the grant's status changed since it was
    proposed: a request approved meanwhile is a funded grant voters did not weigh.
  - *Hold.* The member who files a cancellation can push the next payment back 14 days, once per
    payment, by calling `Hold` in the same MsgRun. Hold accepts only the newest proposal, written
    by the caller, with the cancellation's exact title, an executor that names the desk as its
    creation realm, and the description of the build the desk made last for that caller in that
    block. It reads those strings and never calls `Execute`. The same-block rule stands in for a
    status check GovDAO does not expose: a hold cannot follow a vote already lost, even after
    building a throwaway cancellation. A member who deploys an executor type of their own can fake
    the strings and hold with no cancellation filed (`filetests/z_forged_hold_filetest.gno`). Such
    a type is refused when declared in a MsgRun, so on a chain where deploys need an approver this
    takes a deploy. The bound stays one hold per payment.
  - *Freeze*, by proposal (`NewFreezeRequest`). The desk pays a frozen grantee nothing, it cannot
    apply or be approved, and a frozen wallet account cannot spend or change hands, until it is
    unfrozen. Freezing a realm also stops identities it hosts from applying or being approved, even
    when it never applied under its own path (the wallet itself included). Those already approved
    stay payable until each is frozen, and their pages do not show them as frozen. Other wallet
    accounts of the same namespace are grantees of their own, and the freeze proposal says so.
  - *Withdraw and expire.* The grantee can withdraw. Anyone can expire a request pending 60 days,
    or a grant whose next payment is still unreported, or unsigned, 60 days after its period.
  - *Close*, by proposal (`NewCloseRequest`). It stops new requests and approvals and returns the
    uncommitted pool, up to what it held when proposed. Running grants go on unless the vote also
    cancels them, so a move to a v1 desk does not re-vote every running grant; a later close can
    still cancel them all. Close walks only active grants, which only GovDAO creates.
- **Spam.** A request reaches a GovDAO vote only if a member files it, so spam can only crowd
  the desk's pages. Each request locks storage that is never returned, since closed grants are
  not pruned (about 0.7 GNOT at the default price, 1.1 GNOT with a wallet account to open). The
  pages show 25 waiting requests, oldest first, and anyone can expire one after 60 days. Polkadot
  and Cosmos use deposits instead; refundable ones would mean taking coins with every request.
- **Bounded work.** Active grants and pending requests are listed separately, pending ones oldest
  first, so a flood of requests sinks below the approved grants. Pitches, reports and reviews are
  capped in bytes and lines, a page shows the last three reports, namespace counts stop at 1,000,
  and journals and account lists are paged. A freeze checks that the grantee ever applied with a
  lookup that stops at its first grant (`Filed`), so re-applying cannot make freezing it costly.
- **Identity.** `GranteeOf`: the calling realm, never a user or a MsgRun. Sub-realm identities
  (`host#sub`) are accepted, which is how wallet accounts and DAOs hosted per the Common DAO Spec
  apply; each identity has one pending request at a time.
- **Execution.** Callbacks check, then write. An underfunded approval panics so it stays
  executable (tested on a node); a stale one returns an error so it can be rejected. Every change
  of a grant's status emits an event naming it, including a superseded request and each grant a
  closing vote cancels.
- **Voters and observers.** Proposal descriptions lead with facts the desk computes and show every
  deliverable in full, so no term hides past a cut; grantee and sponsor words are escaped and
  labelled (only the pitch is clamped, and says where the full text is), and quoted line by line on
  the pages, so they cannot open a heading, link or code fence.
- **Pages.** gnoweb extensions only: cards, alerts, collapsible sections, icons, and one-click call
  forms for the calls anyone may make (Claim, Expire), for a grant's verifier (Verify) and for an
  account's owner. "Needs attention" lists payments to release, grants to expire, reports waiting
  for their verifier, and reports GovDAO can still object to. A pending grant's page names the title
  its vote carries in GovDAO's proposals rather than linking a proposal id, which a member could
  point at a look-alike.

## Alternatives considered

- **A template each team copies and GovDAO diffs.** The first version. Nothing on chain can check
  the copy, a private copy can be redeployed after the vote, and copying is the habit Gno's own
  guide argues against. Replaced by the hosted wallet; own realms remain possible with a review.
- **One treasury payment per payment.** No custody, but a supermajority vote per payment.
- **Allowlist the desk in `AllowedDAOs`.** Grants it `UpdateImpl`. Rejected.
- **Change GovDAO core** (a spender allowlist, a batch executor, a status getter). Cleaner, but a
  new impl and an upgrade vote; listed as follow-ups.
- **A desk any DAO can run, now.** Grantees can already be any DAO (a realm, a hosted `host#dao`
  identity, or the owner of a wallet account), and the lifecycle in `p/nt/grants/v0` knows nothing
  of GovDAO. The desk does: its proposals, its hold and its pages are GovDAO's. Making it generic
  before a second grantor exists would mean guessing what "approve", "hold" and "freeze" mean for
  DAOs that decide differently. Deferred; see "Next: a desk for any DAO".
- **Time-based vesting** (#6542 proposes `r/nt/vesting/v0`). A vault releases coins on a schedule
  whatever is delivered, and only a user's direct call can fund one, so GovDAO could not. Grants
  here are paid against reports instead. The two fit side by side: a funded team can vest, from its
  owner's address, what it pays its own contributors.
- **Reuse `p/moul/grants/v0`.** Its grantees are addresses and its members vote on each milestone;
  here identity is the caller's realm, the whole grant is reserved, and payments follow reports
  without a vote unless GovDAO objects.
- **A verifier on every grant.** Positive sign-off is how milestone grants are paid elsewhere
  (Arbitrum's MSS signers, Optimism's Grants Council, Polkadot's curators), but it is slower and
  the team bears the verifier's delays; it stays GovDAO's choice per grant.
- **A minority veto** (Lido's Easy Track, where a small objection blocks a payment). The desk cannot
  read GovDAO's member list, its size or a proposal's status; a member proves membership only by
  filing a proposal, as Hold does. A veto built that way would need a fixed count, so with 6
  members and 3 MsgRun signers one or two people could block a grant GovDAO approved by
  supermajority. Hold caps one member's power at a 14-day delay per payment, and the verifier
  offers a positive check instead. A status getter in GovDAO (a follow-up) would let a hold last
  until its cancellation vote ends.
- **Let GovDAO replace a verifier.** Deferred: a grant whose verifier disappears expires and the
  team applies again for what is left, one vote either way.
- **Delay wallet spends, so a freeze can catch them.** A freeze is itself a GovDAO vote, at the
  same supermajority and with no fixed duration: a delay shorter than a vote stops nothing, and a
  longer one slows every team. The window before each payment is the brake.
- **Link the open vote from a member-supplied proposal id.** A member could point it at a
  look-alike proposal; the page names the title instead.
- **Refuse sub-realm identities.** Shuts out the wallet and every DAO hosted per the Common DAO
  Spec.
- **Cap what a namespace has waiting** (3 requests, its realms and wallet accounts together).
  Dropped in review: a host such as `r/nt/commondao/v0` gives each of its DAOs an identity under
  its own namespace, so the DAOs shared 3 slots with each other and with every other realm there,
  and any three of them could hold all the slots for 60 days, longer by re-applying. A namespace
  is free (a g1 address is one), so the cap never stopped a determined actor; the storage each
  request locks is the deterrent.

## Consequences

- Deployable with the current GovDAO, by the `gov` namespace owner and, on mainnet, an approver.
- Worst case after approval: what was paid before GovDAO cancels or freezes, bounded by the
  advance, the payment sizes, the spacing and the window. Coins already in a wallet account can be
  frozen, not taken back: they move again only after an unfreeze, by the owner. There is no sweep
  by design, since the wallet has no admin, which is why voters only weigh who owns an account.
  Coins already sent to a realm of its own cannot be frozen at all.
- A wallet account's owner can hand it over after the vote (journaled, refused while frozen);
  voters are told so. The wallet calls desk v0: a v1 desk needs a v1 wallet, and owners move their
  balance by spending it to the new account.
- One member can delay one payment 14 days, no more, and only while filing the cancellation (or
  with an executor of their own, see Brakes); the hold lapses after that even if the vote is still
  open, until GovDAO exposes proposal status.
- **A passed approval the pool cannot cover stays executable**, by anyone, until the request is
  60 days old or the grantee re-applies or withdraws, or GovDAO cancels, freezes or closes: a
  claim on the next deposit. Executed first, it can leave a passed Return without its amount
  uncommitted, and anyone can then reject that Return for good
  (`govdao_grants_standing_approval.txtar`). Both votes passed; GovDAO cancels a passed approval
  it no longer wants. A close vote does not fail on the amount: it sends at most what it showed.
- **Transfer lock.** Coins leave the pool and wallet accounts through `bank.SendCoins`. If GovDAO
  ever restores `bank:p:restricted_denoms=["ugnot"]` (empty on mainnet, read 2026-11-27), every
  payment, return and spend fails until the pool and each account's address are in
  `auth:p:unrestricted_addrs`: whitelist them in the same params vote, or before funding.
- **Mainnet today (read 2026-11-26):** the GovDAO treasury realm holds no GNOT, so the pool would
  be funded from the Ecosystem Treasury account; GovDAO has 6 T1 members and no T2/T3, so every
  vote needs 4 of 6; only the 3 MsgRun-allowlisted addresses can sponsor, cancel, hold or freeze;
  a team can self-register only a `nym-…123` name or use its g1 address as namespace, so a plain
  account name such as `gnogolf` needs a GovDAO name decision first.
- **Open for GovDAO, not solved by code:** the draft Constitution asks for an accountability
  framework, a known human identity for Ecosystem Treasury recipients (here, the sponsor's review
  names the controller), purpose-bound treasuries (one pool serves every purpose here), and a
  Simple Majority freeze (GovDAO votes by supermajority, so `NewFreezeRequest` does too).
- Amounts are fixed in ugnot when voted, and a grant runs about a year, longer with late reports:
  its value follows GNOT's price. GovDAO can cancel and the team can apply again.
- Non-ugnot coins sent to the pool are stuck. Closed grants are never pruned.
- Follow-ups: a proposal-status getter in `impl` (a hold that lasts until its vote ends; it takes
  an `impl/v1` and an upgrade vote, and proposals still open at the upgrade cannot execute after
  it), a private-package getter, a batch executor (fund and approve in one vote).

## Next: a desk for any DAO

If another DAO, a sub-DAO for instance, wants to fund grants, the desk becomes a hosted realm, as
the wallet is for grantees, so that no grantor has to write and audit its own:

- One realm holds a desk per grantor, each a sub-identity (`grants#<name>`) with its own pool
  address, its own `Rules` and its own pages.
- Each desk names an **authority**: the identity whose crossing calls may approve, cancel, freeze,
  return funds and close. Any DAO whose executed proposals can make a crossing call qualifies;
  `r/nt/commondao/v0` hands its executors a DAO-scoped sub-identity that can.
- GovDAO keeps a thin adapter with what is specific to it: the proposal builders, the sponsor's
  review, and the hold, which reads GovDAO's proposals. A generic desk would offer a pause by its
  authority, or by guardians the authority names, instead.
- The wallet names the desk it applies to. `wallet/v0` is bound to this desk, so its accounts move
  to a `wallet/v1` account by spending their balance there.
