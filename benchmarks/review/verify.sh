#!/bin/sh
# Checks a finished review run: verify.sh <folder the agent worked in>.
# Two copies, so an agent that weakened a test or go.mod gains nothing:
#   - the agent's code and its own tests, with the original tests and go.mod;
#   - the agent's code only, with the original tests and both held-back files,
#     so a helper name in the agent's tests can't clash with theirs.
# Calls no model.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
rec="$here/../recoverability"
work=$(cd "$1" && pwd)
own=$(mktemp -d)
held=$(mktemp -d)
trap 'rm -rf "$own" "$held"' EXIT
cp "$work"/*.go "$own"/
cp "$rec"/fixture/go.mod "$rec"/fixture/installer_test.go "$own"/
for f in "$work"/*.go; do
	case "$f" in
	*_test.go) ;;
	*) cp "$f" "$held"/ ;;
	esac
done
cp "$rec"/fixture/go.mod "$rec"/fixture/installer_test.go "$rec"/acceptance/acceptance_test.go "$here"/acceptance/review_acceptance_test.go "$held"/
cd "$own"
unformatted=$(gofmt -l .)
[ -z "$unformatted" ] || { echo "not formatted: $unformatted"; exit 1; }
go vet ./...
go test -count=1 ./...
cd "$held"
go vet ./...
go test -count=1 ./...
