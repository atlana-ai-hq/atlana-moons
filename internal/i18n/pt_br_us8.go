package i18n

// US-8: groups (internal/group) and the group tab and commands (internal/tui).
func init() {
	add(map[string]string{
		"Closed by you.": "Encerrado por você.",
		"Every member failed in a row; the group stopped.": "Todos os membros falharam em sequência; o grupo parou.",
		"Groups": "Grupos",
		"Moons take turns in a group; use /close, /extend or /resume here.": "Os moons se revezam no grupo; aqui use /close, /extend ou /resume.",
		"Resolved: %s": "Resolvido: %s",
		"The group reached its limit. Type /extend [turns] to continue or /close to end it.":    "O grupo atingiu o limite. Digite /extend [turnos] para continuar ou /close para encerrar.",
		"This group was open when moons stopped. Type /resume to continue or /close to end it.": "Este grupo estava aberto quando o moons parou. Digite /resume para continuar ou /close para encerrar.",
		"a group needs a topic":            "um grupo precisa de um tema",
		"a group needs at least two moons": "um grupo precisa de pelo menos dois moons",
		"group":                            "grupo",
		"groups aren't available":          "grupos não estão disponíveis",
		"limit reached":                    "limite atingido",
		"no such group":                    "grupo inexistente",
		"open (paused)":                    "aberto (pausado)",
		"select a group first":             "selecione um grupo primeiro",
		"the group isn't open":             "o grupo não está aberto",
		"there is no such moon":            "esse moon não existe",
		"too many arguments":               "argumentos demais",
		"turn %d%s · tokens %d%s":          "turno %d%s · tokens %d%s",
		// group statuses, translated through i18n.T(string(status))
		"open":    "aberto",
		"closing": "encerrando",
		"closed":  "encerrado",
		"failed":  "falhou",
	})
}
