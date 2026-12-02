package i18n

// US-5: MCP tools, tool blocks and approvals.
func init() {
	add(map[string]string{
		"can't write the MCP config: %v":                                   "não foi possível gravar a configuração MCP: %v",
		"MCP server %q is not available (%s); the moon goes on without it": "o servidor MCP %q não está disponível (%s); o moon segue sem ele",
		"claude denied the tool %s: it isn't in this moon's allowlist":     "o claude negou a ferramenta %s: ela não está na lista permitida deste moon",
		"… %d more lines":                   "… mais %d linhas",
		"%s result":                         "resultado de %s",
		"(error)":                           "(erro)",
		"(no output)":                       "(sem saída)",
		"denied %s":                         "%s negado",
		"allowed %s":                        "%s permitido",
		"Allow %s?":                         "Permitir %s?",
		"[y] allow · [n] deny · %d waiting": "[y] permitir · [n] negar · %d aguardando",
	})
}
