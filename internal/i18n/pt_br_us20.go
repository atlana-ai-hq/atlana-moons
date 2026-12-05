package i18n

// US-20: `moons new <name>` with flags, without the wizard.
func init() {
	add(map[string]string{
		"claude, grok, opencode, openai, gemini, openrouter or local": "claude, grok, opencode, openai, gemini, openrouter ou local",
		"subscription or api_key":                                     "subscription ou api_key",
		"the server URL, only for --provider local":                   "a URL do servidor, só para --provider local",
		"the model; empty uses the provider's default":                "o modelo; vazio usa o padrão do provedor",
		"a task; repeat for more":                                     "uma tarefa; repita para mais",
		"a channel from moons.yaml; repeat for more":                  "um canal do moons.yaml; repita para mais",
		"max tokens per session; 0 means no limit":                    "máximo de tokens por sessão; 0 é sem limite",
		"the context window; 0 uses 100000":                           "a janela de contexto; 0 usa 100000",
		"replace an existing moon.yaml":                               "substituir um moon.yaml existente",
		"print the result as JSON":                                    "mostrar o resultado em JSON",
		"give the moon's name to create it from flags: moons new <name> --provider … --purpose … --task …": "dê o nome do moon para criá-lo com flags: moons new <nome> --provider … --purpose … --task …",
		"--provider is required":                       "--provider é obrigatório",
		"--purpose is required":                        "--purpose é obrigatório",
		"name at least one task with --task":           "dê pelo menos uma tarefa com --task",
		"--endpoint is only for --provider local":      "--endpoint é só para --provider local",
		"--auth is subscription or api_key":            "--auth é subscription ou api_key",
		"token counts can't be negative":               "contagens de tokens não podem ser negativas",
		"%s already exists; add --force to replace it": "%s já existe; use --force para substituí-lo",
		"run `moons login %s` before using it":         "rode `moons login %s` antes de usá-lo",
		"wrote %s":                                     "escrito %s",
	})
}
