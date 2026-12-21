# ADR: A rolling release's mainnet entry is written when validators may switch to it

> Amends Decision 1 of `pr6381_ledger_entry_after_upgrade.md`; mainnet's coordinated upgrades are unchanged. Supersedes in part Decision 1 of `pr6429_publish_releases_early.md` (Decision 4 below).

## Context

`pr6381` has a ledger entry written once the chain runs the release: after the halt for a coordinated upgrade, "once validators run it" for a rolling one. Its reasons were the halt height, an estimate until the GovDAO proposal setting it has executed, and the halt time, known only once the chain has halted. A rolling release has neither: its entry holds a version, a commit, an image digest and binaries, all known once CI has built it.

A supervisor that reads the ledger, such as GnoVisor, installs a rolling release only once its entry exists, within a daily window each operator sets so that validators do not all restart together. An entry written after gno-core's nodes have switched lands late on the switch day (`v1.7.1` on 2026-11-13: promoted at 04:49 UTC, entry at 06:48 UTC), past the windows that already ran, so those operators switch a day later (#6570).

## Decision

1. **Mainnet, rolling.** A rolling release's entry, and the `VALIDATOR.md` examples naming it, are written in the same step as its promotion on the agreed switch day, before the nodes switch. By then the testnet has run the same commit, and [gnoreplay](https://gnoreplay.zxq.co/) has replayed mainnet's history on it. The release is promoted only once the switch day is firm: its entry sets every supervisor installing it. Upgrades never overlap (`RELEASING.md`), so a rolling release is never below a pending halt's floor, where `promote-release.sh` would refuse it and its entry would never be written.
2. **Testnet, either kind.** A candidate's entry is written once the testnet's nodes run it, after the halt for a coordinated upgrade, and a fresh node has synced from genesis to the tip, ending on the candidate. The candidate has run nowhere before, and nothing replays a testnet's history beforehand, so that sync is the first proof that a node can follow the testnet on it; a supervisor reads the entry to sync new nodes too. Operators who switch by hand may switch as soon as the candidate is announced.
3. **Mainnet, coordinated** keeps `pr6381`'s rule: the entry is written after the halt.
4. **Timing.** Beyond upgrades never overlapping, no rule fixes when a step happens: how long a candidate runs on the testnet, how long a final waits before mainnet's switch and when a halt proposal is voted are the release manager's call, upgrade by upgrade. A halt may be set before the testnet has upgraded or the final is cut, or minutes before its height: `set-halt.sh` checks the floor's shape and that the version `REMOTE` runs does not already meet it, never that the release exists. Nothing immutable names a height either way (`pr6429`).

## Alternatives considered

- **Write a testnet candidate's entry when it is announced, as #6570 asked.** Supervisors would install a candidate that no node has run and no sync has checked. #6570 asked the same for mainnet "on the agreed day", which is Decision 1.
- **Keep writing the mainnet entry after the nodes switch.** The entry then misses the daily windows that ran before it, and those operators switch a day late.
- **Write the mainnet entry when the final is cut, before the switch day.** Supervisors would install it before the day operators agreed on.

## Consequences

- `v1.8.1` is the first release under this rule: promoted, with its entry and `VALIDATOR.md` examples, at 07:50 UTC on 2026-12-03, five minutes after gno-core's first node had started switching (07:45 UTC).
- A promoted rolling release that is withdrawn needs all three steps undone: its entry removed, the `VALIDATOR.md` examples restored, and the release before it promoted again. Supervisors that installed it keep it until their operator acts.
- `RELEASING.md` and both deployment folders' `UPGRADES.md` say when an entry is added; `RELEASING.md` also says that upgrades never overlap and leaves the halt proposal's timing to the release manager.
