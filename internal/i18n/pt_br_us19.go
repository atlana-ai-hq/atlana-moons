package i18n

// US-19: security hardening (script approvals, serve socket folder, publish --into).
func init() {
	add(map[string]string{
		"couldn't clear the approvals of %s: %v":                                                            "não foi possível limpar as aprovações de %s: %v",
		"It declares these MCP server commands (each asks before it first starts):":                         "Ele declara estes comandos de servidor MCP (cada um pede aprovação antes de iniciar pela primeira vez):",
		"MCP server %s not started: %s":                                                                     "servidor MCP %s não iniciado: %s",
		"MCP server %s changed since you approved it. Start it (`%s`)? Tab to answer, then y = yes, n = no": "O servidor MCP %s mudou desde que você o aprovou. Iniciá-lo (`%s`)? Tab para responder, depois y = sim, n = não",
		"Start MCP server %s (`%s`)? Tab to answer, then y = yes, n = no":                                   "Iniciar o servidor MCP %s (`%s`)? Tab para responder, depois y = sim, n = não",
		"Send this moon's conversation and LOCAL_API_KEY to %s? Tab to answer, then y = yes, n = no":        "Enviar a conversa deste moon e a LOCAL_API_KEY para %s? Tab para responder, depois y = sim, n = não",
		"MCP server %s approved": "servidor MCP %s aprovado",
		"MCP server %s declined": "servidor MCP %s recusado",
		"endpoint %s approved":   "endpoint %s aprovado",
		"the endpoint isn't local and the operator hasn't approved it": "o endpoint não é local e o operador não o aprovou",
		"%s: %v":            "%s: %v",
		"%s has no address": "%s não tem endereço",
		"refused: %s resolves to %s, which isn't a local or private address":            "recusado: %s resolve para %s, que não é um endereço local ou privado",
		"%s isn't local; it is used only after you approve it on the moon's first turn": "%s não é local; só é usado depois que você aprová-lo no primeiro turno do moon",
		"endpoint %s declined":                                                                "endpoint %s recusado",
		"the socket folder %s is not a real folder":                                           "a pasta do socket %s não é uma pasta de verdade",
		"the socket folder %s belongs to another user":                                        "a pasta do socket %s pertence a outro usuário",
		"can't make the socket folder %s private: %v":                                         "não deu para tornar privada a pasta do socket %s: %v",
		"%s is in the way and is not a socket left by moons; remove it yourself":              "%s está no caminho e não é um socket deixado pelo moons; remova-o você mesmo",
		"with --into: copy files that look like secrets (.env, keys, credentials) too":        "com --into: copiar também arquivos que parecem segredos (.env, chaves, credenciais)",
		"%s holds files that look like secrets: %s; remove them or pass --allow-secret-files": "%s tem arquivos que parecem segredos: %s; remova-os ou passe --allow-secret-files",
		"(+%d chars hidden)": "(+%d caracteres ocultos)",
		"%s is a link or not a real folder; refusing to write through it":  "%s é um link ou não é uma pasta de verdade; recusando escrever por ele",
		"%s is a link or not a regular file; refusing to write through it": "%s é um link ou não é um arquivo comum; recusando escrever por ele",
	})
}
