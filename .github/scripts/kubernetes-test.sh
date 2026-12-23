#!/usr/bin/env bash
set -euo pipefail

cluster=kourou-chart
registry=ghcr.io/neblens/kourou
migrations=server/common/driver/postgres/migrations
work=$(mktemp -d)
export KUBECONFIG=$work/kubeconfig KOUADM_HOME=$work/home KOUROU_HOME=$work/client
kourou() { kubectl -n kourou "$@"; }
client() { command kourou --json "$@"; }
fail() {
	echo "FAIL: $*" >&2
	exit 1
}
diagnose() {
	kubectl get pods -A -o wide
	kubectl get events -A --sort-by=.lastTimestamp
	kourou logs -l app.kubernetes.io/name=kourou --prefix --tail=50 --max-log-requests=20 --ignore-errors
	for pod in postgres seaweedfs openbao; do kubectl -n data logs "$pod" --prefix --tail=50; done
}
finish() {
	[[ $? == 0 ]] || diagnose || true
	jobs -p | xargs -r kill || true
	kind delete cluster --name "$cluster" || true
	rm -rf "$work" "$migrations"/2999*
}
retry() {
	for _ in {1..60}; do "$@" && return; sleep 1; done
	fail "gave up on: $*"
}

build() {
	local tag=$1 images=()
	for service in api devices admin; do
		docker build --provenance=false -f server/Dockerfile --target "$service" --build-arg SERVICE="$service" -t "$registry-$service:$tag" .
		images+=("$registry-$service:$tag")
	done
	kind load docker-image "${images[@]}" --name "$cluster"
	helm package charts/kourou --version "0.0.0-$tag" --app-version "$tag" -d "$work"
}
secret() { kourou create secret generic "$@"; }
bucket() { curl -s --aws-sigv4 aws:amz:us-east-1:s3 --user kourou:kourou "http://localhost:3900/kourou$1" "${@:2}"; }
create_bucket() { [[ $(bucket "" -o /dev/null -w '%{http_code}' -X PUT) =~ ^(200|409)$ ]]; }
deploy() { helm upgrade --install kourou "$work/kourou-0.0.0-$1.tgz" -n kourou -f .github/scripts/chart-values.yaml --wait "${@:2}"; }
deploy_refused() {
	! deploy "$@" >"$work/helm.log" 2>&1 || fail "helm upgraded to: $*"
	cat "$work/helm.log"
}

sql() { kubectl -n data exec -i postgres -- psql -U kourou -d kourou -v ON_ERROR_STOP=1 "$@"; }
outside() { kubectl exec outside -- "$@"; }
healthy() { [[ $(outside curl -s -m 3 -o /dev/null -w '%{http_code}' "http://kourou-$1.kourou:$2/healthz") == 204 ]]; }
both_answer() { healthy api 3100 && healthy devices 3101; }
from_outside() {
	local address
	address=$(kubectl -n "$1" get service "$2" -o jsonpath='{.spec.clusterIP}')
	[[ $(outside sh -c 'nc -z -w 3 "$0" "$1" && echo open || echo closed' "$address" "$3") == "$4" ]]
}
pods() { kourou get pods -l 'app.kubernetes.io/component in (api,devices,admin)' -o name | sort; }

! kind get clusters | grep -qx "$cluster" || fail "this host already has a kind cluster $cluster, which this script would delete"
trap finish EXIT
kind create cluster --name "$cluster" --wait 3m
go build -o "$work/bin/" ./cli/kouadm ./cli/kourou
PATH=$work/bin:$PATH
kubectl apply -f .github/scripts/kubernetes-backing.yaml
kubectl -n data create configmap openbao --from-file=.devcontainer/openbao.hcl
kubectl run outside --image=curlimages/curl:8.17.0 --restart=Never --command -- sleep infinity
build ci
echo "CREATE TABLE admin.next_release ();" >"$migrations/29990101000000_next.up.sql"
echo "DROP TABLE admin.next_release;" >"$migrations/29990101000000_next.down.sql"
build next
kubectl wait pod/outside --for=condition=Ready --timeout=3m
kubectl -n data wait pod --all --for=condition=Ready --timeout=3m
kubectl -n data port-forward service/seaweedfs 3900 >/dev/null &
retry create_bucket

kouadm certs ca "$work/certs"
kouadm certs server "$work/certs" localhost
kouadm certs link-keys "$work/certs"
secret migrate-variables --from-literal=MIGRATE_DATABASE_URL=postgres://kourou:kourou@postgres.data:5432/kourou --from-literal=MIGRATE_{API,DEVICES,ADMIN}_PASSWORD=kourou --from-literal=MIGRATE_MASTER_KEY_TOKEN=kourou-migrate
for process in api devices admin; do
	secret "$process-variables" --from-literal="${process^^}_DATABASE_URL=postgres://kourou_${process}_login:kourou@postgres.data:5432/kourou" --from-literal="${process^^}"_S3_{ACCESS_KEY_ID,SECRET_ACCESS_KEY}=kourou --from-literal="${process^^}_MASTER_KEY_TOKEN=kourou-$process"
done
secret link-private --from-file="$work/certs/link-signing.key"
secret link-invalid --from-literal=link-signing.key="not a key"
secret link-public --from-file="$work/certs/link-signing.pub"
secret admin-certificate --from-file="$work"/certs/{admin-server.pem,admin-server.key,ca.pem}

echo "== On a fresh cluster, both APIs answer and an operator registered by SQL creates an organization"
deploy ci
retry both_answer
kouadm operators add "$work/certs" ci --new-key --no-link --url https://localhost:3102
kouadm operators link ci --output sql --ca "$work/certs/ca.pem" | sql
kourou port-forward service/kourou-admin 3102 >/dev/null &
retry kouadm --profile ci organizations list
kouadm --profile ci organizations create acme
! kourou logs deployment/kourou-admin | grep "TLS handshake error" || fail "the admin process logs its TCP probe"

echo "== The first build is unreadable in the bucket and downloads identical"
kourou port-forward service/kourou-api 3100 >/dev/null &
kourou port-forward service/kourou-devices 3101 >/dev/null &
retry curl -fsS http://localhost:3100/healthz
retry curl -fsS http://localhost:3101/healthz
org=$(kouadm --json --profile ci organizations list | jq -r '.[] | select(.name == "acme").id')
kouadm --json --profile ci service-accounts create "$org" ci | jq -r .key | client profiles add ci http://localhost:3100
client profiles use ci
model=$(client models create ci --build onnxruntime:fp32 | jq -r .id)
version=$(client versions create "$model" 1.0.0 | jq -r .id)
printf 'plaintext-build-%.0s' {1..1000} >"$work/build.onnx"
build=$(client builds upload "$model" "$version" onnxruntime "$work/build.onnx" --quantization fp32 | jq -r .id)
objects=$(bucket "?list-type=2" -f | grep -o '<Key>[^<]*' | sed 's/<Key>//')
for object in $objects; do
	bucket "/$object" -f -o "$work/object"
	! grep -qaF plaintext-build- "$work/object" || fail "$object holds the build in plaintext"
done
curl -fsS "$(client builds link "$model" "$version" "$build" | jq -r .url)" | cmp - "$work/build.onnx" || fail "the build does not download identical"

echo "== From outside Kourou, only the two API ports are open"
retry from_outside kourou kourou-api 3100 open
retry from_outside kourou kourou-devices 3101 open
retry from_outside kourou kourou-admin 3102 closed
retry from_outside data postgres 5432 closed
retry from_outside data seaweedfs 3900 closed
retry from_outside data openbao 8200 closed
types=$(kourou get services -o jsonpath='{.items[*].spec.type}')
[[ $types == "ClusterIP ClusterIP ClusterIP" ]] || fail "unexpected Service types: $types"

echo "== When a migration fails, the upgrade stops with its reason and the old pods still answer"
old=$(pods)
sql -c "CREATE TABLE admin.next_release ()"
deploy_refused next
grep -q 'relation .*next_release.* already exists' "$work/helm.log" || fail "helm did not print why the migration failed"
[[ $(pods) == "$old" ]] || fail "a failed migration changed the pods: $(pods)"
both_answer || fail "an API stopped answering after a failed migration"
sql -c "DROP TABLE admin.next_release"

echo "== With an invalid link signing key, the new pod names it and the old pods still answer"
deploy_refused ci --set api.linkKeySecret=link-invalid --timeout 30s
[[ -z $(comm -23 <(echo "$old") <(pods)) ]] || fail "an old pod is gone: $(pods)"
new=$(comm -13 <(echo "$old") <(pods))
[[ -n $new ]] || fail "no new pod was started"
names_the_key() { kourou logs "$new" | grep API_LINK_SIGNING_KEY; }
retry names_the_key
both_answer || fail "an API stopped answering with an invalid link signing key"

echo "== To a release with a new migration, one Job finishes before any new pod is created"
deploy next
kourou logs job/kourou-migrate | tee "$work/migrate.log"
grep -q "migration applied: 29990101000000_next" "$work/migrate.log" || fail "the Job did not apply the new migration"
kourou get jobs,pods -o json >"$work/objects.json"
jq -e '
	[.items[] | select(.kind == "Job")] as $jobs
	| [.items[] | select(.kind == "Pod" and .metadata.labels["app.kubernetes.io/component"] != "migrate" and (.spec.containers[0].image | endswith(":next")))] as $new
	| ($jobs | length) == 1 and ($new | length) == 5 and $jobs[0].status.completionTime != null
	and all($new[]; .metadata.creationTimestamp >= $jobs[0].status.completionTime and any(.status.conditions[]; .type == "Ready" and .status == "True"))
' "$work/objects.json" >/dev/null || fail "the new pods are not all ready, or one was created before the Job finished: $(jq -c '.items[] | [.kind, .metadata.name, .metadata.creationTimestamp, .status.completionTime]' "$work/objects.json")"
retry both_answer

echo "== Stopped with helm and its database taken back, the install returns to the previous release"
deploy next --no-hooks --set api.replicas=0,devices.replicas=0,admin.replicas=0
stopped() { [[ -z $(pods) ]]; }
retry stopped
kubectl -n data port-forward service/postgres 5432 >/dev/null &
migrate_down() { MIGRATE_DATABASE_URL=postgres://kourou:kourou@localhost:5432/kourou go run ./server/admin/cmd/admin migrate down --yes; }
retry migrate_down
deploy ci
retry both_answer
