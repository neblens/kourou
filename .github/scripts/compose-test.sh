#!/usr/bin/env bash
set -euo pipefail

tag=$1
work=$(mktemp -d)
dir=$work/kourou
project() { docker compose --project-directory "$dir" "$@"; }
bao() { project exec -T -e BAO_TOKEN="${root_token:-}" bao bao "$@"; }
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
expiry() { bao token lookup -format=json "$(token "$1")" | jq -r .data.expire_time; }
declare -A expiries
note_expiries() { for name in API DEVICES ADMIN BACKUP; do expiries[$name]=$(expiry "$name"); done; }
renewed() { [[ $(expiry "$1") > ${expiries[$1]} ]]; }
never_outlives() {
	local tokens
	tokens=$(bao list -format=json auth/token/accessors | jq -r '.[]' | while read -r accessor; do bao token lookup -format=json -accessor "$accessor" </dev/null; done | jq -s --arg policy "$1" '[.[].data | select(.policies | index($policy)) | .explicit_max_ttl]')
	[[ $tokens != "[]" ]] && jq -e --argjson most "$2" 'all(. == $most)' <<<"$tokens" >/dev/null || fail "a $1 token can be renewed past $2 seconds: $tokens"
}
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
configure_in_one_run() {
	: >"$work/configure.log"
	{
		retry grep -q "paste its unseal key" "$work/configure.log"
		saved "Unseal Key 1"
		retry grep -q "Paste the OpenBao root token" "$work/configure.log"
		saved "Initial Root Token"
	} | configure
	grep -q "stores every new build encrypted" "$work/configure.log" || fail "configure did not finish"
	root_token=$(saved "Initial Root Token")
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
diagnosed_healthy_tokens() {
	rm -f "$work/diagnostic.json"
	kouadm --profile serving diagnose "$work/diagnostic.json" && jq -e '.install.master_key.healthy == true' "$work/diagnostic.json"
}
stored_files() { sudo find "$dir/storage" -type f -exec sha256sum {} + | sort; }
running_since() { docker inspect -f '{{.Id}} {{.State.StartedAt}}' $(project ps -q api devices); }
declare_location() { printf '%s\n' api-key-id api-secret devices-key-id devices-secret | script -qec "kouadm --profile serving locations create '$1' --bucket models" "$work/location.log"; }
retype_credentials() { printf '%s\n' "$2-key-id" "$2-secret" | script -qec "kouadm --profile serving locations set-credentials '$1' '$2'" "$work/location.log"; }
attached() {
	kouadm --json --profile serving locations list | jq -e --arg name "$1" 'any(.[]; .name == $name and .bucket == "models")' >/dev/null || fail "the storage location $1 is not declared"
	kouadm --json --profile serving organizations list | jq -e --arg name "$1" 'any(.[]; .name == "attached" and .storage_location == $name)' >/dev/null || fail "no organization is attached to $1"
}
sql() { project exec -T postgres psql -U kourou -d kourou -Atc "$1"; }
forget_instances_from_the_backup() {
	local running
	running=$(project ps -q | cut -c1-12 | sed "s/.*/'&'/" | paste -sd, -)
	sql "DELETE FROM admin.install_instances WHERE instance NOT IN ($running)" >/dev/null
}
locations_encrypted() {
	local encrypted
	encrypted=$(sql "SELECT count(*) FROM admin.storage_locations WHERE api_credentials IS NULL AND devices_credentials IS NULL AND api_wrapped_credentials IS NOT NULL AND devices_wrapped_credentials IS NOT NULL")
	[[ $encrypted == "$1" ]] || fail "$encrypted storage locations hold only encrypted credentials, want $1"
}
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
serve_a_model() {
	(cd "$dir" && kouadm operators link "$1")
	retry kouadm --profile "$1" organizations list >/dev/null
	org=$(kouadm --json --profile "$1" organizations list | jq -r '.[] | select(.name == "default").id')
	kouadm --json --profile "$1" service-accounts create "$org" ci | jq -r .key | kourou profiles add "$1" http://localhost:3100
	kourou profiles use "$1"
	model=$(kourou --json models create ci --build onnxruntime:fp32,int8 | jq -r .id)
	version=$(kourou --json versions create "$model" 1.0.0 | jq -r .id)
}

! docker volume inspect kourou_postgres >/dev/null 2>&1 || fail "this host already holds an install, whose database this script would delete"
go build -o "$work/bin/" ./cli/kouadm ./cli/kourou
PATH=$work/bin:$PATH
export KOUADM_HOME=$work/home KOUROU_HOME=$work/kourou-home
kouadm compose init "$dir" --ca "$work/ca" --with-ca --operator serving --version "$tag"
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

echo "== An install serving a build and a subscription, with a storage location, whose setup is cut off as OpenBao prints its keys, goes on unencrypted"
serve_a_model serving
echo "a build stored before encryption" >"$work/old.onnx"
echo "a build stored after encryption" >"$work/new.onnx"
old=$(upload "$work/old.onnx" fp32)
kourou subscriptions create https://subscriber.invalid/events
declare_location before-encryption
[[ $(sql "SELECT count(*) FROM admin.storage_locations WHERE api_credentials IS NOT NULL AND devices_credentials IS NOT NULL") == 1 ]] || fail "the storage location was not declared in plaintext"
configure_cut_off
answers
downloads "$old" "$work/old.onnx"

echo "== Rerun, configure finishes with one master key, and only new builds are unreadable in storage"
configure_answering unseal
grep -q "subscription secrets encrypted: 1" "$work/configure.log" || fail "the subscription secret was not encrypted"
locations_encrypted 1
answers
retry diagnosed_healthy_tokens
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

echo "== Set up before the admin process used the master key, an install starts asking nothing, and configure adds only what the admin process needs"
others=$(token API) others+=$(token DEVICES) others+=$(token BACKUP)
sed -i '/^ADMIN_MASTER_KEY_/d' "$dir/.env"
up_without_terminal
answers
renew_refused "ADMIN_MASTER_KEY_TOKEN is not set"
for name in API DEVICES BACKUP; do grep -q "${name}_MASTER_KEY_TOKEN renewed" "$work/renew.log" || fail "the $name token was not renewed"; done
configure_answering
answers
[[ $(token API)$(token DEVICES)$(token BACKUP) == "$others" ]] || fail "configure replaced a token that still worked"
master_key_at 1
retry declare_location after-encryption
locations_encrypted 2

echo "== After docker compose down, which locks OpenBao, only the unseal key is asked for"
project down
up_answering "$unseal_key" "paste its unseal key" "paste the OpenBao root token"
answers

echo "== After kouadm compose down, OpenBao is still unlocked, a scheduled task renews the tokens, and up asks nothing"
kouadm compose down "$dir"
stopped
bao status >/dev/null || fail "OpenBao is locked or stopped"
note_expiries
renew_from_cron
for name in API DEVICES ADMIN BACKUP; do renewed "$name" || fail "the $name token was not renewed"; done
note_expiries
up_without_terminal
answers

echo "== Once started, Kourou renews its own tokens with no scheduled task"
for name in API DEVICES ADMIN; do retry renewed "$name"; done

echo "== When a release needs new rights on the master key, only the root token is asked for"
project exec -T postgres psql -U kourou -d kourou -c "DELETE FROM admin.schema_migrations WHERE name = 'key_service_grants'"
up_answering "$root_token" "paste the OpenBao root token" "paste its unseal key"
never_outlives kourou-migrate 900
answers

echo "== With OpenBao locked, a renewal fails and a backup is refused before Kourou stops"
bao operator seal
renew_refused "run kouadm compose up"
backup_refused "run kouadm compose up"
answers
bao operator unseal "$unseal_key" >/dev/null

echo "== Without the policy of the rewrap, the master key is not rotated"
rewrap_policy=$(retry bao policy read kourou-rewrap)
bao policy delete kourou-rewrap
! rotate || fail "rotate went on without the policy of the rewrap"
master_key_at 1
bao policy write kourou-rewrap - <<<"$rewrap_policy"

echo "== Rotating the master key rewraps what is stored, without rewriting a file or restarting Kourou"
files=$(stored_files) since=$(running_since)
rotate
never_outlives kourou-rewrap 3600
grep -q "rewrapped: 1 build keys, 1 subscription secrets" "$work/rotate.log" || fail "rotate did not rewrap 1 build key and 1 subscription secret"
[[ -s $dir/kourou-openbao.snap ]] || fail "rotate left no copy of OpenBao"
master_key_at 2
[[ $(stored_files) == "$files" ]] || fail "rotate changed the storage"
[[ $(running_since) == "$since" ]] || fail "rotate restarted Kourou"
still_old=$(sql "SELECT (SELECT count(*) FROM api.builds WHERE data_key LIKE 'vault:v1:%') + (SELECT count(*) FROM api.subscriptions WHERE wrapped_secret LIKE 'vault:v1:%') + (SELECT count(*) FROM admin.storage_locations WHERE api_wrapped_credentials LIKE 'vault:v1:%' OR devices_wrapped_credentials LIKE 'vault:v1:%')")
[[ $still_old == 0 ]] || fail "$still_old values stay under the old version of the master key"
downloads "$old" "$work/old.onnx"
downloads "$new" "$work/new.onnx"
no_leak

echo "== Backed up by a scheduled task after the rotation and destroyed, the install comes back with its unseal key alone, its storage locations and the organization attached to one"
kouadm --profile serving organizations create attached --location before-encryption
backup_from_cron serving
destroy_install
restore_answering serving
! grep -q "root token" "$work/restore.log" || fail "restore spoke of the root token"
answers
retry kouadm --profile serving organizations list >/dev/null
attached before-encryption
locations_encrypted 2
master_key_at 2
downloads "$old" "$work/old.onnx"
downloads "$new" "$work/new.onnx"
! sudo test -e "$dir/kourou-openbao.snap" || fail "restore left the copy of OpenBao in the folder"
renew_from_cron
no_leak

echo "== A refused token is named and the others are still renewed"
bao token revoke "$(token DEVICES)"
renew_refused "DEVICES_MASTER_KEY_TOKEN expired or was revoked"
for name in API ADMIN BACKUP; do grep -q "${name}_MASTER_KEY_TOKEN renewed" "$work/renew.log" || fail "the $name token was not renewed"; done

echo "== Restoring over another OpenBao is refused, and an archive with a refused token says how to finish"
backup_from_cron revoked
project down
docker volume rm kourou_postgres
sudo rm -rf "$dir"
! restore revoked </dev/null || fail "restore replaced an OpenBao"
grep -q "already holds an OpenBao" "$work/restore.log" || fail "restore did not say why it refused"
[[ ! -e $dir ]] || fail "a refused restore left its folder"
docker volume rm kourou_bao
! restore_answering revoked || fail "restore started an install whose token is refused"
grep -q "restored, but Kourou is not started" "$work/restore.log" || fail "restore did not say Kourou is stopped"
grep -q "DEVICES_MASTER_KEY_TOKEN expired or was revoked" "$work/restore.log" || fail "restore did not name the refused token"
! curl -fsS http://localhost:3100/healthz 2>/dev/null || fail "Kourou runs with a refused token"
configure_answering
answers
forget_instances_from_the_backup
master_key_at 2
downloads "$new" "$work/new.onnx"

echo "== Once what is encrypted is deleted and the key pairs of the location in use are typed again, turning encryption off by hand as the guide says leaves Kourou storing new builds in plaintext"
kourou builds delete "$model" "$version" "$new"
kourou subscriptions delete "$(kourou --json subscriptions list | jq -r '.[0].id')"
retry kouadm --profile serving locations delete after-encryption
echo "VAULTWARDEN_MASTER_KEY_SECRET=mine" >>"$dir/.env"
project stop api
bao operator seal
sed -E -i -e '/^[[:space:]]*(export[[:space:]]+)?(API|DEVICES|ADMIN|MIGRATE|BACKUP)_MASTER_KEY_/d' -e '/^COMPOSE_PROFILES=openbao$/d' "$dir/.env"
grep -q "^VAULTWARDEN_MASTER_KEY_SECRET=" "$dir/.env" || fail "a setting that is not Kourou's was removed"
project up -d --no-deps devices admin
for api in api devices; do retry retype_credentials before-encryption "$api"; done
still_encrypted=$(sql "SELECT (SELECT count(*) FROM api.builds WHERE data_key IS NOT NULL), (SELECT count(*) FROM api.subscriptions WHERE wrapped_secret IS NOT NULL), (SELECT count(*) FROM admin.storage_locations WHERE api_wrapped_credentials IS NOT NULL OR devices_wrapped_credentials IS NOT NULL)")
[[ $still_encrypted == "0|0|0" ]] || fail "encrypted builds|subscriptions|storage locations left: $still_encrypted"
up_without_terminal
project --profile openbao rm -sf bao
answers
attached before-encryption
[[ -z $(docker ps -aq --filter label=com.docker.compose.project=kourou --filter label=com.docker.compose.service=bao) ]] || fail "the OpenBao container is still there"
docker volume inspect kourou_bao >/dev/null || fail "the volume of OpenBao is gone"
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

echo "== A new install goes from compose init to bao configure, and its first build is encrypted"
project down -v
dir=$work/new
kouadm compose init "$dir" --ca "$work/ca" --operator new --version "$tag"
sudo chown -R 65532:65532 "$dir/secrets" "$dir/storage"
configure_in_one_run
answers
master_key_at 1
serve_a_model new
new=$(upload "$work/new.onnx" int8)
downloads "$new" "$work/new.onnx"
[[ -n $(stored_files) ]] || fail "the first build is not where this test looks for builds"
! in_storage "$(cat "$work/new.onnx")" || fail "the first build is readable in storage"
