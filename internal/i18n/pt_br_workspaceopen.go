package i18n

// The workspace screen (US-57).
func init() {
	add(map[string]string{
		"%d of %d steps": "%d de %d passos",
		"Esc workspace · Enter open · f fleet · m mission · c chats · ? help": "Esc workspace · Enter abre · f frota · m missão · c conversas · ? ajuda",
		"Projects": "Projetos",
		"This list answers nothing. You answer inside the project.": "Esta lista não responde nada. Você responde dentro do projeto.",
		"Waiting for you": "Esperando por você",
		"Workspace":       "Workspace",
		"connecting…":     "conectando…",
		"in a project's Mission or Fleet, come back here": "em Missão ou Frota de um projeto, volta para cá",
		"in a project, come back here from anywhere":      "em um projeto, volta para cá de qualquer lugar",
		"leave this screen; what runs goes on":            "sai desta tela; o que roda continua",
		"left the workspace screen; what runs goes on":    "você saiu da tela do workspace; o que roda continua",
		"moons: %d": "moons: %d",
		"move":      "move",
		"none runs; start one with: moons workspace goal start <file>": "nenhum rodando; inicie um com: moons workspace goal start <arquivo>",
		"not answering; this may be out of date":                       "não responde; isto pode estar desatualizado",
		"nothing":                                                      "nada",
		"open the project of the row, at its question if it has one":   "abre o projeto da linha, na pergunta dela se houver",
		"project %s": "projeto %s",
		"that question in %s doesn't wait any more":                               "aquela pergunta em %s não espera mais",
		"the connection to %s closed; what its moons were doing isn't known here": "a conexão com %s fechou; aqui não dá para saber o que os moons dele faziam",
		"usage: moons workspace open [--root dir]":                                "uso: moons workspace open [--root dir]",
		"waiting for you: %d":                                                     "esperando por você: %d",
		"working: %d":                                                             "trabalhando: %d",
		"↑/↓ move · Enter open · ? keys · q leave (what runs goes on)":            "↑/↓ move · Enter abre · ? teclas · q sai (o que roda continua)",
	})
}
