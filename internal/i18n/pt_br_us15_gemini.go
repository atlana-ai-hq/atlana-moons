package i18n

// US-15 stream 2: Gemini API and the Antigravity CLI (agy).
func init() {
	add(map[string]string{
		"Gemini blocked the prompt (%s)":                                                                  "o Gemini bloqueou o prompt (%s)",
		"Gemini stopped the reply (%s)":                                                                   "o Gemini interrompeu a resposta (%s)",
		"install the Antigravity CLI (agy), or use an API key":                                            "instale a CLI do Antigravity (agy), ou use uma chave de API",
		"`agy --version` failed: %v":                                                                      "`agy --version` falhou: %v",
		"run `agy` once and sign in, then `moons login gemini`":                                           "rode `agy` uma vez e entre na conta, depois `moons login gemini`",
		"the conversation is too long to pass to agy; lower context.max_tokens or use the Gemini API key": "a conversa é longa demais para passar ao agy; diminua context.max_tokens ou use a chave de API do Gemini",
		"agy ended with status %s":                                                                        "o agy terminou com o status %s",
	})
}
