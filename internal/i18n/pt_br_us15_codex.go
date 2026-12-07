package i18n

// US-15 stream 1: the Codex CLI (codex).
func init() {
	add(map[string]string{
		"install the Codex CLI (codex), or use an API key":                         "instale a CLI do Codex (codex), ou use uma chave de API",
		"`codex --version` failed: %v":                                             "`codex --version` falhou: %v",
		"run `codex login`, then `moons login openai`":                             "rode `codex login`, depois `moons login openai`",
		"replies arrive whole, not streamed":                                       "as respostas chegam inteiras, sem streaming",
		"Its model may be out of quota: run `codex exec \"hi\"` to see the error.": "O modelo pode estar sem cota: rode `codex exec \"hi\"` para ver o erro.",
		"codex ended the turn with an error":                                       "o codex terminou o turno com um erro",
	})
}
