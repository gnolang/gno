> **v0 — unaudited.** This package has not been formally audited.
> Use it in production at your own risk.

# `p/nt/multisig/v0`

State machine for an M-of-N treasury: signers, proposals, approvals,
a timelock, and expiry. It does not move coins. The factory realm
[`gno.land/r/nt/multisig/v0`](../../../../r/nt/multisig/v0) owns the
safes, authenticates callers with a live `cur`, and sends.

See that realm's README for `gnodev` / `gnokey` usage, and
[`gno.land/adr/pr6541_multisig_treasury.md`](../../../../../../gno.land/adr/pr6541_multisig_treasury.md)
for why this is a realm rather than a tm2 multisig account.

A safe's funds live at `chain.DerivePkgSubAddr(host, "s/<id>")`, the
address of `cur.Sub("s/<id>")` on the factory. Native coins and GRC20
are sent to that address. Spending them is a proposal.

Call proposals do not invoke the target. After execution the target
realm calls `Consume` and receives the payload once. `Consume` requires
the safe address and the minimum threshold the target trusts, so a
target that passes constants cannot be satisfied by a different safe.
Dynamic `std.Call` is not available.

`New` takes the caller's current realm and derives the host from it.
Another realm cannot build a `Safe` whose address is this factory's
sub-address. Signer and payee addresses are stored in canonical
lowercase bech32. Only the proposer can cancel an unarmed proposal;
other signers reject it, and it is cancelled once enough of them have
rejected that it can no longer pass. Execution waits for the longer of
the proposal's delay and the safe's current delay. An executed call
that is not consumed within 14 days can be dropped from the retained
list.
