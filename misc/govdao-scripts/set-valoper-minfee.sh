#!/usr/bin/env bash
# Update the valoper registration minimum fee via govDAO proposal.
#
# Usage:
#   ./set-valoper-minfee.sh <amount_ugnot>
#   ./set-valoper-minfee.sh 0          # disable registration fee
#   ./set-valoper-minfee.sh 20000000   # set to 20 GNOT
#
# Environment: see README.md.
set -eo pipefail

if [ $# -ne 1 ]; then
  echo "Usage: $0 <amount_ugnot>" >&2
  echo "       $0 0          # disable registration fee" >&2
  echo "       $0 20000000   # set to 20 GNOT" >&2
  exit 1
fi

MIN_FEE="$1"

GNOKEY_NAME="${GNOKEY_NAME:?GNOKEY_NAME is required}"
CHAIN_ID="${CHAIN_ID:?CHAIN_ID is required}"
REMOTE="${REMOTE:?REMOTE is required}"
GAS_WANTED="${GAS_WANTED:-50000000}"
GAS_FEE="${GAS_FEE:-1000000ugnot}"

TMPDIR=$(mktemp -d)
trap 'rm -rf "$TMPDIR"' EXIT

cat >"$TMPDIR/set_minfee.gno" <<GOEOF
package main

import (
	"gno.land/r/gov/dao"
	"gno.land/r/gnops/valopers/proposal"
)

func main(cur realm) {
	r := proposal.ProposeNewMinFeeProposalRequest(cross(cur), int64(${MIN_FEE}))
	pid := dao.MustCreateProposal(cross(cur), r)
	dao.MustVoteOnProposal(cross(cur), dao.NewVoteRequest(dao.YesVote, pid))
	println("Proposal", int64(pid))
}
GOEOF

echo "Setting valoper registration min fee to: ${MIN_FEE} ugnot"
echo "  Key:    ${GNOKEY_NAME}"
echo "  Chain:  ${CHAIN_ID}"
echo "  Remote: ${REMOTE}"
echo ""

source "$(dirname "${BASH_SOURCE[0]}")/lib/propose.sh" "$TMPDIR/set_minfee.gno"

echo ""
echo "Done — valoper min fee updated to ${MIN_FEE} ugnot."
