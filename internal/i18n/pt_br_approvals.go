package i18n

// Tool approvals for Claude moons (permission-mcp) and TUI polish.
func init() {
	add(map[string]string{
		"permission-mcp needs --socket":             "permission-mcp precisa de --socket",
		"can't start approvals: %v":                 "não foi possível iniciar as aprovações: %v",
		"The reply ended before the user answered.": "A resposta terminou antes de o usuário responder.",
	})
}
