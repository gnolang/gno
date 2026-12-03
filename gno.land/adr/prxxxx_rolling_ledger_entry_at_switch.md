# ADR: A rolling release's mainnet entry is written when validators may switch to it

> Amends Decision 1 of `pr6381_ledger_entry_after_upgrade.md` for rolling releases. Coordinated upgrades are unchanged.

## Context

`pr6381` has a ledger entry written once the chain runs the release: after the halt for a coordinated upgrade, "once validators run it" for a rolling one. Its reason was the halt height, an estimate until the GovDAO proposal setting it has executed. A rolling release has no halt: its entry holds a version, a commit, an image digest and binaries, all known once CI has built it.

A supervisor that reads the ledger, such as GnoVisor, installs a rolling release only once its entry exists, within a daily window each operator sets so that validators do not all restart together. An entry written after gno-core's nodes have switched lands late on the switch day (`v1.7.1`: promoted at 04:49 UTC, entry at 06:48 UTC), past the windows that already ran, so those operators switch a day later (#6570).

## Decision

1. **Mainnet.** A rolling release's entry, and the `VALIDATOR.md` examples naming it, are written in the same step as its promotion on the agreed switch day, before the nodes switch. By then the testnet has run the same commit, and gnoreplay has replayed mainnet's history on it. The release is promoted only once the switch day is firm: its entry sets every supervisor installing it.
2. **Testnet.** A candidate's entry is written once the testnet's nodes run it and a fresh node has synced from genesis on it. The candidate has run nowhere before, and nothing replays a testnet's history beforehand, so the fresh sync is the first proof that a node can sync on it; a supervisor reads the entry to sync new nodes too.
3. **Coordinated upgrades** keep `pr6381`'s rule: the entry is written after the halt.

## Alternatives considered

- **Write both entries when the release is announced, as #6570 proposed.** On mainnet this is Decision 1. On a testnet, supervisors would install a candidate that no node has run and no sync has checked.
- **Keep writing the mainnet entry after the nodes switch.** The entry then misses the daily windows that ran before it, and those operators switch a day late.
- **Write the mainnet entry when the final is cut, before the switch day.** Supervisors would install it before the day operators agreed on.

## Consequences

- `v1.8.1` is the first release under this rule: promoted, with its entry and `VALIDATOR.md` examples, at 07:50 UTC on 2026-12-03, as gno-core's nodes started switching (the first at 07:45 UTC).
- A rolling release withdrawn after its promotion needs its entry removed; supervisors that installed it keep it until their operator acts.
- `RELEASING.md` and both deployment folders' `UPGRADES.md` say when an entry is added.
