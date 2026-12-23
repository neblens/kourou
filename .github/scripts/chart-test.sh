#!/usr/bin/env bash
set -euo pipefail

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail() {
	echo "FAIL: $*" >&2
	exit 1
}

render() { helm template kourou "$work/kourou-1.2.0.tgz" -f .github/scripts/chart-values.yaml "$@"; }
refused() {
	local reason=$1
	shift
	! render "$@" >"$work/refused.log" 2>&1 || fail "rendered with $*, want: $reason"
	grep -qF "$reason" "$work/refused.log" || fail "$* did not say: $reason, but: $(cat "$work/refused.log")"
}
render_objects() {
	rm -rf "$work/objects"
	mkdir "$work/objects"
	render "$@" >"$work/rendered.yaml"
	awk -v dir="$work/objects" '
		function save() { if (kind != "") printf "%s", text > (dir "/" kind "-" name); kind = name = text = "" }
		/^---$/ { save(); next }
		/^kind: / { kind = $2 }
		/^  name: / && name == "" { name = $2 }
		{ text = text $0 "\n" }
		END { save() }
	' "$work/rendered.yaml"
}
holders() { (cd "$work/objects" && grep -lF -- "$1" * | xargs); }
held_only_by() {
	local holders
	holders=$(holders "$1")
	[[ $holders == "$2" ]] || fail "$1 is in: $holders, want: $2"
}

helm package charts/kourou --version 1.2.0 --app-version v1.2.0 -d "$work" >/dev/null

echo "== A missing setting is refused by name"
for setting in devicesUrl s3.bucket {migrate,api,devices,admin}.existingSecret {api,devices}.linkKeySecret admin.tlsSecret; do
	refused "$setting is required" --set "$setting="
done
refused "masterKey.name is required" --set masterKey.url=https://bao.example.com/v1/transit
refused "masterKey.url is required" --set masterKey.name=kourou

echo "== Storage on a folder is refused, since pods on several machines share none"
for process in api devices admin; do
	refused "a cluster install needs an S3 bucket" --set "$process.env.${process^^}_STORAGE_DRIVER=fs"
done

echo "== A variable the chart sets itself is refused by name"
for variable in api.env.API_{PORT,DEVICES_URL,LINK_SIGNING_KEY,S3_ENDPOINT,S3_REGION,S3_BUCKET,MASTER_KEY_DRIVER} devices.env.DEVICES_{PORT,LINK_PUBLIC_KEY,S3_BUCKET,MASTER_KEY_URL} admin.env.ADMIN_{PORT,TLS_CERT,TLS_KEY,CLIENT_CA,S3_BUCKET,MASTER_KEY_NAME} migrate.env.MIGRATE_MASTER_KEY_{DRIVER,URL,NAME}; do
	refused "$variable is set by the chart" --set-string "$variable=1"
done

echo "== A secret variable given in plain text is refused, saying where it goes"
documented=$(sed -nE 's/^\| `((API|DEVICES|ADMIN|MIGRATE|OTEL)_[A-Z0-9_]+)` *\| (yes|often) .*/\1/p' docs/src/content/docs/operate/guides/custom-deployment/configuration.md | grep -vE '_DB_PASSWORD$|^API_LINK_SIGNING_KEY$|^ADMIN_TLS_KEY$' | sort -u)
[[ $(wc -l <<<"$documented") -ge 17 ]] || fail "the secret variables of the configuration page were not found: $documented"
for variable in $documented; do
	process=${variable%%_*}
	process=${process/OTEL/API}
	setting=${process,,}.env.$variable
	refused "$setting is a secret: put it in the Secret ${process,,}.existingSecret names" --set-string "$setting=1"
done

echo "== A value that is not a string is refused, saying to quote it"
refused "api.env.API_DEFAULT_MAX_FILE_SIZE must be a string: quote its value" --set api.env.API_DEFAULT_MAX_FILE_SIZE=8589934592
refused "migrate.env.MIGRATE_MASTER_KEY_GRANTS_APPLIED must be a string: quote its value" --set migrate.env.MIGRATE_MASTER_KEY_GRANTS_APPLIED=true

echo "== The chart holds no Secret and runs the images of its own release"
render_objects
! grep -q "^kind: Secret$" "$work/rendered.yaml" || fail "the chart renders a Secret"
images=$(sed -nE 's/^ *(- )?image: *"?([^"]*)"?$/\2/p' "$work/rendered.yaml" | sort | xargs)
registry=ghcr.io/neblens/kourou
[[ $images == "$registry-admin:v1.2.0 $registry-admin:v1.2.0 $registry-api:v1.2.0 $registry-devices:v1.2.0" ]] || fail "unexpected images: $images"

echo "== Each Secret and each key file reaches only the process it belongs to"
held_only_by migrate-variables Job-kourou-migrate
held_only_by api-variables Deployment-kourou-api
held_only_by devices-variables Deployment-kourou-devices
held_only_by admin-variables Deployment-kourou-admin
held_only_by link-private Deployment-kourou-api
held_only_by link-signing.key Deployment-kourou-api
held_only_by link-public Deployment-kourou-devices
held_only_by admin-certificate Deployment-kourou-admin
held_only_by admin-server.key Deployment-kourou-admin

echo "== The admin process admits no source until one is listed"
admin=$work/objects/NetworkPolicy-kourou-admin
grep -q "ingress: \[\]" "$admin" || fail "the admin policy admits a source: $(cat "$admin")"
! grep -q "from:\|port:" "$admin" || fail "the admin policy holds an ingress rule: $(cat "$admin")"
render_objects --set-json 'admin.allowedFrom=[{"ipBlock":{"cidr":"192.0.2.0/24"}}]'
grep -A3 "from:" "$admin" | grep -q "cidr: 192.0.2.0/24" || fail "the admin policy does not admit the listed source: $(cat "$admin")"
held_only_by 192.0.2.0/24 NetworkPolicy-kourou-admin

echo "== A process can be scaled to zero, and a given variable reaches only its process"
render_objects --set api.replicas=0 --set-string api.env.API_DEFAULT_MAX_FILE_SIZE=8589934592
grep -q "replicas: 0$" "$work/objects/Deployment-kourou-api" || fail "0 replicas became something else"
held_only_by 'value: "8589934592"' Deployment-kourou-api

echo "== A master key turns encryption on for the three processes and the migration"
render_objects --set masterKey.url=https://bao.example.com/v1/transit --set masterKey.name=kourou
held_only_by 'value: "transit"' "Deployment-kourou-admin Deployment-kourou-api Deployment-kourou-devices Job-kourou-migrate"

echo "== No selector holds the version, since Kubernetes refuses to change one"
! grep -A5 "matchLabels:\|selector:" "$work/rendered.yaml" | grep "v1.2.0" || fail "a selector holds the version"
