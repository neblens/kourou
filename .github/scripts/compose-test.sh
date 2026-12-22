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
disable() { env -i HOME="$HOME" PATH=/usr/bin:/bin "$work/bin/kouadm" compose bao disable "$dir" </dev/null >"$work/disable.log" 2>&1; }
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

echo "== An install serving a build and a subscription, whose setup is cut off as OpenBao prints its keys, goes on unencrypted"
serve_a_model serving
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

echo "== After docker compose down, which locks OpenBao, only the unseal key is asked for"
project down
up_answering "$unseal_key" "paste its unseal key" "paste the OpenBao root token"
answers

echo "== After kouadm compose down, OpenBao is still unlocked, a scheduled task renews the tokens, and up asks nothing"
kouadm compose down "$dir"
stopped
bao status >/dev/null || fail "OpenBao is locked or stopped"
api_ttl=$(ttl API) devices_ttl=$(ttl DEVICES) backup_ttl=$(ttl BACKUP)
renew_from_cron
(($(ttl API) > api_ttl && $(ttl DEVICES) > devices_ttl && $(ttl BACKUP) > backup_ttl)) || fail "a token was not renewed"
up_without_terminal
answers

echo "== When a release needs new rights on the master key, only the root token is asked for"
project exec -T postgres psql -U kourou -d kourou -c "DELETE FROM admin.schema_migrations WHERE name = 'key_service_grants'"
up_answering "$root_token" "paste the OpenBao root token" "paste its unseal key"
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
grep -q "rewrapped: 1 build keys, 1 subscription secrets" "$work/rotate.log" || fail "rotate did not rewrap 1 build key and 1 subscription secret"
[[ -s $dir/kourou-openbao.snap ]] || fail "rotate left no copy of OpenBao"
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

echo "== A refused token is named and the others are still renewed"
bao token revoke "$(token DEVICES)"
renew_refused "DEVICES_MASTER_KEY_TOKEN expired or was revoked"
for name in API BACKUP; do grep -q "${name}_MASTER_KEY_TOKEN renewed" "$work/renew.log" || fail "the $name token was not renewed"; done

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

echo "== Once it is deleted, Kourou runs without OpenBao, even a locked one, and stores new builds in plaintext"
kourou builds delete "$model" "$version" "$new"
kourou subscriptions delete "$(kourou --json subscriptions list | jq -r '.[0].id')"
bao operator seal
disable || fail "disable failed: $(cat "$work/disable.log")"
grep -q "its volume is kept" "$work/disable.log" || fail "disable did not say the volume is kept"
! grep -q "_MASTER_KEY_" "$dir/.env" || fail "disable left a master key setting in .env"
answers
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
