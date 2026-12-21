// Package schema embeds the JSON Schemas of moon.yaml and moons.yaml (moons/v1).
package schema

import _ "embed"

// Moon is moon.schema.json.
//
//go:embed moon.schema.json
var Moon []byte

// Moons is moons.schema.json.
//
//go:embed moons.schema.json
var Moons []byte

// Team is team.schema.json, the spec `moons init --team` reads (US-53).
//
//go:embed team.schema.json
var Team []byte

// Workflow is workflow.schema.json, the steps of a workflow in
// .moons/workflows/<name>.yaml (deterministic-first US-4).
//
//go:embed workflow.schema.json
var Workflow []byte
