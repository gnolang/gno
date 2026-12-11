# ADR: M-of-N multisig treasury

## Status

Proposed, with a v0 implementation under `examples/`. Unaudited.
Not wired to genesis or GovDAO.

## Context

[gnolang/gno#5798](https://github.com/gnolang/gno/issues/5798) recorded the
launch allocations and asked for multisigs to hold them. The issue is
closed. [thehowl's closing note](https://github.com/gnolang/gno/issues/5798#issuecomment-6876374799)
says the numbers were reconciled in `gnolang/independence-day`, vesting
landed, and the multisigs were split into purpose-specific addresses
before gnoland-1 launched. Those addresses are tm2 accounts
(`gnokey` multisig keys, `std` multisig pubkeys). They are not a realm.

What #5798 actually required of a multisig, from the issue body and the
linked launch items:

- GovDAO T1 holds Core Treasury (40M), Ecosystem Treasury (60M), and
  Validator Treasury (20M): 120M GNOT. [#5151](https://github.com/gnolang/gno/issues/5151)
  asked for the NT1, NT2, and GovDAO addresses so genesis could pay them.
- NT multisig 1 holds NT,LLC (332M) and Investors (300M): 632M GNOT.
- NT multisig 2 is the special case for the AIB airdrop slice.
- Vesting is a separate send-limit (`must_keep`), not a job for this
  realm. [#5566](https://github.com/gnolang/gno/pull/5566) and the later
  edit in #5798 set the schedule (4% at transferability, then 4% a month
  for 24 months, with 150M of the investor allocation unlocked at once).

[#4094](https://github.com/gnolang/gno/issues/4094) asked for a reusable
treasury whose spends are approved, with room for custom rules. That
landed as `r/gov/dao/treasury` plus `p/nt/treasury`: a payment rail that
only an allowlisted DAO realm may call. `r/nt/commondao` is the other
existing treasury. It is a council and a vote, with per-DAO sub-realm
addresses, not an M-of-N signer set.

Account multisig and a realm multisig answer different questions. A tm2
multisig signs a transaction. It can send coins and call one realm
function, and every signer has to assemble that transaction off-chain.
It cannot hold a GRC20 balance under its own policy, queue a proposal
for later, or show its state in `Render`. A realm can. It cannot, on
today's VM, impersonate an arbitrary transaction the way a pubkey
multisig can.

No open PR or issue is building this realm. Searches of `gnolang/gno`
and `faddat/gno-1` for an in-flight multisig realm, gnosafe, or m-of-n
treasury returned nothing to coordinate with. The nearby open issues
are different work: [#757](https://github.com/gnolang/gno/issues/757)
(no dynamic `std.Call` in v1) and the inert-approver cost discussion.
If another multisig realm shows up, review this factory instead of
starting a second one, and leave GovDAO's vote treasury alone until
someone explicitly wants a proposal kind that spends through a safe.

`cur.Sub` exists (see `gnovm/adr/pr5890_realm_sub.md` and the native
method on `.grealm`). A sub-token's address is
`chain.DerivePkgSubAddr(host, subpath)`. Sub-tokens may only construct
a `BankerTypeRealmSend` banker. The token itself cannot be stored.
`std.Call` / dynamic import was rejected for v1 in #757, so a proposal
cannot name an arbitrary function and invoke it.

`std.Emit` moved to `chain.Emit` when std was split. Events in this
change use `chain.Emit`.

## Decision

Namespace is `nt`, version `v0`, next to `p/nt/treasury`, `p/nt/grc20`,
and `p/nt/ownable`:

- `gno.land/p/nt/multisig/v0` is the state machine. It never keeps a
  realm value and never calls untrusted code.
- `gno.land/r/nt/multisig/v0` is the factory. `Create` is permissionless.

Each safe is `cur.Sub("s/<id>")`. Coins and GRC20 sent to that address
are the safe's funds. The factory's own address is not a wallet.
`Deposit` exists only for the `gnokey maketx call -send` habit: it
forwards the entire message `-send` envelope with
`BankerTypeOriginSend` (leaving nothing stranded on the factory), and
only when `cur.Previous().IsUserCall()` so neither a published realm
nor an ephemeral `maketx run` script in the middle can consume the
caller's envelope. A realm that already holds coins sends them
straight to `SafeAddress`.

Signer identity is `cur.Previous().Address()` on a live `cur`. An EOA
can act via `maketx call` (`IsUserCall`) or `maketx run` (`IsUserRun`,
whose frame address is the signer's own account, allowing atomic
batching such as propose + approve). A published realm may also be a
signer; the immediate caller is what counts, not `OriginCaller`, so a
relaying realm cannot inherit the user's authority.

Proposals cover native coins, a GRC20 registry key, a one-shot call
authorization, signer add/remove, threshold, timelock, pause, and
unpause. MsgCall cannot pass a slice, so signers are a comma-separated
string.

There is no arbitrary cross-realm call. Execute of a call proposal
stores a payload. The target pulls it once with `Consume`, which
requires `cur.Previous().PkgPath()` to equal the proposal's target and
requires the caller to pass the safe address and minimum threshold it
trusts. A different safe, including an attacker's 1-of-1, does not
match. The authorization can be pulled for 14 days after execution and
can then be dropped from the retained list.
The safe never enters the target and the package accepts no callback
parameters (`CheckExecute` validates readiness and returns the
`Effect`; the factory verifies balance, commits via `Execute`, then
transfers). The realm passes the sub-token only to `grc20.RealmTeller`
on a `*grc20.Token` from `grc20reg`, then checks `IsCanonicalTeller`.
A spend that the safe cannot afford is rejected before the proposal is
marked executed.

The timelock starts when the current signers first reach the threshold
(`armed` becomes true and `armedAt` records the arming timestamp;
execution requires `now >= armedAt + effectiveDelay`). Revoking or
removing a signer below the threshold clears `armed` and `armedAt`, so
the delay starts over. `effectiveDelay` is the longer of the delay
stored on the proposal and the safe's delay at execution. Raising the
delay holds spends that are already pending. Lowering it does not make
them executable sooner. If the longer delay runs past `expiresAt`, the
proposal expires. `expiresAt` must fall after `now+delay` at propose
time and within 366 days. A proposal that has reached the threshold
cannot be cancelled; an approver revokes their own vote first. Only
the proposer can cancel an unarmed proposal. Other signers reject it,
and it is cancelled once `len(signers) - threshold + 1` of them have
rejected. That is the smallest set that can no longer reach the
threshold, so one signer cannot veto a proposal to remove them. After
a proposal is armed, signers who did not approve cannot stop it. The
timelock is time to notice, not a second vote.
Removing a signer deletes that address's approvals from other pending
proposals (while preserving the removed signer's approval on the
executed self-removal proposal itself for the audit trail), including
if the same address is added again later. Pause blocks coin, GRC20,
and call execution. Signer changes and unpause still run. Proposal ids
are never reused, and `Nonce` counts successful executions.

`Render` lists safes, signers, `ugnot`, watched denoms, watched GRC20
keys (symbol and registry key), and proposals. User text goes through
`sanitize.InlineText`, and inline code spans (addresses, paths, token
keys) go through `sanitize.InlineCode`. Balances read `GetCoin` for
one denom. They do not call `GetCoins`, because a third party can
stick extra denoms on the address and set the gas cost.

Caps, chosen so one safe cannot be walked without a bound: 32 signers,
64 pending proposals, at most 32 of those proposed by one signer, 128
retained proposals (older finished ones are dropped; an executed call
stays until 14 days after execution or until it is consumed), 1024
safes in the factory, at most 64 created by one address, 8 watched
denoms, 8 watched tokens, 30-day max delay, 366-day max lifetime,
280-byte memo, 512-byte payload. A denom has to match the chain's denom
grammar before it is stored or passed to `GetCoin`. Signer and payee
addresses are stored as lowercase bech32, the form
`cur.Previous().Address()` returns, so a case variant cannot open a
slot that can never sign. `New` derives the host realm from the `cur`
it is given. A caller cannot name another realm and receive that
realm's sub-address.

## Alternatives

- **Only the tm2 multisig.** Already shipped for genesis. It does not
  give GRC20, a queue, or a page. Kept as the launch mechanism; this
  realm does not replace those accounts.
- **Extend commondao.** That is a vote and a council. An M-of-N signer
  set is a smaller object. Mixing them would make every safe pay for
  DAO machinery, and commondao's execution closure can retain a
  `RealmSend` banker (see `pr6012_commondao_treasury_sub.md`). This
  factory never hands a banker to caller-supplied code.
- **One shared balance inside the factory.** Simpler, and one bug
  attributes a deposit to the wrong safe. Sub-realm addresses make the
  bank the ledger.
- **Dynamic call (`std.Call`).** Not available, and #757 says v1 will
  not add it. The pull authorization is the pattern that works now.
- **`p/demo` or a personal namespace.** `demo` is examples; a personal
  namespace hides a primitive other realms are meant to import. `nt` is
  the reusable set. Moving it after an audit is cheap because v0 is
  explicitly unaudited.

## Consequences

Anyone can create a safe and point coins at its address. GovDAO and the
NT accounts do not move by deploying this. Pointing 120M GNOT at a new
realm is a separate governance decision.

A signer who is a realm, or who passes `cur` into code they do not
trust, can still be induced to approve. That is the signer's bug, same
as handing a key to a program. The safe does not make it worse by
calling out during `Execute`.

`v0` is unaudited by a third party. The review below is the author's
pass over the paths a genesis treasury would depend on. It is not a
substitute for that audit. Do not point genesis or GovDAO at this
realm on the strength of this note.

## Security review

Threat model. The attacker can create safes, call every exported
function, deploy a realm that calls this factory, pass a `cur` they
control into a signer they have compromised, send arbitrary coins and
denoms to any address, and fill storage up to the caps. They cannot
forge `cur.Previous()`, mint a banker for an address they do not hold,
or make `Execute` call a realm of their choosing. Signers are assumed
honest about proposals they approve and careless about realms they
pass `cur` into. The chain is assumed to run this code as written;
there is no admin key.

### Signer check

`auth` requires `rlm.IsCurrent()` and then takes
`rlm.Previous().Address()`. That is the realm that was current when
this frame was entered, not `OriginCaller`. A relaying published realm
that the user called first has its own package address and does not
inherit the user's vote. Signer-gated actions do not read `OriginSend`,
so an EOA may call via either `maketx call` (`IsUserCall`) or
`maketx run` (`IsUserRun`, whose address is the signer's own account,
matching `pr6164_commondao_new_user_caller.md`). `Deposit` reads
`OriginSend`, so it requires `IsUserCall()`, which is false for both
`maketx run` and any published realm. A published realm may itself be
a signer; that is intentional, and a signer who forwards `cur` into
untrusted code can be induced to approve. `Execute` does not call out,
so the safe does not add a second way to do that.

### Sub-realm addresses

`Bind` stores `chain.DerivePkgSubAddr(host, subpath)` (and checks the
256-byte synthesized path limit), the same derivation as
`cur.Sub(subpath).Address()`. Coin and GRC20 sends go to that address.
`applyCoin` and `applyGRC20` derive the sub again and panic if it does
not match the stored address. With `Bind` as the only writer, the two
cannot diverge; the panic is a tripwire. Two safes have different
subpaths, so one safe's sub-token cannot send the other's coins. The
factory's own address is not a wallet. `MsgCall -send` credits the
called realm's primary address (and rejects unobserved `-send` on
non-payable calls), which is why `Deposit` exists, forwards the entire
`-send` envelope, and refuses every caller that is not `IsUserCall()`.

### GRC20 teller

The registry key is `path.symbol`. `canAfford` loads it with
`grc20reg.Get` and reads `BalanceOf` on the safe's address. A token
that was never registered fails here, and the proposal stays pending.
`applyGRC20` builds `RealmTeller` with the sub-token, refuses anything
`IsCanonicalTeller` rejects, and `Transfer`s. `Transfer` does not call
the recipient. A teller minted for a different realm cannot pass the
canonical check. Tokens outside `grc20reg` cannot be spent; that is a
v0 limit, not a bypass.

### Consume

`Execute` of a call stores the payload and returns. It does not enter
the target, so a callback cannot reenter on the safe's `cur` or on a
banker minted from it. `Consume` requires `Previous().PkgPath()` to
equal the proposal's target, the passed address to equal the safe, and
the passed minimum threshold to be no higher than the safe's threshold.
It refuses a second pull, a pull after 14 days, and a pull while the
safe is paused. The target package has to be a realm path, and it
cannot be the factory or a `host#...` subpath. The last rule matters if
a later version ever calls out: a target of the factory would otherwise
be an authorization to act as the factory.

### Pause

Pause blocks coin, GRC20, and call execution, and it blocks `Consume`.
Signer changes, threshold, delay, and unpause still run, so a paused
safe can still be repaired. Pause does not freeze a timelock that
already started. After unpause, a spend whose delay has elapsed can
execute in a later message. It cannot execute in the same message as
the unpause, because the unpause is the proposal that ran.

### Render

Names, memos, and prose go through `sanitize.InlineText`, while inline
code spans (addresses, denoms, package paths, token keys) go through
`sanitize.InlineCode` so backticks do not get backslash-escaped
punctuation. Watched GRC20 rows display both the token symbol and its
canonical registry key to prevent symbol spoofing, and watching
`ugnot` does not duplicate the default `ugnot` row. Paths that do not
parse or exceed the safe slice length render a fixed "unknown" string.
Balances use `GetCoin` for one denom. Watched denoms are checked with
`ValidDenom` again before `GetCoin`, so a denom that somehow failed
the write-time check cannot panic the page.

### DoS and storage

`GetCoin` panics on a denom the chain rejects. Storing one, from
`WatchDenom` or a coin proposal, would brick `Render` and `Balance`
for that safe. `ValidDenom` now uses the chain grammar (length 3 to
274, first byte `a-z` or `/`, remaining bytes the banker's set) and
both writers use it. Regression: a denom such as `NO` is rejected, and
`Render` skips a watched denom that fails the check.

Retained proposals used to grow without a bound. Loading a safe walks
that list, and so does stripping a removed signer's approvals. The cap
is 128. Past that, the oldest terminal proposal is dropped.
`ProposalForgotten` is emitted. An executed call that has not been
consumed is not terminal until 14 days after execution: the target can
still pull it. After that it can be dropped, and `Consume` returns
`ErrExpired`. If every retained record is a live unconsumed call,
`Propose` returns `ErrHistory` until one is consumed or expires. Pending proposals are capped at 64 before the history
check, so a full pending set is `ErrTooManyPending`, not `ErrHistory`.
Ids stay monotonic and are not reused. After a drop, `View` of that id
is `ErrUnknownProposal`. Chain events are the record that outlives the
cap.

`Create` is permissionless. An unbounded factory list is a storage
sink every `Render` of the home page walks. The ceiling is 1024 safes,
and one address may create at most 64 of them. Filling a personal cap
does not stop anyone else. Filling the global ceiling still blocks
later creates. That global ceiling remains a v0 storage bound.

One signer may have at most 32 pending proposals, half of the queue.
The rest stays available to the other signers. Proposals they do not
want are cleared by rejection once `len(signers) - threshold + 1`
signers have rejected, or by the proposer cancelling their own. A
1-of-1 safe can only fill its own queue, and only up to that per-signer
cap.
Watched lists are capped at 8. Signer sets are capped at 32. Loops
that walk proposals, signers, or watches are bounded by those caps.

### Findings

| Severity | Issue | Disposition |
| --- | --- | --- |
| High | `Deposit(safeID, denom, amount)` forwarded only one requested amount from `-send`, stranding any excess or additional denoms permanently on the factory address | Fixed. `Deposit(cur, safeID)` validates and forwards the entire `-send` envelope via `BankerTypeOriginSend`. |
| Medium | Exported `ExecuteChecked(..., afford func(Effect) error)` accepted a callback in a `/p/` package (violating Gno's no-callback-param rule) | Fixed. Replaced with `CheckExecute` + `Execute`; no exported function accepts a callback. |
| Medium | A denom `GetCoin` panics on could be stored and then panic `Render` | Fixed. `ValidDenom` before the write. Regression in the package and realm tests. |
| Medium | Finished proposals were retained forever, so one safe's stored list and its approval walk were unbounded | Fixed. 128 retained, oldest terminal proposal dropped, unconsumed calls kept. Regression: fill the cap, observe the oldest id disappear, observe `ErrHistory` while every retained call is unconsumed. |
| Medium | `Create` had no ceiling | Fixed. 1024 safes. Regression: a full list panics `ErrTooManySafes` without calling `New`. |
| Low | Self-removal (`KindRemoveSigner`) stripped the removed signer's approval from the executed proposal itself | Fixed. `p.status` flips to `StatusExecuted` before `applyGovernance` runs, preserving the executed audit trail. |
| Low | `Executable` did not check governance preconditions (e.g. already paused, duplicate/last signer) and returned `true` for proposals that fail `Execute` | Fixed. `Executable`, `CheckExecute`, and `Execute` share `checkReady`, which runs pure `validateGovernance`. |
| Low | `Render` wrapped `sanitize.InlineText` inside backticks (corrupting paths with `\.`) and showed GRC20 symbol without registry key | Fixed. Switched code spans to `sanitize.InlineCode`, added registry key beside symbol, deduplicated `ugnot`, and guarded `int64 -> int` safeID indexing. |
| Low | A call target of the factory, `host#...`, or malformed path (`gno.land/r/`, `gno.land/r/demo/worker#`) could be authorized | Fixed. `validTarget`/`validRealmPath`/`validSubpath` validate host and `#subpath` strictly; `validCallTarget` rejects `host == s.hostPkg`. |
| Low | `New` accepted an invalid creator address or whitespace-only name, and `Bind` did not enforce the 256-byte `DerivePkgSubAddr` cap | Fixed. `ErrInvalidAddress`, `ErrName`, and `ErrHost` enforced; `parseSigners` checks `MaxSigners` before the O(n²) dedupe loop. |
| Low | `armedAt == 0` sentinel prevented arming at unix time 0 and negative `now` was accepted | Fixed. Explicit `armed bool` field; `now < 0` rejected with `ErrExpiry`. |
| Info | Second balance, teller, and address-match checks in `applyCoin` / `applyGRC20` sit behind `canAfford` and `Bind` | Kept. Defense-in-depth; they panic rather than mark the proposal executed. |
| Info | A realm signer can be talked into approving by code it passed `cur` to | Accepted. Same class as a leaked key. `Execute` does not call out. |
| High | One signer could cancel any unarmed proposal, including their own removal | Fixed. Only the proposer cancels. Other signers reject, and the proposal is cancelled at `N-M+1` rejections. |
| Medium | An all-uppercase bech32 duplicate passed `IsValid` and opened a signer slot that can never authenticate | Fixed. Signers and payees are stored in lowercase bech32 and compared in that form. |
| Medium | One address could fill the global 1024-safe cap | Fixed. A creator may open at most 64 safes. The global cap remains. |
| Medium | `Consume` accepted an authorization from any safe whose target was the caller | Fixed. `Consume` requires the trusted safe address and a minimum threshold. |
| Low | `New` trusted a caller-supplied host path and address | Fixed. `New` derives the host from the current realm it is given. |
| Low | An armed proposal cannot be stopped by signers who did not approve | Documented. A freeze for that minority would be a one-signer veto of a proposal that already reached the threshold. An approver revokes to disarm. |
| Low | Raising the delay did not apply to proposals already pending | Fixed. Execution waits for the longer of the stored delay and the safe's current delay. |
| Low | An executed call that was never consumed was retained forever | Fixed. It can be dropped 14 days after execution, and `Consume` refuses it after that. |
| Low | `Execute` walked every proposal against every approval and signer | Fixed for spends. The walk runs only after a signer-set or threshold change, and it looks signers up in one map. `TestGasAtCaps` records the gas at the caps (324727434 on 2026-12-11, including setup). |

## Testing note

`testing.SetRealm` updates the frame it is called from. A helper
between the test and `SetRealm` is the frame that gets the override,
and the test's `cur` stays unchanged. Call `SetRealm` directly in the
test function, then `cross(cur)`. Cross-realm panics are aborts;
`revive` observes them in filetests, `recover` does not.
