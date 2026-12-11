package i18n

// US-25: limits by role.
func init() {
	add(map[string]string{
		"a %s moon can't run script %s: it isn't marked read_only":                                "um moon %s não pode rodar o script %s: ele não está marcado como read_only",
		"a %s moon can't use tool %s: it isn't marked read_only":                                  "um moon %s não pode usar a ferramenta %s: ela não está marcada como read_only",
		"a %s moon can't use MCP server %s: none of its allowed tools is marked read_only":        "um moon %s não pode usar o servidor MCP %s: nenhuma das ferramentas permitidas está marcada como read_only",
		"a %s moon can't use MCP server %s: its provider can't limit which tools the model calls": "um moon %s não pode usar o servidor MCP %s: o provedor não consegue limitar quais ferramentas o modelo chama",
		"a %s moon can't write to %s":                                                             "um moon %s não pode escrever em %s",
		"a %s moon can't write until it has a worktree":                                           "um moon %s não pode escrever até ter um worktree",
		"read_only entry %q must be one tool name, without commas or spaces":                      "a entrada %q de read_only precisa ser o nome de uma ferramenta, sem vírgulas nem espaços",
		"%s (not enforced)": "%s (sem limites)",
	})
}
