#!/usr/bin/env bash
# Runs the moons-setup skill's commands in order against an empty folder
# (US-53): doctor → init --dry-run → init → validate → doctor. It uses a
# local-model team, which needs no login, so it runs in CI. It never
# touches the real HOME.
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

(cd "$repo" && go build -o "$work/moons" ./cmd/moons)
export HOME="$work/home" XDG_CONFIG_HOME="$work/home/.config" XDG_DATA_HOME="$work/home/.local/share" XDG_STATE_HOME="$work/home/.local/state"
mkdir -p "$HOME" "$work/project"

moons="$work/moons"
cd "$work/project"

fail() { echo "check-setup-skill: $*" >&2; exit 1; }
field() { jq -r "$1"; }

# 1. Check the ecosystem.
state=$("$moons" doctor --json | field .project.state)
[ "$state" = no_git ] || fail "doctor on an empty folder said $state, want no_git"

# 3–4. The team spec the agent writes, outside the project.
cat > "$work/team.yaml" <<'YAML'
apiVersion: moons/v1
kind: team
orchestrator: {default: lead}
moons:
  - name: lead
    provider: local
    endpoint: http://127.0.0.1:9/v1
    role: orchestrator
    purpose: Plan the work and hand each step to a worker.
    tasks: [Turn a goal into a plan]
  - name: builder
    provider: local
    endpoint: http://127.0.0.1:9/v1
    role: worker
    purpose: Build what the plan asks.
    tasks: [Write the code]
YAML

dry=$("$moons" init --team "$work/team.yaml" --dry-run --json || true)
[ "$(echo "$dry" | field .ok)" = true ] || fail "dry run failed: $dry"
[ -z "$(ls -A)" ] || fail "the dry run wrote files"

out=$("$moons" init --team "$work/team.yaml" --json || true)
[ "$(echo "$out" | field .ok)" = true ] || fail "init failed: $out"
[ "$(echo "$out" | field .git_init)" = true ] || fail "init didn't start git"
"$moons" validate >/dev/null || fail "moons validate failed after init"

# 5. Hand off: the project is ready and names its orchestrator.
doc=$("$moons" doctor --json)
[ "$(echo "$doc" | field .project.state)" = ready ] || fail "doctor after init: $doc"
[ "$(echo "$doc" | field .project.default_orchestrator)" = lead ] || fail "no default orchestrator: $doc"

# A second init refuses to replace the team.
if "$moons" init --team "$work/team.yaml" >/dev/null 2>&1; then fail "a second init replaced the team"; fi

echo "check-setup-skill: ok"
