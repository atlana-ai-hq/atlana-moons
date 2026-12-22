package opsmcp

// tool is an operation as an MCP tool. The generated ones are in
// tools_gen.go.
type tool struct {
	op          string // the operation's ID
	version     int    // the definition the schema was made from
	name        string // the tool's name: the ID with dashes
	description string
	schema      string // the input's JSON Schema
}

// rawJSON is a schema as it is, so encoding/json doesn't quote it.
type rawJSON string

func (r rawJSON) MarshalJSON() ([]byte, error) { return []byte(r), nil }
