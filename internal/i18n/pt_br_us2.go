package i18n

// Messages added by US-2 (grok, opencode and API keys).
func init() {
	add(map[string]string{
		"%s exited: %v: %s":                                         "o %s terminou: %v: %s",
		"%s ended without a result":                                 "o %s terminou sem um resultado",
		"install the Grok CLI, or use an API key":                   "instale a CLI do Grok ou use uma chave de API",
		"`grok --version` failed: %v":                               "`grok --version` falhou: %v",
		"unexpected output from `grok --version`":                   "saída inesperada de `grok --version`",
		"no messages to send":                                       "não há mensagens para enviar",
		"unexpected output from grok: %.120s":                       "saída inesperada do grok: %.120s",
		"install opencode (https://opencode.ai), or use an API key": "instale o opencode (https://opencode.ai) ou use uma chave de API",
		"`opencode --version` failed: %v":                           "`opencode --version` falhou: %v",
		"`opencode providers list` failed: %v":                      "`opencode providers list` falhou: %v",
		"unexpected output from `opencode providers list`":          "saída inesperada de `opencode providers list`",
		"run `opencode providers login`, then retry":                "rode `opencode providers login` e tente de novo",
		"unexpected output from opencode: %.120s":                   "saída inesperada do opencode: %.120s",
		"skipping %s: provider %s with auth %s isn't supported yet": "ignorando %s: o provedor %s com autenticação %s ainda não é suportado",
	})
}
