#!/usr/bin/env bash
# muster local CI / pre-commit gate. Run from anywhere.
set -euo pipefail
cd "$(dirname "$0")/.."

GO_BIN="${GO_BIN:-/usr/local/go/bin/go}"
if ! command -v "$GO_BIN" >/dev/null 2>&1; then
	GO_BIN="$(command -v go)"
fi

echo "==> [muster] gofmt"
fmt_bin="$(dirname "$GO_BIN")/gofmt"
[ -x "$fmt_bin" ] || fmt_bin="$(command -v gofmt)"
unfmt="$("$fmt_bin" -l .)"
if [ -n "$unfmt" ]; then
	echo "gofmt -w needed:" >&2
	echo "$unfmt" >&2
	exit 1
fi

echo "==> [muster] license headers"
./hack/verify-boilerplate.sh

echo "==> [muster] privacy hygiene"
if grep -rnIE '/Users/[a-zA-Z0-9_-]+' . --exclude-dir=.git >/dev/null 2>&1; then
	echo "FAIL: hardcoded /Users/ path found in repo:" >&2
	grep -rnIE '/Users/[a-zA-Z0-9_-]+' . --exclude-dir=.git >&2
	exit 1
fi

echo "==> [muster] go list ./..."
ci_tmp="$(mktemp -d)"
trap 'rm -rf "$ci_tmp"' EXIT
if ! go_pkgs="$("$GO_BIN" list ./... 2>"$ci_tmp/golist.err")"; then
	echo "FAIL: go list ./... failed:" >&2
	cat "$ci_tmp/golist.err" >&2
	exit 1
fi
[ -n "$go_pkgs" ] || { echo "FAIL: no Go packages found" >&2; exit 1; }

echo "==> [muster] go vet ./..."
"$GO_BIN" vet ./...

echo "==> [muster] go build ./..."
"$GO_BIN" build ./...

echo "==> [muster] go test -race -count=1 ./..."
"$GO_BIN" test -race -count=1 ./...

echo "==> [muster] race witness"
if "$GO_BIN" test -race -count=1 ./hack/testdata/racewitness >"$ci_tmp/witness.log" 2>&1; then
	echo "FAIL: planted race in hack/testdata/racewitness passed; go test -race is not live" >&2
	exit 1
fi
if ! grep -q "WARNING: DATA RACE" "$ci_tmp/witness.log"; then
	echo "FAIL: race witness failed without WARNING: DATA RACE:" >&2
	cat "$ci_tmp/witness.log" >&2
	exit 1
fi

echo "==> [muster] go mod tidy (no-diff)"
"$GO_BIN" mod tidy
if [ -d .git ] && [ -n "$(GIT_CONFIG_GLOBAL=/dev/null git status --porcelain -- go.mod go.sum 2>/dev/null)" ]; then
	echo "FAIL: go.mod/go.sum changed after go mod tidy" >&2
	exit 1
fi

if [ -d .git ] && GIT_CONFIG_GLOBAL=/dev/null git rev-parse --verify HEAD >/dev/null 2>&1; then
	echo "==> [muster] DCO Signed-off-by check"
	while IFS= read -r sha; do
		if ! GIT_CONFIG_GLOBAL=/dev/null git log -1 --format=%B "$sha" | grep -q '^Signed-off-by: '; then
			echo "FAIL: commit $sha is missing Signed-off-by trailer" >&2
			exit 1
		fi
	done < <(GIT_CONFIG_GLOBAL=/dev/null git rev-list HEAD)
fi

echo "OK: muster ci green"
