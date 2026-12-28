#!/usr/bin/env bash
# Unrestrict an account so it can transfer ugnot even when bank is locked.
#
# Usage:
#   ./unrestrict-account.sh ADDR [ADDR...]
#
# Example:
#   ./unrestrict-account.sh g1abc...123
#   ./unrestrict-account.sh g1abc...123 g1def...456
#
# Environment: see README.md.
set -eo pipefail

if [ $# -eq 0 ]; then
  echo "Usage: $0 ADDR [ADDR...]" >&2
  exit 1
fi

GNOKEY_NAME="${GNOKEY_NAME:?GNOKEY_NAME is required}"
CHAIN_ID="${CHAIN_ID:?CHAIN_ID is required}"
REMOTE="${REMOTE:?REMOTE is required}"
GAS_WANTED="${GAS_WANTED:-50000000}"
GAS_FEE="${GAS_FEE:-1000000ugnot}"

# Build address list for the Gno code.
ADDR_ARGS=""
for addr in "$@"; do
  ADDR_ARGS="${ADDR_ARGS}		address(\"${addr}\"),
"
done

TMPDIR=$(mktemp -d)
trap 'rm -rf "$TMPDIR"' EXIT

cat >"$TMPDIR/unrestrict.gno" <<GOEOF
package main

import (
	"gno.land/r/gov/dao"
	"gno.land/r/sys/params"
)

func main(cur realm) {
	r := params.ProposeAddUnrestrictedAcctsRequest(
		cross(cur),
${ADDR_ARGS}	)
	pid := dao.MustCreateProposal(cross(cur), r)
	dao.MustVoteOnProposal(cross(cur), dao.NewVoteRequest(dao.YesVote, pid))
	println("Proposal", int64(pid))
}
GOEOF

echo "Unrestricting $# account(s):"
for addr in "$@"; do
  echo "  $addr"
done
echo "  Key:    ${GNOKEY_NAME}"
echo "  Chain:  ${CHAIN_ID}"
echo "  Remote: ${REMOTE}"
echo ""

source "$(dirname "${BASH_SOURCE[0]}")/lib/propose.sh" "$TMPDIR/unrestrict.gno"

echo ""
echo "Done — $# account(s) unrestricted."
