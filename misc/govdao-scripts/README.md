# govDAO Scripts

Shared scripts for govDAO governance operations. These scripts require `GNOKEY_NAME`, `CHAIN_ID`, and `REMOTE` to be set.

`set-halt.sh` also reads the version the node at `REMOTE` runs from its `/status` (with `curl`, or `wget` when `curl` is missing) and refuses a `MIN_VERSION` that version already meets: such a floor gates nothing after the halt and refuses every restart of the running binary before it (see [Restart gates](../../gno.land/cmd/gnoland/UPGRADES.md#restart-gates)). It reads one node, directly as `gnokey` does (proxy variables are ignored), and prints the version it compared: behind a load balancer, check the other nodes when the network runs mixed versions. It checks when the proposal is created, and once the vote passes, any account can execute the proposal: if nodes may move to a newer version during the vote, read their `/status` again before casting the vote that passes it, and vote no if one already meets `MIN_VERSION`. A `REMOTE` it cannot read stops the script; cancelling (height `0`) reads nothing.

**Don't call these scripts directly** — use the deployment wrapper instead:

```bash
# From the deployment directory:
./govdao-exec.sh                                     # list available commands
./govdao-exec.sh add-validator-from-valopers ADDR    # v0: add a validator registered at r/gnops/valopers
./govdao-exec.sh add-validator-v0 OPADDR [POWER]     # v0: add validator by operator-address (test-13+)
./govdao-exec.sh rm-validator-v0 OPADDR              # v0: remove validator by operator-address (test-13+)
./govdao-exec.sh register-valoper MONIKER DESC TYPE OPADDR PUBKEY   # operator self-register profile (NOT govDAO-signed)
./govdao-exec.sh register-user USERNAME ADDR         # govDAO-grant a custom username for ADDR
./govdao-exec.sh extend-govdao-t1                    # add 6 T1 members to govDAO (one-time bootstrap)
./govdao-exec.sh unrestrict-account ADDR [ADDR...]   # allow address(es) to transfer ugnot
./govdao-exec.sh restrict-account ADDR [ADDR...]     # re-restrict account(s) from transferring ugnot
./govdao-exec.sh set-cla URL                         # set/update CLA document via govDAO proposal
./govdao-exec.sh set-valoper-minfee AMOUNT           # update valoper registration minimum fee
./govdao-exec.sh set-halt HEIGHT MIN_VERSION          # schedule a coordinated halt (HEIGHT 0 cancels)
```

The validator commands route through `r/sys/validators/v0` (operator-keyed,
post-VALOPLAN2), which nodes read since test-13. No command uses
`r/sys/validators/v2`: no node reads it, so a proposal there changes no validator.

A command that votes sends two transactions: one creates the proposal and votes YES,
the other executes it. Where one vote does not pass a proposal, the second is refused:
the command prints the proposal id and fails, and the proposal and the vote stay.

Each deployment wrapper (e.g., `misc/deployments/mainnet.gno.land/govdao-exec.sh`; a couple of older deployments name it `govdao`) sets the correct chain ID, RPC endpoint, and default key name.
