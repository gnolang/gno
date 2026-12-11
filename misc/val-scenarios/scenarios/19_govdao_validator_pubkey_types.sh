#!/usr/bin/env bash
set -euo pipefail

SCENARIO_CI=false
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source "${ROOT_DIR}/lib/scenario.sh"

scenario_init "scenario-19"
trap scenario_finish EXIT
MASTER_IMAGE="${MASTER_IMAGE:-gno-val-scenario-core:master}"
have_master=false
if docker image inspect "$MASTER_IMAGE" >/dev/null 2>&1; then have_master=true; fi
# val1 can commit alone during recovery. Once admitted, val4 must sign for quorum.
gen_validator val1 --power 5 --controllable-signer
gen_validator val2
gen_validator val3
gen_validator val4 --not-in-genesis --power 8
prepare_network
val4_secrets() { run_in_image -v "${NODE_DATA_DIR[val4]}:/data" "$IMAGE_NAME" secrets "$@"; }
val4_secrets init --key-type secp256k1 --data-dir /data/secrets --force validator_key
addr="$(val4_secrets get validator_key.address --data-dir /data/secrets --raw)"
pubkey="$(val4_secrets get validator_key.pub_key --data-dir /data/secrets --raw)"
NODE_ADDRESS[val4]="$addr"
NODE_PUBKEY[val4]="$pubkey"
# Leave consensus idle between transactions while arming the activation gate.
for node in val1 val2 val3; do set_config_value "$node" consensus.create_empty_blocks false; done
set_config_value val4 rpc.timeout_broadcast_tx_commit 60s
start_all_nodes
# Each validator resumes ordinary empty blocks on its recovery restart.
for node in val1 val2 val3; do set_config_value "$node" consensus.create_empty_blocks true; done
wait_for_height val1 1
wait_for_height val4 1

dir="$SCENARIO_DIR/scripts"
mkdir -p "$dir"
ed=/tm.PubKeyEd25519
secp=/tm.PubKeySecp256k1
rpc() { curl -fsS --max-time 5 "$(node_rpc_url "$1")/$2" | jq -ce '.result // error("missing RPC result")'; }
validators() { rpc val1 "validators?height=$1" | jq -ce '.validators | map({address,pub_key,voting_power})'; }
header() {
  rpc "$1" "block?height=$2" | jq -ce --arg h "$2" '.block_meta.block_id.hash as $id | .block.header | select(.height==$h) |
    [.consensus_hash,.app_hash,.validators_hash,.next_validators_hash,$id] | select(all(.[]; type=="string" and length>0))'
}
check_types() {
  local h="$1" expected="$2" urls mirror
  urls="$(rpc val1 "consensus_params?height=$h" | jq -ce --arg h "$h" 'select(.block_height==$h).consensus_params.Validator.PubKeyTypeURLs')"
  [[ "$urls" == "$expected" ]] || die "params at $h: $urls, expected $expected"
  mirror="$(docker run --rm --network "$(docker_network_name)" --entrypoint /usr/bin/gnokey "$GNOKEY_IMAGE" query vm/qeval --data 'gno.land/r/sys/params.GetValsetPubKeyTypes()' --remote val1:26657)"
  log "height=$h consensus types=$urls qeval=$mirror"
  [[ "$(grep -oE '/tm\.PubKey[[:alnum:]]+' <<<"$mirror" | jq -Rsc 'split("\n")[:-1]')" == "$expected" ]] || die "unexpected realm mirror"
}
receipt_height() {
  awk '/^HEIGHT:/ && $2 ~ /^[1-9][0-9]*$/ {print $2; found=1} END {exit !found}' "$1"
}
submit() {
  local name="$1" gas="${2:-}" node="${3:-val1}"
  if [[ -z "$gas" ]]; then gas="$(estimate_run_gas val1 "$dir/$name.gno" 200000000)"; fi
  run_script "$node" "$dir/$name.gno" "$((gas + gas/5))" skip >"$dir/$name.receipt" 2>&1 || { cat "$dir/$name.receipt" >&2; return 1; }
  log "$name committed at $(receipt_height "$dir/$name.receipt")"
}
expect_failure() {
  local name="$1" reason="$2"
  if run_script val1 "$dir/$name.gno" 200000000 skip >"$dir/$name.failed" 2>&1; then die "$name unexpectedly succeeded"; fi
  grep -F -m1 "$reason" "$dir/$name.failed" || { cat "$dir/$name.failed" >&2; die "missing $reason"; }
  receipt_height "$dir/$name.failed" >/dev/null || die "missing committed failure receipt"
}
genesis="$(validators 1)"
jq -e --arg ed "$ed" 'length==3 and all(.[]; .pub_key["@type"]==$ed)' <<<"$genesis" >/dev/null
log "genesis=$genesis val4=$addr pubkey=$pubkey"
cat >"$dir/register.gno" <<GNO
package main
import "gno.land/r/gnops/valopers"
func main(cur realm) {
  valopers.Register(cross(cur), "val4", "secp256k1 validator", "cloud", address("$TX_ADDRESS"), "$pubkey")
}
GNO
expect_failure register "consensus pubkey type is not allowed for validators"

cat >"$dir/member.gno" <<GNO
package main
import "gno.land/r/gov/dao/memberstore/v0"
func main(cur realm) {
  if err := memberstore.Get(0, cur).SetMember(memberstore.T1, address("$TX_ADDRESS"), memberstore.NewMember(0)); err != nil {
    panic(err.Error())
  }
}
GNO
submit member
proposal() {
  local name="$1" pkg="$2" request="$3"
  cat >"$dir/$name.gno" <<GNO
package main
import (
  "gno.land/r/gov/dao"
  factory "$pkg"
)
func main(cur realm) {
  r := $request
  pid := dao.MustCreateProposal(cross(cur), r)
  dao.MustVoteOnProposal(cross(cur), dao.NewVoteRequest(dao.YesVote, pid))
  if !dao.ExecuteProposal(cross(cur), pid) { panic("proposal was denied") }
}
GNO
}
proposal expand gno.land/r/sys/params "factory.NewSetValidatorPubKeyTypesRequest(cross(cur), []string{\"$ed\",\"$secp\"})"
proposal contract gno.land/r/sys/params "factory.NewSetValidatorPubKeyTypesRequest(cross(cur), []string{\"$ed\"})"
for name in add remove; do
  power="${NODE_POWER[val4]}"
  if [[ "$name" == remove ]]; then power=0; fi
  proposal "$name" gno.land/r/sys/validators/v0 "factory.NewValidatorProposalRequest(cross(cur), []factory.ValoperChange{factory.NewValoperChange(address(\"$TX_ADDRESS\"), $power)}, \"$name val4\", \"secp256k1 signing test\")"
done

# The member transaction gets one proof block. If val2 would propose next,
# advance past its turn before taking it offline.
proof=$(( $(receipt_height "$dir/member.receipt") + 1 ))
wait_for_height val1 "$proof"
while [[ "$(rpc val1 dump_consensus_state | jq -er '.round_state.validators.proposer.address')" == "${NODE_ADDRESS[val2]}" ]]; do
  send_coins val1 "$TX_ADDRESS" 1ugnot >"$dir/advance.receipt" 2>&1
  proof=$(( $(receipt_height "$dir/advance.receipt") + 1 ))
  wait_for_height val1 "$proof"
done
before="$(node_height val2)"
stop_validator val2
id2="$(compose ps -aq val2)"
[[ "$(docker inspect -f '{{.State.ExitCode}}' "$id2")" == 0 ]] || die "val2 did not stop cleanly"
# Keep the clean preactivation state to replay on master after the branch assertions.
if "$have_master"; then
  docker run --rm -v "$SCENARIO_DIR:/work" --entrypoint cp "$IMAGE_NAME" -a /work/nodes/val2 /work/master-replay
fi
id3="$(container_id_for_node val3)"
gas="$(estimate_run_gas val1 "$dir/expand.gno" 200000000)"
signer_drop val1 precommit
submit expand "$gas" val4 &
submit_pid=$!
member_height="$(receipt_height "$dir/member.receipt")"
proposed=''
deadline=$((SECONDS+120))
while (( SECONDS < deadline )) && kill -0 "$submit_pid" 2>/dev/null; do
  if proposed="$(rpc val3 dump_consensus_state | jq -er --argjson prev "$member_height" '
    .round_state.proposal_block | select((.header.height|tonumber?) > $prev and (.data.txs|length)==1) | .header.height')"; then
    docker kill "$id3" >/dev/null
    break
  fi
  sleep 0.1
done
signer_clear val1 precommit
[[ -n "$proposed" ]] || die "val3 did not observe the activation proposal"
# tm2 does not retry a refused precommit. Replay val1's WAL with the rule cleared.
stop_validator val1
start_validator val1
wait "$submit_pid"
h="$(receipt_height "$dir/expand.receipt")"
[[ "$proposed" == "$h" ]] || die "val3 did not observe activation proposal H=$h before SIGKILL"
[[ "$(docker inspect -f '{{.State.ExitCode}}' "$id3")" == 137 ]] || die "val3 did not exit via SIGKILL"
log "val2 pre-stop height=$before val3 SIGKILL activation H=$h"
wait_for_height val1 "$((h+3))"
start_validator val3
start_validator val2
target="$(node_height val1)"
for node in val2 val3 val4; do wait_for_height "$node" "$target"; done
for ((i=h;i<=h+2;i++)); do
  hashes="$(header val1 "$i")"
  for node in val2 val3 val4; do
    actual="$(header "$node" "$i")"
    [[ "$actual" == "$hashes" ]] || die "$node height $i $actual differs from val1 $hashes"
  done
  log "val1..val4 height=$i consensus/app/validators/next/block=$hashes"
done
initial_hash="$(header val1 "$h" | jq -r '.[0]')"
expanded_hash="$(header val1 "$((h+1))" | jq -r '.[0]')"
[[ "$expanded_hash" != "$initial_hash" ]] || die "consensus hash unchanged at activation"
both="$(jq -cn --arg ed "$ed" --arg secp "$secp" '[$ed,$secp]')"
check_types "$((h+1))" "$both"

submit register
submit add
added="$(receipt_height "$dir/add.receipt")"
first=$((added+2))
wait_for_height val1 "$((first+5))"
validators "$((first-1))" | jq -e --arg addr "$addr" 'all(.[];.address!=$addr)' >/dev/null
validators "$first" | jq -ce --arg addr "$addr" --arg secp "$secp" '.[] | select(.address==$addr and .pub_key["@type"]==$secp and .voting_power=="8")'
for ((i=first;i<=first+4;i++)); do
  sig="$(rpc val1 "commit?height=$i" | jq -er --arg addr "$addr" --arg h "$i" '
    .signed_header.commit | .block_id as $id | .precommits[] |
    select(.validator_address==$addr and .block_id==$id and .height==$h and (.signature|length)>0) | .signature')"
  log "val4 precommit height=$i signature=$sig"
done
expect_failure contract "excludes live validator"
check_types "$(node_height val1)" "$both"
submit remove
removed="$(receipt_height "$dir/remove.receipt")"
wait_for_height val1 "$((removed+2))"
validators "$((removed+2))" | jq -e --arg addr "$addr" 'length==3 and all(.[];.address!=$addr)' >/dev/null
submit contract
c="$(receipt_height "$dir/contract.receipt")"
wait_for_height val1 "$((c+1))"
[[ "$(header val1 "$c" | jq -r '.[0]')" == "$expanded_hash" ]] || die "wrong pre-contraction hash"
[[ "$(header val1 "$((c+1))" | jq -r '.[0]')" == "$initial_hash" ]] || die "contraction did not restore initial hash"
check_types "$((c+1))" "$(jq -cn --arg ed "$ed" '[$ed]')"

if ! "$have_master"; then
  log "Skipping step 7: master image $MASTER_IMAGE is absent"
  print_cluster_status
  exit 0
fi
stop_validator val2
# Keep the signing watermark current even when the old process replays older blocks.
docker run --rm -v "$SCENARIO_DIR:/work" --entrypoint cp "$IMAGE_NAME" /work/nodes/val2/secrets/priv_validator_state.json /work/master-replay/secrets/
# tm2 records the invalid DeliverTx reason at debug level before it panics at H+1.
override="$SCENARIO_DIR/master.yml"
cat >"$override" <<YAML
services:
  val2:
    image: "$MASTER_IMAGE"
    volumes:
      - "$SCENARIO_DIR/master-replay:/data"
YAML
LOG_LEVEL=debug write_compose_file
compose -f "$override" up -d --no-deps val2
master_id="$(compose ps -aq val2)"
master_log="$SCENARIO_DIR/master.log"
for ((i=0;i<120;i++)); do
  [[ "$(docker inspect -f '{{.State.Running}}' "$master_id")" == true ]] || break
  sleep 1
done
state="$(docker inspect -f '{{.State.Status}} {{.State.ExitCode}}' "$master_id")"
docker logs "$master_id" >"$master_log" 2>&1
compose stop val2
write_compose_file
start_validator val2
wait_for_height val2 "$(node_height val1)"
[[ "$state" =~ ^exited\ [1-9][0-9]*$ ]] || die "master did not exit with an error ($state)"
grep -m1 -E 'unknown node param key.*validator_pubkey_types' "$master_log" || die "missing master DeliverTx diagnostic in $master_log"
grep -m1 -F "panic: Failed to process committed block ($((h+1)):" "$master_log" | grep -F 'wrong Block.Header.AppHash' || die "missing H+1 AppHash panic"
log "master $state; branch val2 restored"
assert_chain_advances val1 120 2
print_cluster_status
