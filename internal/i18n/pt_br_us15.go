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

func init() {
	add(map[string]string{
		"no moon uses `provider: local` yet; add one with an `endpoint:` (see `moons new`)": "nenhum moon usa `provider: local` ainda; crie um com `endpoint:` (veja `moons new`)",
		"local · OpenAI-compatible server (local-api)":                                      "local · servidor compatível com a OpenAI (local-api)",
		"%q isn't an http(s) URL":                                                           "%q não é uma URL http(s)",
		"%s isn't a local or private address; use https":                                    "%s não é um endereço local ou privado; use https",
		"%s answered %s":                "%s respondeu %s",
		"%s didn't return a model list": "%s não retornou uma lista de modelos",
		"%s isn't answering; start the server (for example `ollama serve`)": "%s não está respondendo; inicie o servidor (por exemplo `ollama serve`)",
		"no models (pull one first, e.g. `ollama pull llama3.2`)":           "nenhum modelo (baixe um antes, por exemplo `ollama pull llama3.2`)",
		"%d model(s): %s": "%d modelo(s): %s",
		"no model set and %s lists none; set `model:` in moon.yaml": "nenhum modelo definido e %s não lista nenhum; defina `model:` no moon.yaml",
		"%s isn't answering; the moon can still be written":         "%s não está respondendo; o moon pode ser criado mesmo assim",
		"Endpoint": "Endereço",
		"the URL of an OpenAI-compatible server (Ollama, LM Studio, llama.cpp, vLLM)": "a URL de um servidor compatível com a OpenAI (Ollama, LM Studio, llama.cpp, vLLM)",
		"unreachable": "inacessível",
		"local":       "local",
	})
}
