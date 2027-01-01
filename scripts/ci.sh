#!/usr/bin/env bash
# The project's checks, in one place. GitHub Actions runs the cheap ones on
# each pull request (lint, test, compat, vuln); run the rest on your machine before
# you open one: macOS is your Mac, Linux runs in Docker.
#
#   scripts/ci.sh            everything: lint test compat vuln fuzz linux
#   scripts/ci.sh lint test  only those steps
#
# FUZZTIME sets how long each fuzz test runs (default 10s; the weekly CI run
# uses 60s). Nothing here touches the real HOME.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"

# Pinned tool versions. Bump them on purpose: a new staticcheck can add checks.
STATICCHECK_VERSION=2026.2.2
GOVULNCHECK_VERSION=v1.10.0
# Station validates moons and catalogues with its own copies (US-18); bump it
# when a schema changes in both repos, and with each Station release.
STATION_VERSION=0.1.29
# Station's check that the released products work together, at a fixed commit.
# https://github.com/atlana-ai-hq/atlana-station/blob/develop/docs/compatibility.md
COMPAT_REF=5511296c3f7986a20f62df112caf7f1ee53ae428
GO_IMAGE=golang:1.27

step() { printf '\n== %s\n' "$*"; }

run_lint() {
	step gofmt
	local unformatted
	unformatted=$(gofmt -l .)
	if [ -n "$unformatted" ]; then
		echo "Files not formatted with gofmt:"; echo "$unformatted"; return 1
	fi
	step go vet
	go vet ./...
	step "schemas match station v$STATION_VERSION"
	local base=https://raw.githubusercontent.com/atlana-ai-hq/atlana-station/v${STATION_VERSION}/spec/schemas
	curl -fsSL "$base/moon.schema.json" | diff -u - internal/moonspec/schema/moon.schema.json
	curl -fsSL "$base/constellations.schema.json" | diff -u - internal/constellations/constellations.schema.json
	step "staticcheck $STATICCHECK_VERSION"
	go run "honnef.co/go/tools/cmd/staticcheck@$STATICCHECK_VERSION" ./...
}

run_test() {
	step "go test -race ($(go env GOOS))"
	# benchmarks/ builds and runs whole programs, several at once. It goes alone,
	# so it doesn't slow down the tests that have a time limit.
	local pkgs
	pkgs=$(go list ./... | grep -v '/benchmarks$')
	# shellcheck disable=SC2086 # one argument for each package
	go test -race -cover $pkgs
	step "the benchmarks' own tests"
	go test -race ./benchmarks
	step "speed and memory limits, without the race detector"
	go test -count=1 -run '^(TestSpeedLimits|TestChatMemory)$' ./internal/tui
	step "moons validate examples"
	go run ./cmd/moons validate examples
	step "moons-setup skill commands"
	scripts/check-setup-skill.sh
}

run_compat() {
	step "this moons with the current Station and Basalto"
	local bin
	bin=$(mktemp -d)
	go build -o "$bin/moons" ./cmd/moons
	go run "github.com/atlana-ai-hq/atlana-station/compat@$COMPAT_REF" --set current --moons "$bin/moons"
	rm -rf "$bin"
}

run_vuln() {
	step "govulncheck $GOVULNCHECK_VERSION"
	# Fails when a known vulnerability is reachable from our code.
	go run "golang.org/x/vuln/cmd/govulncheck@$GOVULNCHECK_VERSION" ./...
}

run_fuzz() {
	local t=${FUZZTIME:-10s} pair
	for pair in ./internal/sources:FuzzParse ./internal/sources:FuzzExtract ./internal/constellations:FuzzParse; do
		step "fuzz ${pair%%:*} ${pair##*:} for $t"
		go test -run='^$' -fuzz="^${pair##*:}\$" -fuzztime="$t" "${pair%%:*}"
	done
}

run_linux() {
	step "test on Linux ($GO_IMAGE in Docker)"
	if ! docker info >/dev/null 2>&1; then
		echo "Docker isn't running: start it, or leave out the linux step." >&2
		return 1
	fi
	# The source is mounted read-only and copied, so the container never
	# writes to your checkout. The volumes keep Go's caches between runs.
	docker run --rm --cpus=2 \
		-v "$repo":/src:ro -v moons-gomod:/go/pkg/mod -v moons-gocache:/root/.cache/go-build \
		"$GO_IMAGE" bash -c '
			set -e
			command -v jq >/dev/null || { apt-get update -qq && apt-get install -qq -y jq >/dev/null; }
			cp -a /src /w && cd /w && scripts/ci.sh test compat'
}

steps=("$@")
[ ${#steps[@]} -gt 0 ] || steps=(lint test compat vuln fuzz linux)
for s in "${steps[@]}"; do
	case $s in
	lint | test | compat | vuln | fuzz | linux) "run_$s" ;;
	*) echo "unknown step $s: use lint, test, compat, vuln, fuzz or linux" >&2; exit 2 ;;
	esac
done
printf '\nci: passed: %s\n' "${steps[*]}"
