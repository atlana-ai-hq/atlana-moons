package i18n

func init() {
	add(map[string]string{
		"install Claude Code (https://claude.com/claude-code), or use an API key": "instale o Claude Code (https://claude.com/claude-code) ou use uma chave de API",
		"`claude --version` failed: %v":                                           "`claude --version` falhou: %v",
		"claude %s or newer is needed; update it with `claude update`":            "é preciso o claude %s ou mais novo; atualize com `claude update`",
		"run `claude` and log in, then retry":                                     "rode `claude` e faça login, depois tente de novo",
		"unexpected output from `claude auth status`":                             "saída inesperada de `claude auth status`",
	})
}
