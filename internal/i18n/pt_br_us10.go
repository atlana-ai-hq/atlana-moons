package i18n

// US-10: the new-moon wizard (`moons new` and /new).
func init() {
	add(map[string]string{
		"%s already exists. Overwrite it? [y] yes · [n] pick another name": "%s já existe. Sobrescrever? [y] sim · [n] escolher outro nome",
		"%s isn't connected: run `moons login %s`":                         "%s não está conectado: rode `moons login %s`",
		"Enter next · Shift+Tab back · Esc cancel":                         "Enter avança · Shift+Tab volta · Esc cancela",
		"Enter writes the file · Shift+Tab back · Esc cancel":              "Enter grava o arquivo · Shift+Tab volta · Esc cancela",
		"New moon · %d/%d %s":                                              "Novo moon · %d/%d %s",
		"No moon was created.":                                             "Nenhum moon foi criado.",
		"Wrote %s.":                                                        "%s gravado.",
		"a moon with that name already exists":                             "já existe um moon com esse nome",
		"create the moon in the global folder instead of ./.moons":         "cria o moon na pasta global em vez de ./.moons",
		"creating moons isn't available here":                              "criar moons não está disponível aqui",
		"no provider is available":                                         "nenhum provedor disponível",
		"not connected":                                                    "não conectado",
		"say in one line what this moon is for":                            "diga em uma linha para que serve este moon",
		"the moon isn't valid: %s":                                         "o moon não é válido: %s",
		"type a number of tokens, or leave it empty for no limit":          "digite um número de tokens, ou deixe vazio para sem limite",
		"use 2-41 lowercase letters, digits and dashes, starting with a letter or digit": "use de 2 a 41 letras minúsculas, dígitos e hífens, começando com letra ou dígito",
		"create a moon with a short wizard":                                              "cria um moon com um assistente curto",

		// step titles and hints (stepTitles, stepHelp)
		"Name":     "Nome",
		"Provider": "Provedor",
		"Model":    "Modelo",
		"Purpose":  "Propósito",
		"Tasks":    "Tarefas",
		"Channels": "Canais",
		"Budget":   "Orçamento",
		"Review":   "Revisão",
		"lowercase, digits and dashes, e.g. moon-ui":                          "minúsculas, dígitos e hífens, ex.: moon-ui",
		"leave empty to use the provider's default":                           "deixe vazio para usar o padrão do provedor",
		"one line: what this moon is for":                                     "uma linha: para que serve este moon",
		"what it does, separated by ;":                                        "o que ele faz, separado por ;",
		"name at least one task":                                              "cite pelo menos uma tarefa",
		"max tokens per session; empty means no limit":                        "máximo de tokens por sessão; vazio é sem limite",
		"Space picks; none is fine":                                           "Espaço marca; nenhum também serve",
		"a disconnected provider can be picked; log in before using the moon": "dá para escolher um provedor desconectado; faça login antes de usar o moon",
	})
}
