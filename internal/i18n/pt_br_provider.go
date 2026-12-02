package i18n

func init() {
	add(map[string]string{
		"install Claude Code (https://claude.com/claude-code), or use an API key": "instale o Claude Code (https://claude.com/claude-code) ou use uma chave de API",
		"`claude --version` failed: %v":                                           "`claude --version` falhou: %v",
		"claude %s or newer is needed; update it with `claude update`":            "é preciso o claude %s ou mais novo; atualize com `claude update`",
		"run `claude` and log in, then retry":                                     "rode `claude` e faça login, depois tente de novo",
		"unexpected output from `claude auth status`":                             "saída inesperada de `claude auth status`",
		"claude exited: %v: %s":                                                   "o claude terminou: %v: %s",
		"claude ended without a result":                                           "o claude terminou sem um resultado",
		"unexpected output from claude: %.120s":                                   "saída inesperada do claude: %.120s",
		"the moon is busy with another turn":                                      "o moon está ocupado com outro turno",
		"the provider returned an empty reply":                                    "o provedor devolveu uma resposta vazia",
		"compaction failed; the turn goes on with the full context":               "a compactação falhou; o turno segue com o contexto completo",
		"compaction failed; the turn goes on with the full context: %v":           "a compactação falhou; o turno segue com o contexto completo: %v",
		"can't write the moon log: %v":                                            "não foi possível gravar o log do moon: %v",
		"can't save the moon state: %v":                                           "não foi possível salvar o estado do moon: %v",
	})
}
