package i18n

// US-49: limits on delegated work.
func init() {
	add(map[string]string{
		"stream %s is ready and waits for a working task to report (tasks.max_running)":                                                            "o stream %s está pronto e espera uma tarefa em andamento relatar (tasks.max_running)",
		"%d tasks are working, the most tasks.max_running allows; wait for one to report, or raise it in moons.yaml":                               "%d tarefas estão trabalhando, o máximo que tasks.max_running permite; espere uma relatar, ou aumente o limite no moons.yaml",
		"%q isn't a token count: write one like 200000, 200k or 1.5M (at least 1000)":                                                              "%q não é uma contagem de tokens: escreva algo como 200000, 200k ou 1.5M (no mínimo 1000)",
		"goal %s is stopped: its tasks used %s of its %s token budget. A task that runs finishes its turn; /resume %s --budget <tokens> to go on.": "a meta %s parou: as tarefas dela usaram %s do orçamento de %s tokens. Uma tarefa em andamento termina o turno; use /resume %s --budget <tokens> para continuar.",
		"goal %s used %s of its %s token budget: give it more with /resume %s --budget <tokens>":                                                   "a meta %s usou %s do orçamento de %s tokens: dê mais com /resume %s --budget <tokens>",
		"--budget needs a token count, like --budget 200k":                                                                                         "--budget precisa de uma contagem de tokens, como --budget 200k",
		"usage: /resume g_… [--budget <tokens>]":                                                                                                   "uso: /resume g_… [--budget <tokens>]",
		"goal": "meta",
		"%s: %s of %s tokens; stopped at its budget": "%s: %s de %s tokens; parou no orçamento",
		"%s: %s of %s tokens":                        "%s: %s de %s tokens",
		"%s: %s tokens, no budget":                   "%s: %s tokens, sem orçamento",
	})
}
