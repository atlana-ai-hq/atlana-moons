package i18n

// US-44: the orchestrator proposes a new moon.
func init() {
	add(map[string]string{
		"a moon named %s exists already; /edit to pick another name":                                                      "já existe um moon chamado %s; use /edit para escolher outro nome",
		"the moon files don't load; run `moons validate`":                                                                 "os arquivos de moon não carregam; rode `moons validate`",
		"moons can't write moon files here":                                                                               "o moons não consegue escrever arquivos de moon aqui",
		"/edit opens the wizard; the moon is created when it is written":                                                  "o /edit abre o assistente; o moon é criado quando for escrito",
		"%s proposes a new moon @%s (%s, %s, access %s): %s":                                                              "%s propõe um novo moon @%s (%s, %s, acesso %s): %s",
		"a moon named %s exists already: /approve opens the wizard on the name":                                           "já existe um moon chamado %s: o /approve abre o assistente no nome",
		"/approve opens the new-moon wizard with it; /edit opens it at the first step; /reject <text> turns it down.":     "/approve abre o assistente de novo moon com ele; /edit abre no primeiro passo; /reject <texto> recusa.",
		"the wizard runs where the moon files are: /edit from the server's terminal, or /approve to write it as proposed": "o assistente roda onde ficam os arquivos de moon: use /edit no terminal do servidor, ou /approve para escrevê-lo como proposto",
		"a moon named %s exists already; pick another name":                                                               "já existe um moon chamado %s; escolha outro nome",
		"moon not created; %s has what you said":                                                                          "moon não criado; %s recebeu o que você disse",
		"moon %s created; %s goes on":                                                                                     "moon %s criado; %s continua",
	})
}
