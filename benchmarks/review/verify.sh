#!/bin/sh
# Checks a finished review run: verify.sh <folder the agent worked in>.
# Like recoverability/verify.sh, plus the review round's held-back tests.
# The original tests and both acceptance files run on a copy. Calls no model.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
rec="$here/../recoverability"
work=$(cd "$1" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$work"/*.go "$tmp"/
cp "$rec"/fixture/go.mod "$rec"/fixture/installer_test.go "$rec"/acceptance/acceptance_test.go "$here"/acceptance/review_acceptance_test.go "$tmp"/
cd "$tmp"
unformatted=$(gofmt -l .)
[ -z "$unformatted" ] || { echo "not formatted: $unformatted"; exit 1; }
go vet ./...
go test -count=1 ./...
