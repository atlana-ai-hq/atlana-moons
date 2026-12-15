package i18n

// US-53: an AI agent sets up moons (moons init, moons doctor).
func init() {
	add(map[string]string{
		// moons doctor
		"moons %s":         "moons %s",
		"not found":        "não encontrado",
		"providers:":       "provedores:",
		"usable":           "utilizável",
		"not usable":       "não utilizável",
		"project: %s (%s)": "projeto: %s (%s)",

		// moons init
		"the team spec to write (see schema/team.schema.json)": "a spec do time a escrever (veja schema/team.schema.json)",
		"replace moons.yaml and moons that already exist":      "substitui o moons.yaml e os moons que já existem",
		"check the team and list the files, writing nothing":   "verifica o time e lista os arquivos, sem escrever nada",
		"name the team spec with --team <file>":                "informe a spec do time com --team <arquivo>",
		"nothing was written":                                  "nada foi escrito",
		"wrote":                                                "escrito",
		"would write":                                          "escreveria",
		"started a git repository here":                        "um repositório git foi iniciado aqui",
		"next: %s":                                             "próximo passo: %s",
		"%s (%s) isn't usable here; run `moons login %s` or pick another provider": "%s (%s) não está utilizável aqui; rode `moons login %s` ou escolha outro provedor",
		"moons.yaml already exists; add --force to replace it":                     "moons.yaml já existe; adicione --force para substituí-lo",
		"moon %s already exists; add --force to replace it":                        "o moon %s já existe; adicione --force para substituí-lo",
		"git isn't available": "o git não está disponível",
		"run `moons`, then /distribute to start the plan's ready streams": "rode `moons` e depois /distribute para iniciar os streams prontos do plano",
		"run `moons`, then /goal <what to build> for %s":                  "rode `moons` e depois /goal <o que construir> para %s",
		"run `moons` and open a moon's chat":                              "rode `moons` e abra o chat de um moon",

		// team spec
		"%s appears twice":                                              "%s aparece duas vezes",
		"a local moon needs an endpoint":                                "um moon local precisa de um endpoint",
		"endpoint is only for provider local":                           "endpoint é só para o provedor local",
		"channel %s isn't declared in the team's channels":              "o canal %s não está declarado nos canais do time",
		"%s isn't an orchestrator of this team":                         "%s não é um orquestrador deste time",
		"name the default orchestrator when the team has more than one": "informe o orquestrador padrão quando o time tiver mais de um",
	})
}
