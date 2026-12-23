#!/bin/sh
# Checks that a run finishes when a worker pod is killed in the middle of it.
#
#	sh deploy/kind-test.sh           build, start a kind cluster, test, delete it
#	KEEP=1 sh deploy/kind-test.sh    the same, but leave the cluster running
#
# Needs docker, kind, kubectl, curl and jq. The cluster's configuration goes into
# a temporary file, so your own Kubernetes configuration is not touched.
set -eu

cluster=flakefleet-test
port=${PORT:-7400}
suite=${SUITE:-sleep}
root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/flakefleet-kind.XXXXXX")
export KUBECONFIG="$work/kubeconfig"
forward=
created=

cleanup() {
	[ -z "$forward" ] || { kill "$forward" && wait "$forward"; } 2>/dev/null || true
	if [ -n "$created" ] && [ -z "${KEEP:-}" ]; then
		kind delete cluster --name "$cluster"
		rm -rf "$work"
	elif [ -n "$created" ]; then
		echo "cluster left running; KUBECONFIG=$KUBECONFIG"
	fi
}
trap cleanup EXIT

if kind get clusters 2>/dev/null | grep -qx "$cluster"; then
	echo "a kind cluster named $cluster exists already; delete it first" >&2
	exit 1
fi

docker build -f "$root/deploy/Dockerfile" -t flakefleet:dev "$root"
docker image inspect postgres:18-alpine >/dev/null 2>&1 || docker pull postgres:18-alpine

created=1
kind create cluster --name "$cluster" --wait 120s
# Saved for one platform: kind load docker-image fails on multi-platform images
# kept by Docker's containerd store.
platform="linux/$(docker version --format '{{.Server.Arch}}')"
for image in flakefleet:dev postgres:18-alpine; do
	docker save --platform "$platform" -o "$work/image.tar" "$image"
	kind load image-archive --name "$cluster" "$work/image.tar"
	rm "$work/image.tar"
done

kubectl apply -f "$root/deploy/k8s/"
kubectl -n flakefleet rollout status statefulset/postgres --timeout=180s
kubectl -n flakefleet rollout status deployment/coordinator --timeout=180s
kubectl -n flakefleet rollout status deployment/worker --timeout=180s

kubectl -n flakefleet port-forward service/coordinator "$port:8080" >"$work/forward.log" 2>&1 &
forward=$!
api="http://127.0.0.1:$port/api"
curl -sf --retry 20 --retry-delay 1 --retry-all-errors "$api/suites" >/dev/null

run=$(curl -sf -d "{\"suite\":\"$suite\"}" "$api/runs" | jq -r .id)
echo "run $run of suite $suite"

# Wait for a worker to hold tests, then kill its pod without letting it finish.
victim=
tries=0
while [ -z "$victim" ]; do
	victim=$(curl -sf "$api/runs/$run" | jq -r '[.tests[] | select(.state == "LEASED")][0].worker // empty')
	tries=$((tries + 1))
	[ "$tries" -lt 200 ] || { echo "no worker ever held a test" >&2; exit 1; }
done
kubectl -n flakefleet delete pod "$victim" --grace-period=0 --force --wait=false
# Read after the kill: what it still holds now, it can no longer report.
sleep 2
held=$(curl -sf "$api/runs/$run" |
	jq -r --arg w "$victim" '.tests[] | select(.state == "LEASED" and .worker == $w) | .id')
[ -n "$held" ] || { echo "$victim held nothing when it died; run the script again" >&2; exit 1; }
echo "killed $victim, which held tests:" $held

tries=0
until curl -sf "$api/runs/$run" >"$work/run.json" && jq -e .done "$work/run.json" >/dev/null; do
	tries=$((tries + 1))
	[ "$tries" -lt 120 ] || { echo "the run did not finish" >&2; jq . "$work/run.json"; exit 1; }
	sleep 1
done

echo "the run finished:"
jq -r '.tests | group_by(.state)[] | "  \(.[0].state) \(length)"' "$work/run.json"
for id in $held; do
	curl -sf "$api/runs/$run/tests/$id/attempts" |
		jq -r '"  test \(.test.id) \(.test.name): \(.test.state), recorded by " +
			([.attempts[] | "\(.worker) (lease \(.lease))"] | join(", "))'
	by=$(jq -r --arg id "$id" '.tests[] | select(.id == $id) | .worker' "$work/run.json")
	[ "$by" != "$victim" ] || { echo "test $id still names the dead worker" >&2; exit 1; }
done
kubectl -n flakefleet get pods
echo PASS
