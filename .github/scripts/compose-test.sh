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
	docker rm -f remote-openbao >/dev/null 2>&1 || true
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
once_asked() {
	retry grep -q "$2" "$work/$1.log" 2>/dev/null
	printf '%s\n' "$3"
}
up_without_terminal() { kouadm compose up "$dir" </dev/null 2>&1 | tee "$work/up.log"; }
up() { script -qefc "kouadm compose up '$dir'" "$work/up.log"; }
up_answering() {
	local unseal=0 root=0 key
	: >"$work/up.log"
	for key in "$@"; do
		case $key in
		unseal) unseal=1 ;;
		root) root=1 ;;
		esac
	done
	{
		[[ $unseal == 0 ]] || once_asked up "paste its unseal key" "$unseal_key"
		[[ $root == 0 ]] || once_asked up "aste the OpenBao root token" "$root_token"
	} | up
	[[ $(grep -c "paste its unseal key" "$work/up.log") == "$unseal" ]] || fail "up asked for the unseal key another number of times than $unseal"
	[[ $(grep -o "aste the OpenBao root token" "$work/up.log" | wc -l) == "$root" ]] || fail "up asked for the root token another number of times than $root"
}
saved() { sed -n "s/^$1: //p" "$work/up.log" | tr -d '\r'; }
up_cut_off() {
	! printf 'not the unseal key\n' | up || fail "up went on without the unseal key"
	unseal_key=$(saved "Unseal Key 1") root_token=$(saved "Initial Root Token")
	[[ -n $unseal_key && -n $root_token ]] || fail "up did not print the keys"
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
running_since() { docker inspect -f '{{.Id}} {{.State.StartedAt}}' $(project ps -q "$@"); }
declare_location() { printf '%s\n' api-key-id api-secret devices-key-id devices-secret | script -qec "kouadm --profile serving locations create '$1' --bucket models" "$work/location.log"; }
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
	retry kouadm --profile "$1" organizations list >/dev/null
	org=$(kouadm --json --profile "$1" organizations list | jq -r '.[] | select(.name == "default").id')
	kouadm --json --profile "$1" service-accounts create "$org" ci | jq -r .key | kourou profiles add "$1" http://localhost:3100
	kourou profiles use "$1"
	model=$(kourou --json models create ci --build onnxruntime:fp32,int8 | jq -r .id)
	version=$(kourou --json versions create "$model" 1.0.0 | jq -r .id)
}

for volume in kourou_postgres kourou_bao; do
	! docker volume inspect "$volume" >/dev/null 2>&1 || fail "this host already holds the $volume volume of an install, which this script would delete"
done
go build -o "$work/bin/" ./cli/kouadm ./cli/kourou
first=v0.1.1
mkdir "$work/$first"
for cli in kouadm kourou; do
	curl -fsSL --retry 3 "https://github.com/neblens/kourou/releases/download/$first/${cli}_${first}_linux_$(go env GOARCH).tar.gz" | tar -xz -C "$work/$first" "$cli"
done
export KOUADM_HOME=$work/home KOUROU_HOME=$work/kourou-home
new_path=$work/bin:$PATH
PATH=$work/$first:$PATH

echo "== An install of $first serves a build and a subscription, stored in plaintext, and is backed up"
kouadm compose init "$dir" --ca "$work/ca" --with-ca --operator serving
trap finish EXIT
sudo chown -R 65532:65532 "$dir/secrets" "$dir/storage"
project up -d
retry curl -fsS http://localhost:3100/healthz
retry curl -fsS http://localhost:3101/healthz
(cd "$dir" && kouadm operators link serving)
serve_a_model serving
echo "a build stored before encryption" >"$work/old.onnx"
echo "a build stored after encryption" >"$work/new.onnx"
old=$(upload "$work/old.onnx" fp32)
kourou subscriptions create https://subscriber.invalid/events
sudo "$work/$first/kouadm" compose backup --yes "$dir" "$work/$first.tar" </dev/null
PATH=$new_path

echo "== Its archive starts as archived, asking nothing and creating no OpenBao, and a new backup warns that it holds secrets in plaintext"
destroy_install
restore "$first" </dev/null
answers
[[ $(project ps --services | sort | xargs) == "admin api devices postgres" ]] || fail "unexpected services: $(project ps --services | xargs)"
grep -q "^KOUROU_VERSION=$first$" "$dir/.env" || fail "restore changed the release of the install"
downloads "$old" "$work/old.onnx"
backup_from_cron before-openbao >"$work/backup.log" || fail "a backup before OpenBao is set up failed: $(cat "$work/backup.log")"
grep -q "in plaintext" "$work/backup.log" || fail "backup did not warn that the archive holds secrets in plaintext"

echo "== Before its update, up refuses, names the update and leaves it running"
! up_without_terminal || fail "up started an install without a key service"
grep -q "run kouadm compose update" "$work/up.log" || fail "up did not name the update"
answers

echo "== Updated in place, up needs a terminal, and cut off as OpenBao shows its keys, it creates no master key"
kouadm compose update "$dir" --version "$tag" | tee "$work/update.log"
grep -q "sets OpenBao up" "$work/update.log" || fail "update did not say that the next up sets OpenBao up"
kouadm compose down "$dir"
! up_without_terminal || fail "up set OpenBao up without a terminal"
! grep -q "MASTER_KEY" "$dir/.env" || fail "a refused up changed .env"
up_cut_off
! grep -q "MASTER_KEY" "$dir/.env" || fail "up wrote the tokens of an OpenBao it did not finish to set up"

echo "== Rerun, up finishes with one master key, and only new builds are unreadable in storage"
up_answering unseal root
grep -q "stores every new build encrypted" "$work/up.log" || fail "up did not say that OpenBao is set up"
grep -q "subscription secrets encrypted: 1" "$work/up.log" || fail "the subscription secret was not encrypted"
answers
retry declare_location models
locations_encrypted 1
retry diagnosed_healthy_tokens
master_key_at 1
new=$(upload "$work/new.onnx" int8)
downloads "$old" "$work/old.onnx"
downloads "$new" "$work/new.onnx"
in_storage "$(cat "$work/old.onnx")" || fail "the old build is not where this test looks for builds"
! in_storage "$(cat "$work/new.onnx")" || fail "the new build is readable in storage"
no_leak

echo "== Run again on a finished setup, up asks nothing and needs no terminal"
up_without_terminal
answers
master_key_at 1

echo "== With two tokens revoked, up asks for the root token once and replaces only those"
others=$(token API) others+=$(token ADMIN)
revoked=$(token DEVICES)
for name in DEVICES BACKUP; do bao token revoke "$(token "$name")"; done
up_answering root
answers
[[ $(token API)$(token ADMIN) == "$others" && $(token DEVICES) != "$revoked" ]] || fail "up did not replace the revoked tokens alone"
master_key_at 1

echo "== After docker compose down, which locks OpenBao, only the unseal key is asked for"
project down
up_answering unseal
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

echo "== Without a terminal, compose restart applies a changed setting and changed link keys while OpenBao keeps running"
old_link=$(build_link "$old") bao_since=$(running_since bao)
sed -i 's|^DEVICES_URL=.*|DEVICES_URL=http://127.0.0.1:3101|' "$dir/.env"
kouadm compose init "$work/other" --ca "$work/ca" --operator other --version "$tag" >/dev/null
for key in link-signing.key link-signing.pub; do sudo cp "$work/other/secrets/$key" "$dir/secrets/$key"; done
kouadm compose restart "$dir" </dev/null
answers
[[ $(running_since bao) == "$bao_since" ]] || fail "restart restarted OpenBao"
[[ $(build_link "$old") == http://127.0.0.1:3101/* ]] || fail "restart did not apply the changed setting"
! curl -fsS -o /dev/null "$old_link" 2>/dev/null || fail "restart did not apply the changed link keys"
downloads "$old" "$work/old.onnx"

echo "== With OpenBao locked, compose restart given a wrong key leaves Kourou running"
since=$(running_since api devices)
bao operator seal
! printf 'not the unseal key\n' | script -qefc "kouadm compose restart '$dir'" "$work/restart.log" || fail "restart went on without the unseal key"
[[ $(running_since api devices) == "$since" ]] || fail "restart stopped Kourou before OpenBao was unlocked"
bao operator unseal "$unseal_key" >/dev/null

echo "== When a release needs new rights on the master key, only the root token is asked for"
project exec -T postgres psql -U kourou -d kourou -c "DELETE FROM admin.schema_migrations WHERE name = 'key_service_grants'"
up_answering root
never_outlives kourou-migrate 900
answers

echo "== With OpenBao locked, a renewal fails, a backup is refused before Kourou stops, and an operator still withdraws a service account, even after the admin process restarts"
leaked=$(kouadm --json --profile serving service-accounts create "$org" leaked | jq -r .id)
bao operator seal
renew_refused "run kouadm compose up"
backup_refused "run kouadm compose up"
answers
project restart admin
retry kouadm --profile serving organizations list >/dev/null
kouadm --profile serving service-accounts withdraw "$org" "$leaked"
bao operator unseal "$unseal_key" >/dev/null

echo "== Without the policy of the rewrap, the master key is not rotated"
rewrap_policy=$(retry bao policy read kourou-rewrap)
bao policy delete kourou-rewrap
! rotate || fail "rotate went on without the policy of the rewrap"
master_key_at 1
bao policy write kourou-rewrap - <<<"$rewrap_policy"

echo "== Rotating the master key rewraps what is stored, without rewriting a file or restarting Kourou"
files=$(stored_files) since=$(running_since api devices)
rotate
never_outlives kourou-rewrap 3600
grep -q "rewrapped: 1 build keys, 1 subscription secrets" "$work/rotate.log" || fail "rotate did not rewrap 1 build key and 1 subscription secret"
[[ -s $dir/kourou-openbao.snap ]] || fail "rotate left no copy of OpenBao"
master_key_at 2
[[ $(stored_files) == "$files" ]] || fail "rotate changed the storage"
[[ $(running_since api devices) == "$since" ]] || fail "rotate restarted Kourou"
still_old=$(sql "SELECT (SELECT count(*) FROM api.builds WHERE data_key LIKE 'vault:v1:%') + (SELECT count(*) FROM api.subscriptions WHERE wrapped_secret LIKE 'vault:v1:%') + (SELECT count(*) FROM admin.storage_locations WHERE api_wrapped_credentials LIKE 'vault:v1:%' OR devices_wrapped_credentials LIKE 'vault:v1:%')")
[[ $still_old == 0 ]] || fail "$still_old values stay under the old version of the master key"
downloads "$old" "$work/old.onnx"
downloads "$new" "$work/new.onnx"
no_leak

echo "== Backed up by a scheduled task after the rotation and destroyed, the install comes back with its unseal key alone, its storage locations and the organization attached to one"
kouadm --profile serving organizations create attached --location models
backup_from_cron serving
destroy_install
restore_answering serving
! grep -q "root token" "$work/restore.log" || fail "restore spoke of the root token"
answers
retry kouadm --profile serving organizations list >/dev/null
attached models
locations_encrypted 1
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
up_answering root
answers
forget_instances_from_the_backup
master_key_at 2
downloads "$new" "$work/new.onnx"

echo "== With the OpenBao volume lost, up refuses to create another master key"
project rm -sf bao
docker volume rm kourou_bao
! up </dev/null || fail "up replaced a lost master key"
grep -q "its volume was lost" "$work/up.log" || fail "up did not say the volume was lost"
sed -i '/_MASTER_KEY_TOKEN=/d' "$dir/.env"
! up </dev/null || fail "up replaced a lost master key once its tokens were deleted from .env"
grep -q "its volume was lost" "$work/up.log" || fail "up did not find in the database that a master key was used"
[[ $(project exec -T bao bao status -format=json | jq .initialized) == false ]] || fail "OpenBao was initialized again"

echo "== A new install goes from compose init to compose up, and its first build is encrypted"
project down -v
dir=$work/new
kouadm compose init "$dir" --ca "$work/ca" --operator new --version "$tag"
up_cut_off
up_answering unseal root
answers
master_key_at 1
[[ $(sudo find "$dir/secrets" "$dir/storage" -printf '%U:%G\n' | sort -u) == 65532:65532 ]] || fail "up did not give secrets and storage to the images' user"
grep -q "Operator profile new registered" "$work/up.log" || fail "up did not register the operator of compose init"
serve_a_model new
new=$(upload "$work/new.onnx" int8)
downloads "$new" "$work/new.onnx"
[[ -n $(stored_files) ]] || fail "the first build is not where this test looks for builds"
! in_storage "$(cat "$work/new.onnx")" || fail "the first build is readable in storage"
no_leak

echo "== With a key service of its own, an install starts no OpenBao, and its backup holds no copy of one"
project rm -sf bao
project run -d --no-deps --name remote-openbao bao
retry docker exec remote-openbao bao operator unseal "$unseal_key" >/dev/null
echo "MASTER_KEY_URL=http://remote-openbao:8200/v1/transit" >>"$dir/.env"
up_without_terminal
answers
downloads "$new" "$work/new.onnx"
[[ -z $(project ps -q bao) ]] || fail "up started an OpenBao beside the operator's own key service"
backup_from_cron remote
! tar -tf "$work/remote.tar" | grep kourou-openbao.snap || fail "backup copied an OpenBao the install does not use"
