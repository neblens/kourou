#!/usr/bin/env bash
set -euo pipefail

tag=$1
work=$(mktemp -d)
dir=$work/kourou
project() { docker compose --project-directory "$dir" "$@"; }
service=openbao
bao() { project exec -T -e BAO_TOKEN="${root_token:-}" "$service" bao "$@"; }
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
configure() { script -qefc "kouadm compose bao configure '$dir'" "$work/configure.log"; }
saved() { sed -n "s/^$1: //p" "$work/configure.log" | tr -d '\r'; }
configure_cut_off() {
	! printf 'not the unseal key\n' | configure || fail "configure went on without the unseal key"
	unseal_key=$(saved "Unseal Key 1") root_token=$(saved "Initial Root Token")
	[[ -n $unseal_key && -n $root_token ]] || fail "configure did not print the keys"
}
once_asked() {
	retry grep -q "$2" "$work/$1.log" 2>/dev/null
	printf '%s\n' "$3"
}
configure_answering() {
	: >"$work/configure.log"
	{
		[[ ${1:-} != unseal ]] || once_asked configure "paste its unseal key" "$unseal_key"
		once_asked configure "Paste the OpenBao root token" "$root_token"
	} | configure
	grep -q "stores every new build encrypted" "$work/configure.log" || fail "configure did not finish"
}
backup_from_cron() { sudo env -i HOME=/root PATH=/usr/bin:/bin "$work/bin/kouadm" compose backup --yes "$dir" "$work/$1.tar" </dev/null 2>&1; }
backup_refused() {
	! backup_from_cron refused >"$work/backup.log" || fail "backup succeeded, want: $1"
	grep -q "$1" "$work/backup.log" || fail "backup did not say: $1, but: $(cat "$work/backup.log")"
	[[ ! -e $work/refused.tar ]] || fail "a refused backup left an archive"
}
destroy_install() {
	project down -v
	sudo rm -rf "$dir"
}
restore() { script -qefc "sudo '$work/bin/kouadm' compose restore '$dir' '$work/$1.tar'" "$work/restore.log"; }
restore_answering() {
	: >"$work/restore.log"
	once_asked restore "paste its unseal key" "$unseal_key" | restore "$1"
}
master_key_at() { [[ $(bao read -field=latest_version transit/keys/kourou) == "$1" ]] || fail "the master key is missing, was replaced or is not at version $1"; }
rotate() {
	: >"$work/rotate.log"
	once_asked rotate "Paste the OpenBao root token" "$root_token" | script -qefc "kouadm compose bao rotate '$dir'" "$work/rotate.log"
}
rotate_answering() {
	rotate
	grep -q "rewrapped: $1 build keys, $2 subscription secrets" "$work/rotate.log" || fail "rotate did not rewrap $1 build keys and $2 subscription secrets"
	[[ -s $dir/kourou-openbao.snap ]] || fail "rotate left no copy of OpenBao"
}
disable() { env -i HOME="$HOME" PATH=/usr/bin:/bin "$work/bin/kouadm" compose bao disable "$dir" </dev/null >"$work/disable.log" 2>&1; }
disabled() {
	disable || fail "disable failed: $(cat "$work/disable.log")"
	grep -q "$1" "$work/disable.log" || fail "disable did not say: $1"
	! grep -q "_MASTER_KEY_" "$dir/.env" || fail "disable left a master key setting in .env"
	answers
}
stored_files() { sudo find "$dir/storage" -type f -exec sha256sum {} + | sort; }
running_since() { docker inspect -f '{{.Id}} {{.State.StartedAt}}' $(project ps -q api devices); }
build_link() { kourou --json builds link "$model" "$version" "$1" | jq -r .url; }
upload() { kourou --json builds upload "$model" "$version" onnxruntime "$1" --quantization "$2" | jq -r .id; }
downloads() { curl -fsS "$(build_link "$1")" | cmp - "$2" || fail "build $1 does not download identical to $2"; }
in_storage() { sudo grep -rqF "$1" "$dir/storage"; }
no_leak() {
	docker inspect $(docker ps -aq) >"$work/containers.json"
	project logs >"$work/containers.log" 2>&1
	local leaks
	leaks=$(sudo grep -rlsF -e "$unseal_key" -e "$root_token" "$dir" "$work/containers.json" "$work/containers.log" "$work"/*.tar || true)
	[[ -z $leaks ]] || fail "a secret of OpenBao is in $leaks"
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
go build -o "$work/bin/" ./cli/kouadm ./cli/kourou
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

echo "== Without the policy of the rewrap, the master key is not rotated"
rewrap_policy=$(bao policy read kourou-rewrap)
bao policy delete kourou-rewrap
! rotate || fail "rotate went on without the policy of the rewrap"
master_key_at 1
bao policy write kourou-rewrap - <<<"$rewrap_policy"

echo "== Rotating the master key of an OpenBao set up with the guide needs no backup token"
rotate_answering 0 0
master_key_at 2
answers

echo "== Backing up asks for the token the guide creates, then a destroyed install comes back with its unseal key alone"
backup_refused "BACKUP_MASTER_KEY_TOKEN is not set: follow the guide"
answers
bao policy write kourou-backup - <<<'path "sys/storage/raft/snapshot" { capabilities = ["read"] }'
echo "BACKUP_MASTER_KEY_TOKEN=$(bao token create -orphan -policy=kourou-backup -period=768h -field=token)" >>"$dir/.env"
backup_from_cron by-hand
destroy_install
restore_answering by-hand
answers
master_key_at 2

echo "== A refused token is named and the other one is still renewed"
bao token revoke "$(token API)"
renew_refused "API_MASTER_KEY_TOKEN expired or was revoked"
grep -q "DEVICES_MASTER_KEY_TOKEN renewed" "$work/renew.log" || fail "the devices token was not renewed"

echo "== Neither the unseal key nor the root token stays on the host"
no_leak

echo "== kouadm compose bao configure leaves an install set up with the guide alone"
cp "$dir/.env" "$work/env"
! configure </dev/null || fail "configure accepted an OpenBao it did not set up"
grep -q "already runs its own OpenBao in the openbao service" "$work/configure.log" || fail "configure did not say why it refused"
cmp "$work/env" "$dir/.env" || fail "configure changed .env"

echo "== Turning encryption off works with a revoked token, and names the OpenBao the operator set up"
disabled "remove the openbao service from your Compose file"
bao status >/dev/null || fail "disable stopped an OpenBao it did not set up"

echo "== An install serving a build and a subscription, whose setup is cut off as OpenBao prints its keys, goes on unencrypted"
project down -v
service=bao dir=$work/serving
export KOUADM_HOME=$work/home KOUROU_HOME=$work/kourou-home
kouadm compose init "$dir" --ca "$work/ca" --operator serving --version "$tag"
sudo chown -R 65532:65532 "$dir/secrets" "$dir/storage"
up_without_terminal
(cd "$dir" && kouadm operators link serving)
retry kouadm --profile serving organizations list >/dev/null
org=$(kouadm --json --profile serving organizations list | jq -r '.[] | select(.name == "default").id')
kouadm --json --profile serving service-accounts create "$org" ci | jq -r .key | kourou profiles add ci http://localhost:3100
kourou profiles use ci
model=$(kourou --json models create ci --build onnxruntime:fp32,int8 | jq -r .id)
version=$(kourou --json versions create "$model" 1.0.0 | jq -r .id)
echo "a build stored before encryption" >"$work/old.onnx"
echo "a build stored after encryption" >"$work/new.onnx"
old=$(upload "$work/old.onnx" fp32)
kourou subscriptions create https://subscriber.invalid/events
configure_cut_off
answers
downloads "$old" "$work/old.onnx"

echo "== Rerun, configure finishes with one master key, and only new builds are unreadable in storage"
configure_answering unseal
grep -q "subscription secrets encrypted: 1" "$work/configure.log" || fail "the subscription secret was not encrypted"
answers
master_key_at 1
new=$(upload "$work/new.onnx" int8)
downloads "$old" "$work/old.onnx"
downloads "$new" "$work/new.onnx"
in_storage "$(cat "$work/old.onnx")" || fail "the old build is not where this test looks for builds"
! in_storage "$(cat "$work/new.onnx")" || fail "the new build is readable in storage"
no_leak

echo "== Run again on a finished setup, configure asks nothing, and the tokens renew"
configure </dev/null
! grep -q "paste its unseal key\|Paste the OpenBao root token" "$work/configure.log" || fail "configure asked for a secret"
master_key_at 1
renew_from_cron

echo "== With OpenBao locked, a backup is refused before Kourou stops"
bao operator seal
backup_refused "run kouadm compose up"
answers
bao operator unseal "$unseal_key" >/dev/null

echo "== Rotating the master key rewraps what is stored, without rewriting a file or restarting Kourou"
files=$(stored_files) since=$(running_since)
rotate_answering 1 1
master_key_at 2
[[ $(stored_files) == "$files" ]] || fail "rotate changed the storage"
[[ $(running_since) == "$since" ]] || fail "rotate restarted Kourou"
still_old=$(project exec -T postgres psql -U kourou -d kourou -Atc "SELECT (SELECT count(*) FROM api.builds WHERE data_key LIKE 'vault:v1:%') + (SELECT count(*) FROM api.subscriptions WHERE wrapped_secret LIKE 'vault:v1:%')")
[[ $still_old == 0 ]] || fail "$still_old values stay under the old version of the master key"
downloads "$old" "$work/old.onnx"
downloads "$new" "$work/new.onnx"
no_leak

echo "== Backed up by a scheduled task after the rotation and destroyed, the install comes back with its unseal key alone"
backup_from_cron serving
destroy_install
restore_answering serving
! grep -q "root token" "$work/restore.log" || fail "restore spoke of the root token"
answers
master_key_at 2
downloads "$old" "$work/old.onnx"
downloads "$new" "$work/new.onnx"
! sudo test -e "$dir/kourou-openbao.snap" || fail "restore left the copy of OpenBao in the folder"
renew_from_cron
no_leak

echo "== Restoring over another OpenBao is refused, and an archive with an expired token says how to finish"
expired=$(bao token create -orphan -policy=kourou-devices -period=1s -field=token)
sed -i "s/^DEVICES_MASTER_KEY_TOKEN=.*/DEVICES_MASTER_KEY_TOKEN=$expired/" "$dir/.env"
backup_from_cron expired
project down
docker volume rm kourou_postgres
sudo rm -rf "$dir"
! restore expired </dev/null || fail "restore replaced an OpenBao"
grep -q "already holds an OpenBao" "$work/restore.log" || fail "restore did not say why it refused"
[[ ! -e $dir ]] || fail "a refused restore left its folder"
docker volume rm kourou_bao
! restore_answering expired || fail "restore started an install whose token expired"
grep -q "restored, but Kourou is not started" "$work/restore.log" || fail "restore did not say Kourou is stopped"
grep -q "DEVICES_MASTER_KEY_TOKEN expired or was revoked" "$work/restore.log" || fail "restore did not name the expired token"
! curl -fsS http://localhost:3100/healthz 2>/dev/null || fail "Kourou runs with an expired token"
configure_answering
answers
master_key_at 2
downloads "$new" "$work/new.onnx"

echo "== With encrypted data stored, turning encryption off is refused, counts it and changes nothing"
cp "$dir/.env" "$work/env"
files=$(stored_files) since=$(running_since)
! disable || fail "disable went on with encrypted data stored"
grep -q "default ($org): builds: 1, uploads in progress: 0, subscriptions: 1" "$work/disable.log" || fail "disable did not count what is encrypted: $(cat "$work/disable.log")"
! DEVICES_MASTER_KEY_NAME=kourou kouadm compose bao disable "$dir" 2>"$work/disable.log" || fail "disable went on with a master key setting outside .env"
grep -q "gets DEVICES_MASTER_KEY_NAME from outside .env" "$work/disable.log" || fail "disable did not name the setting outside .env: $(cat "$work/disable.log")"
cmp "$work/env" "$dir/.env" || fail "a refused disable changed .env"
[[ $(stored_files) == "$files" && $(running_since) == "$since" ]] || fail "a refused disable changed the storage or restarted Kourou"

echo "== Once it is deleted, Kourou runs without OpenBao and stores new builds in plaintext"
kourou builds delete "$model" "$version" "$new"
kourou subscriptions delete "$(kourou --json subscriptions list | jq -r '.[0].id')"
disabled "its volume is kept"
[[ -z $(docker ps -aq --filter label=com.docker.compose.project=kourou --filter label=com.docker.compose.service=bao) ]] || fail "disable left the OpenBao container"
docker volume inspect kourou_bao >/dev/null || fail "disable deleted the volume of OpenBao"
downloads "$old" "$work/old.onnx"
new=$(upload "$work/new.onnx" int8)
downloads "$new" "$work/new.onnx"
in_storage "$(cat "$work/new.onnx")" || fail "the new build is not in plaintext in storage"

echo "== Configured again, the install encrypts with the same master key"
configure_answering unseal
answers
master_key_at 2
downloads "$new" "$work/new.onnx"

echo "== With the OpenBao volume lost, configure refuses to create another master key"
project rm -sf bao
docker volume rm kourou_bao
! configure </dev/null || fail "configure replaced a lost master key"
grep -q "its volume was lost" "$work/configure.log" || fail "configure did not say the volume was lost"
sed -i '/_MASTER_KEY_TOKEN=/d' "$dir/.env"
! configure </dev/null || fail "configure replaced a lost master key once its tokens were deleted from .env"
grep -q "its volume was lost" "$work/configure.log" || fail "configure did not find in the database that a master key was used"
[[ $(project exec -T bao bao status -format=json | jq .initialized) == false ]] || fail "OpenBao was initialized again"

echo "== An install created with --with-openbao waits for configure, which sets it up and starts it"
project down -v
dir=$work/with-openbao
kouadm compose init "$dir" --ca "$work/ca" --operator with-openbao --version "$tag" --with-openbao
sudo chown -R 65532:65532 "$dir/secrets" "$dir/storage"
! up_without_terminal 2>"$work/up.log" || fail "up started an install whose OpenBao is not set up"
grep -q "run kouadm compose bao configure" "$work/up.log" || fail "up did not name configure"
configure_cut_off
configure_answering unseal
answers
master_key_at 1
