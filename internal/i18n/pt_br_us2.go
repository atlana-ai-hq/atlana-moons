package i18n

// Messages added by US-2 (grok, opencode and API keys).
func init() {
	add(map[string]string{
		"%s exited: %v: %s":                                                           "o %s terminou: %v: %s",
		"%s ended without a result":                                                   "o %s terminou sem um resultado",
		"install the Grok CLI, or use an API key":                                     "instale a CLI do Grok ou use uma chave de API",
		"`grok --version` failed: %v":                                                 "`grok --version` falhou: %v",
		"unexpected output from `grok --version`":                                     "saída inesperada de `grok --version`",
		"no messages to send":                                                         "não há mensagens para enviar",
		"unexpected output from grok: %.120s":                                         "saída inesperada do grok: %.120s",
		"install opencode (https://opencode.ai), or use an API key":                   "instale o opencode (https://opencode.ai) ou use uma chave de API",
		"`opencode --version` failed: %v":                                             "`opencode --version` falhou: %v",
		"`opencode providers list` failed: %v":                                        "`opencode providers list` falhou: %v",
		"unexpected output from `opencode providers list`":                            "saída inesperada de `opencode providers list`",
		"run `opencode providers login`, then retry":                                  "rode `opencode providers login` e tente de novo",
		"unexpected output from opencode: %.120s":                                     "saída inesperada do opencode: %.120s",
		"skipping %s: provider %s with auth %s isn't supported yet":                   "ignorando %s: o provedor %s com autenticação %s ainda não é suportado",
		"%s API key (input is hidden): ":                                              "chave de API de %s (a digitação fica oculta): ",
		"%s rejected the key: %s":                                                     "%s recusou a chave: %s",
		"API keys need a keychain; use subscription mode":                             "chaves de API precisam de um chaveiro do sistema; use o modo assinatura",
		"can't read the key: %v":                                                      "não foi possível ler a chave: %v",
		"enter and save an API key for a provider (anthropic, xai, openai, gemini or openrouter)": "digita e salva uma chave de API de um provedor (anthropic, xai, openai, gemini ou openrouter)",
		"no %s API key: run `moons login --api-key %s`":                               "sem chave de API de %s: rode `moons login --api-key %s`",
		"no API-key driver for %q (known: %s)":                                        "nenhum driver de chave de API para %q (conhecidos: %s)",
		"no key entered":                                                              "nenhuma chave digitada",
		"run `moons login --api-key %s`, or set %s":                                   "rode `moons login --api-key %s` ou defina %s",
		"the %s API key works and is saved in the OS keychain":                        "a chave de API de %s funciona e foi salva no chaveiro do sistema",
		"the %s stream ended early":                                                   "o stream de %s terminou antes da hora",
		"unexpected output from %s: %.120s":                                           "saída inesperada de %s: %.120s",
		"grok failed: %.200s":                                                         "o grok falhou: %.200s",
	})
}
