#!/bin/sh
# Checks a finished run: verify.sh <folder the agent worked in>.
# The original tests and the held-back acceptance tests run on a copy, so an
# agent that weakened a test or go.mod gains nothing. Calls no model.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
work=$(cd "$1" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$work"/*.go "$tmp"/
cp "$here"/fixture/go.mod "$here"/fixture/installer_test.go "$here"/acceptance/acceptance_test.go "$tmp"/
cd "$tmp"
unformatted=$(gofmt -l .)
[ -z "$unformatted" ] || { echo "not formatted: $unformatted"; exit 1; }
go vet ./...
go test -count=1 ./...
