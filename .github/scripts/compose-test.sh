#!/usr/bin/env bash
set -euo pipefail

tag=$1
work=$(mktemp -d)
dir=$work/kourou
project() { docker compose --project-directory "$dir" "$@"; }
bao() { project exec -T -e BAO_TOKEN="${root_token:-}" openbao bao "$@"; }
fail() {
	echo "FAIL: $*" >&2
	exit 1
}
finish() {
	[[ $? == 0 ]] || project logs --tail 50 || true
	project down -v || true
}
retry() {
	for _ in {1..60}; do "$@" && return; sleep 1; done
	fail "gave up on: $*"
}

answers() { for port in 3100 3101; do curl -fsS "http://localhost:$port/healthz" || fail "port $port does not answer"; done; }
stopped() {
	for port in 3100 3101; do ! curl -fsS "http://localhost:$port/healthz" 2>/dev/null || fail "port $port still answers"; done
	! docker network inspect kourou >/dev/null 2>&1 || fail "the kourou network is still there"
}
up_without_terminal() { kouadm compose up "$dir" </dev/null; }
up_answering() {
	printf '%s\n' "$1" | script -qec "kouadm compose up '$dir'" "$work/up.log"
	grep -q "$2" "$work/up.log" || fail "up did not ask: $2"
	! grep -q "$3" "$work/up.log" || fail "up also asked: $3"
}
token() { sed -n "s/^$1_MASTER_KEY_TOKEN=//p" "$dir/.env"; }
ttl() { bao token lookup -format=json "$(token "$1")" | jq .data.ttl; }
renew_from_cron() { env -i HOME="$HOME" PATH=/usr/bin:/bin "$work/bin/kouadm" compose bao renew "$dir" </dev/null 2>&1; }
renew_refused() {
	! renew_from_cron >"$work/renew.log" || fail "renew succeeded, want: $1"
	grep -q "$1" "$work/renew.log" || fail "renew did not say: $1, but: $(cat "$work/renew.log")"
}
set_up_openbao() {
	local keys
	root_token=
	project up -d openbao
	keys=$(retry bao operator init -key-shares=1 -key-threshold=1 -format=json)
	unseal_key=$(jq -r '.unseal_keys_b64[0]' <<<"$keys")
	root_token=$(jq -r .root_token <<<"$keys")
	bao operator unseal "$unseal_key" >/dev/null
	retry bao secrets enable transit
	bao write -f transit/keys/kourou >/dev/null
	cat >>"$dir/.env" <<-ENV
	API_MASTER_KEY_TOKEN=$(bao token create -orphan -policy=kourou-api -period=768h -field=token)
	DEVICES_MASTER_KEY_TOKEN=$(bao token create -orphan -policy=kourou-devices -period=768h -field=token)
	ENV
}

! docker volume inspect kourou_postgres >/dev/null 2>&1 || fail "this host already holds an install, whose database this script would delete"
go build -o "$work/bin/kouadm" ./cli/kouadm
PATH=$work/bin:$PATH
kouadm --home "$work/home" compose init "$dir" --ca "$work/ca" --with-ca --version "$tag"
trap finish EXIT
sudo chown -R 65532:65532 "$dir/secrets" "$dir/storage"

echo "== An install without encryption starts, stops and starts again, asking nothing"
up_without_terminal
answers
[[ $(project ps --services | sort | xargs) == "admin api devices postgres" ]] || fail "unexpected services: $(project ps --services | xargs)"
kouadm compose down "$dir"
stopped
up_without_terminal
answers

echo "== An install set up with the OpenBao guide asks for the root token when rights are pending"
kouadm compose down "$dir"
cat >"$dir/openbao.hcl" <<'HCL'
api_addr     = "http://openbao:8200"
cluster_addr = "http://openbao:8201"

storage "raft" {
  path    = "/openbao/file"
  node_id = "openbao"
}

listener "tcp" {
  address     = "0.0.0.0:8200"
  tls_disable = true
}
HCL
cat >"$dir/compose.override.yaml" <<'YAML'
services:
  openbao:
    image: openbao/openbao:2.7.4
    command: server
    restart: unless-stopped
    environment:
      BAO_ADDR: http://127.0.0.1:8200
    volumes:
      - openbao:/openbao/file
      - ./openbao.hcl:/openbao/config/openbao.hcl:ro

volumes:
  openbao:
YAML
cat >>"$dir/.env" <<'ENV'
API_MASTER_KEY_DRIVER=transit
API_MASTER_KEY_URL=http://openbao:8200/v1/transit
API_MASTER_KEY_NAME=kourou
DEVICES_MASTER_KEY_DRIVER=transit
DEVICES_MASTER_KEY_URL=http://openbao:8200/v1/transit
DEVICES_MASTER_KEY_NAME=kourou
ENV
set_up_openbao
up_answering "$root_token" "paste the OpenBao root token" "paste its unseal key"
answers

echo "== After docker compose down, which locks OpenBao, only the unseal key is asked for"
project down
up_answering "$unseal_key" "paste its unseal key" "paste the OpenBao root token"
answers

echo "== After kouadm compose down, OpenBao is still unlocked and a scheduled task renews both tokens"
kouadm compose down "$dir"
stopped
bao status >/dev/null || fail "OpenBao is locked or stopped"
api_ttl=$(ttl API) devices_ttl=$(ttl DEVICES)
renew_from_cron
(($(ttl API) > api_ttl && $(ttl DEVICES) > devices_ttl)) || fail "a token was not renewed"

echo "== Renewing with OpenBao locked says to run kouadm compose up"
bao operator seal
renew_refused "run kouadm compose up"
bao operator unseal "$unseal_key" >/dev/null

echo "== With OpenBao unlocked, up asks nothing"
up_without_terminal
answers

echo "== A refused token is named and the other one is still renewed"
bao token revoke "$(token API)"
renew_refused "API_MASTER_KEY_TOKEN expired or was revoked"
grep -q "DEVICES_MASTER_KEY_TOKEN renewed" "$work/renew.log" || fail "the devices token was not renewed"

echo "== Neither the unseal key nor the root token stays on the host"
docker inspect $(docker ps -aq) >"$work/containers.json"
leaks=$(sudo grep -rlF -e "$unseal_key" -e "$root_token" "$dir" "$work/containers.json" || true)
[[ -z $leaks ]] || fail "a secret of OpenBao is in $leaks"

echo "== An install created with --with-openbao starts once OpenBao is set up"
project down -v
by_hand=$dir dir=$work/with-openbao
kouadm --home "$work/home" compose init "$dir" --ca "$work/ca" --operator with-openbao --version "$tag" --with-openbao
for file in openbao.hcl compose.override.yaml; do cmp "$by_hand/$file" "$dir/$file" || fail "$file differs from the guide's"; done
sudo chown -R 65532:65532 "$dir/secrets" "$dir/storage"
set_up_openbao
up_answering "$root_token" "paste the OpenBao root token" "paste its unseal key"
answers
