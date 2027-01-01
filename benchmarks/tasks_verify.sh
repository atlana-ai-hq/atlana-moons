#!/bin/sh
# Checks a finished run of the feature or parts task:
#   tasks_verify.sh <feature|parts> <folder the agent worked in>
# Two copies, so an agent that weakened a test or go.mod gains nothing:
#   - the agent's code and its own tests, with the original tests and go.mod;
#   - the agent's code only, with the original tests and the held-back ones,
#     so a helper name in the agent's tests can't clash with theirs.
# Calls no model.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
task="$here/$1"
work=$(cd "$2" && pwd)
own=$(mktemp -d)
held=$(mktemp -d)
trap 'rm -rf "$own" "$held"' EXIT
(cd "$work" && find . -name '*.go' -not -path './.moons/*' -not -path './.git/*' | tar -cf - -T -) | tar -xf - -C "$own"
(cd "$work" && find . -name '*.go' -not -name '*_test.go' -not -path './.moons/*' -not -path './.git/*' | tar -cf - -T -) | tar -xf - -C "$held"
for copy in "$own" "$held"; do
	cp "$task/fixture/go.mod" "$copy/"
	(cd "$task/fixture" && find . -name '*_test.go' | tar -cf - -T -) | tar -xf - -C "$copy"
done
(cd "$task/acceptance" && tar -cf - .) | tar -xf - -C "$held"
cd "$own"
unformatted=$(gofmt -l .)
[ -z "$unformatted" ] || { echo "not formatted: $unformatted"; exit 1; }
go vet ./...
go test -count=1 ./...
cd "$held"
go vet ./...
go test -race -count=1 ./... # safe for concurrent use is one of the requirements
