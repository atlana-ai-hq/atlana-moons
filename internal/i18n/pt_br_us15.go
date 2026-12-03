package i18n

// US-15: OpenAI, Gemini and local model providers.
func init() {
	add(map[string]string{
		"a local moon needs `endpoint:`, the URL of an OpenAI-compatible server (for example http://localhost:11434)": "um moon local precisa de `endpoint:`, a URL de um servidor compatível com a OpenAI (por exemplo http://localhost:11434)",
		"a local moon takes no `auth:`; leave it out":                                                                 "um moon local não usa `auth:`; tire essa linha",
		"`endpoint:` is only for `provider: local`, not %s":                                                           "`endpoint:` é só para `provider: local`, não para %s",
		"`auth: local` is only for `provider: local`, not %s":                                                         "`auth: local` é só para `provider: local`, não para %s",
	})
}
