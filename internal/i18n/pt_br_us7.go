package i18n

// US-7: channels (internal/bus) and the channel tab and slash commands (internal/tui).
func init() {
	add(map[string]string{
		"%s isn't a member of %s": "%s não é membro de %s",
		"%s joined %s":            "%s entrou em %s",
		"Channels":                "Canais",
		"channel %s isn't declared in moons.yaml":                     "o canal %s não está declarado no moons.yaml",
		"empty command; try /channel #name or /invite @moon #channel": "comando vazio; tente /channel #nome ou /invite @moon #canal",
		"members: %d":                   "membros: %d",
		"members: %s":                   "membros: %s",
		"no messages yet":               "nenhuma mensagem ainda",
		"no such channel":               "canal inexistente",
		"no such moon":                  "moon inexistente",
		"none":                          "nenhum",
		"not a member of the channel":   "não é membro do canal",
		"not a slash command":           "não é um comando de barra",
		"there is no moon named %s":     "não há moon chamado %s",
		"unclosed quote in the command": "aspas não fechadas no comando",
		"unknown command /%s":           "comando desconhecido /%s",
		"usage: %s":                     "uso: %s",
	})
}
