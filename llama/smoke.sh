#!/bin/sh
# Runs the drafts smoke test (speculative-draft.patch, tools/server/tests/draft_smoke.py)
# against a llama-server that build.sh made, so a pin bump that breaks the patch
# fails here: run it after every bump, on a flavour this machine can start. It
# runs twice: with xenon's flags (one slot, no prompt cache), then with two
# slots and the prompt cache on.
# usage: shared/llama/smoke.sh <folder build.sh printed> <model.gguf> [mmproj.gguf]
set -eu
here=$(cd "$(dirname "$0")" && pwd)
bin=${1:?usage: $0 <build folder> <model.gguf> [mmproj.gguf]}
model=${2:?usage: $0 <build folder> <model.gguf> [mmproj.gguf]}
mmproj=${3:-}
tmp=$(mktemp -d)
pid=
trap '[ -n "$pid" ] && kill "$pid" 2>/dev/null; rm -rf "$tmp"' EXIT
(cd "$tmp" && git apply --include=tools/server/tests/draft_smoke.py "$here/patches/speculative-draft.patch")

smoke() {
	"$bin/llama-server" -m "$model" ${mmproj:+--mmproj "$mmproj"} --host 127.0.0.1 --port 0 \
		-c 8192 --reasoning off --ctx-checkpoints 4 --image-max-tokens 1024 "$@" > "$tmp/log" 2>&1 &
	pid=$!
	port=
	while [ -z "$port" ]; do
		kill -0 "$pid" 2>/dev/null || { cat "$tmp/log" >&2; echo "llama-server did not start" >&2; exit 1; }
		sleep 1
		port=$(sed -n 's|.*listening on http://127.0.0.1:\([0-9]*\).*|\1|p' "$tmp/log")
	done
	until curl -sf "http://127.0.0.1:$port/health" > /dev/null; do
		kill -0 "$pid" 2>/dev/null || { cat "$tmp/log" >&2; exit 1; }
		sleep 1
	done
	echo "== llama-server $*"
	python3 "$tmp/tools/server/tests/draft_smoke.py" "http://127.0.0.1:$port" || ok=1
	kill "$pid"
	wait "$pid" 2>/dev/null || true
	pid=
}

ok=0
smoke -np 1 --cache-ram 0
smoke -np 2 --cache-ram 256
exit $ok
