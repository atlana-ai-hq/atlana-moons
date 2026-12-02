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
