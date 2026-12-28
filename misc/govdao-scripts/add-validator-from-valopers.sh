#!/usr/bin/env bash
# Add a validator from the r/gnops/valopers registry via govDAO proposal.
#
# Uses r/gnops/valopers/proposal.NewValidatorProposalRequest to look up the
# valoper profile on-chain and create a governance proposal, then votes YES
# and executes it. Refuses an operator that is already a validator: the same
# request would set its power to 1, or remove it if KeepRunning is false.
#
# Usage:
#   ./add-validator-from-valopers.sh <address>
#
# Environment: see README.md.
set -eo pipefail

GNOKEY_NAME="${GNOKEY_NAME:?GNOKEY_NAME is required}"
CHAIN_ID="${CHAIN_ID:?CHAIN_ID is required}"
REMOTE="${REMOTE:?REMOTE is required}"
# The proposal quotes the operator's whole profile, so its gas grows with it.
GAS_WANTED="${GAS_WANTED:-100000000}"
GAS_FEE="${GAS_FEE:-1000000ugnot}"

if [ $# -lt 1 ]; then
  echo "Usage: $0 <address>"
  echo ""
  echo "Looks up the valoper profile from r/gnops/valopers and creates a"
  echo "govDAO proposal to add them to the validator set, votes YES, and"
  echo "executes it."
  echo ""
  echo "The valoper must have registered at r/gnops/valopers first."
  echo ""
  echo "Example:"
  echo "  $0 g1abc...xyz"
  exit 1
fi

ADDR="$1"

TMPDIR=$(mktemp -d)
trap 'rm -rf "$TMPDIR"' EXIT

cat >"$TMPDIR/add_from_valopers.gno" <<GOEOF
package main

import (
	"gno.land/r/gov/dao"
	"gno.land/r/gnops/valopers"
	"gno.land/r/gnops/valopers/proposal"
	"gno.land/r/sys/validators/v0"
)

func main(cur realm) {
	if validators.IsValidator(valopers.GetByAddr("${ADDR}").SigningAddress) {
		panic("${ADDR} is already a validator: use add-validator-v0 to set its power, rm-validator-v0 to remove it")
	}
	r := proposal.NewValidatorProposalRequest(cross(cur), address("${ADDR}"))
	pid := dao.MustCreateProposal(cross(cur), r)
	dao.MustVoteOnProposal(cross(cur), dao.NewVoteRequest(dao.YesVote, pid))
	println("Proposal", int64(pid))
}
GOEOF

echo "Adding validator from valopers: ${ADDR}"
echo "  Key:    ${GNOKEY_NAME}"
echo "  Chain:  ${CHAIN_ID}"
echo "  Remote: ${REMOTE}"
echo ""

source "$(dirname "${BASH_SOURCE[0]}")/lib/propose.sh" "$TMPDIR/add_from_valopers.gno"
