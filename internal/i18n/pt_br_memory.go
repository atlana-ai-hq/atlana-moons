package i18n

// Basalto memory recall for chat-only providers (basalto US-8).
func init() {
	add(map[string]string{
		"%s can't call tools; memory comes by recall and other MCP servers are off": "%s não chama ferramentas; a memória vem por recall e os outros servidores MCP ficam desligados",
		"MCP server %s: %v":                       "servidor MCP %s: %v",
		"memory brief failed: %v":                 "o resumo da memória falhou: %v",
		"memory recall failed: %v":                "a busca na memória falhou: %v",
		"MOON\tMEMORY\tWRITES\tREADS\tVIA":        "MOON\tMEMÓRIA\tGRAVA\tLÊ\tVIA",
		"memory: recalled snippets for this turn": "memória: trechos recuperados para esta rodada",
	})
}
