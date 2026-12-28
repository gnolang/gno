#!/usr/bin/env bash
# Remove an operator from the test-13 active valset via govDAO proposal.
#
# Routes through r/sys/validators/v0's operator-keyed
# NewValidatorProposalRequest with Power=0. This is a
# force-remove — unlike the higher-level facade in
# r/gnops/valopers/proposal.NewValidatorProposalRequest, this does
# not require the operator to have called UpdateKeepRunning(false)
# first. The operator must still exist in r/gnops/valopers'
# valoperCache (v0 enforces that at proposal-creation time).
#
# Usage:
#   ./rm-validator-v0.sh <operator_address>
#
# Environment: see README.md.
set -eo pipefail

GNOKEY_NAME="${GNOKEY_NAME:?GNOKEY_NAME is required}"
CHAIN_ID="${CHAIN_ID:?CHAIN_ID is required}"
REMOTE="${REMOTE:?REMOTE is required}"
GAS_WANTED="${GAS_WANTED:-50000000}"
GAS_FEE="${GAS_FEE:-1000000ugnot}"

if [ $# -lt 1 ]; then
  echo "Usage: $0 <operator_address>"
  echo ""
  echo "Example:"
  echo "  $0 g1s2ht24e85qq3t66gc9sgdvk5kzc38yy68aaqvr"
  exit 1
fi

ADDR="$1"

TMPDIR=$(mktemp -d)
trap 'rm -rf "$TMPDIR"' EXIT

cat >"$TMPDIR/rm_validator.gno" <<GOEOF
package main

import (
	"gno.land/r/gov/dao"
	valv3 "gno.land/r/sys/validators/v0"
)

func main(cur realm) {
	r := valv3.NewValidatorProposalRequest(
		cross(cur),
		[]valv3.ValoperChange{
			valv3.NewValoperChange(address("${ADDR}"), 0),
		},
		"Remove validator ${ADDR}",
		"Remove operator ${ADDR} from the active valset.",
	)
	pid := dao.MustCreateProposal(cross(cur), r)
	dao.MustVoteOnProposal(cross(cur), dao.NewVoteRequest(dao.YesVote, pid))
	println("Proposal", int64(pid))
}
GOEOF

echo "Removing validator: ${ADDR}"
echo "  Key:    ${GNOKEY_NAME}"
echo "  Chain:  ${CHAIN_ID}"
echo "  Remote: ${REMOTE}"
echo ""

source "$(dirname "${BASH_SOURCE[0]}")/lib/propose.sh" "$TMPDIR/rm_validator.gno"
