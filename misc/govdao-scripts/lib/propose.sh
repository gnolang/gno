# shellcheck shell=bash
# Sourced as the last step of a voting script, with the program to send as argument. The program
# creates a proposal, votes YES and prints "Proposal <id>".
#
# The execution goes in a transaction of its own. Where one vote does not pass a proposal, it is
# refused, and in the same transaction it would undo the proposal and the vote too.

gnokey maketx run \
  -gas-wanted "$GAS_WANTED" \
  -gas-fee "$GAS_FEE" \
  -broadcast \
  -chainid "$CHAIN_ID" \
  -remote "$REMOTE" \
  "$GNOKEY_NAME" \
  "$1" | tee "$TMPDIR/propose.out"

PID=$(sed -n 's/^Proposal \([0-9]*\)$/\1/p' "$TMPDIR/propose.out")
if [ -z "$PID" ]; then
  echo "error: no proposal id in the output above, so nothing was executed" >&2
  exit 1
fi

echo ""
echo "Executing proposal ${PID}"
if ! gnokey maketx call \
  -pkgpath gno.land/r/gov/dao \
  -func ExecuteProposal \
  -args "$PID" \
  -gas-wanted "$GAS_WANTED" \
  -gas-fee "$GAS_FEE" \
  -broadcast \
  -chainid "$CHAIN_ID" \
  -remote "$REMOTE" \
  "$GNOKEY_NAME"; then
  # gnokey also fails when the node stops waiting for the block, and the execution may still land.
  echo "" >&2
  echo "Proposal ${PID} exists, with your YES vote, but was not confirmed as executed:" >&2
  echo "see the error above, and check the proposal before retrying." >&2
  echo "If it needs more votes, other members vote, then anyone calls ExecuteProposal of" >&2
  echo "gno.land/r/gov/dao. Running this script again would create a second proposal." >&2
  exit 1
fi
