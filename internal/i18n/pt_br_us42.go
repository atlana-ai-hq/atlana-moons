package i18n

// US-42: the orchestrator's goals and plans.
func init() {
	add(map[string]string{
		// moon files
		"a project has one orchestrator, and %s is it; make this moon a worker or remove it":                            "um projeto tem um orquestrador, e é %s; faça deste moon um worker ou remova-o",
		"%s runs on %s (auth %s), which can't call tools; an orchestrator needs a subscription of %s, or a local model": "%s roda em %s (auth %s), que não chama ferramentas; um orquestrador precisa de uma assinatura de %s, ou de um modelo local",

		// the app
		"orchestrator-mcp needs --socket": "orchestrator-mcp precisa de --socket",
		"this project has no orchestrator; create one with `moons new` (role orchestrator, on a claude or openai subscription)": "este projeto não tem orquestrador; crie um com `moons new` (papel orchestrator, numa assinatura claude ou openai)",
		"can't open the orchestrator's tools: %v":           "não foi possível abrir as ferramentas do orquestrador: %v",
		"the orchestrator %s isn't running: %v":             "o orquestrador %s não está rodando: %v",
		"%s is the orchestrator; a step needs another moon": "%s é o orquestrador; um passo precisa de outro moon",
		"goals aren't available in this session":            "metas não estão disponíveis nesta sessão",

		// plans
		"a plan has 1 to %d steps, not %d": "um plano tem de 1 a %d passos, não %d",
		"step %d has no title":             "o passo %d não tem título",
		"step %d has no prompt":            "o passo %d não tem prompt",
		"step %d names no template":        "o passo %d não indica um template",
		"step %d: %v":                      "passo %d: %v",
		"goal %s is stored":                "a meta %s foi guardada",
		"the orchestrator stopped waiting; its request is withdrawn": "o orquestrador parou de esperar; o pedido dele foi retirado",
		"say why, so the orchestrator can do better: /reject <text>": "diga o porquê, para o orquestrador fazer melhor: /reject <texto>",

		// the TUI
		"give the orchestrator a goal; it proposes a plan":                                                                 "dá uma meta ao orquestrador; ele propõe um plano",
		"orchestrator_missing: %s isn't running in this session":                                                           "orchestrator_missing: %s não está rodando nesta sessão",
		"%s proposes a plan of %d steps:":                                                                                  "%s propõe um plano de %d passos:",
		"/approve stores it as a goal; /edit lets you change the steps; /reject <text> sends it back with what to change.": "/approve guarda como meta; /edit deixa você mudar os passos; /reject <texto> devolve com o que mudar.",
		"plan approved: goal %s is stored, and %s goes on":                                                                 "plano aprovado: a meta %s foi guardada, e %s continua",
		"edited plan approved: goal %s is stored, and %s goes on":                                                          "plano editado aprovado: a meta %s foi guardada, e %s continua",
		"plan rejected; %s has what you said":                                                                              "plano recusado; %s recebeu o que você disse",
		"Edit the steps, one per line as `n. template | title | prompt`, and send them. /approve or /reject still answer the plan as it was.": "Edite os passos, um por linha como `n. template | título | prompt`, e envie. /approve ou /reject ainda respondem o plano como estava.",
		"step %d: write it as `n. template | title | prompt`":                                    "passo %d: escreva como `n. template | título | prompt`",
		"the plan has no steps; /reject <text> turns it down":                                    "o plano não tem passos; /reject <texto> recusa",
		"approve a plan, merge a finished task, or open the group a moon proposed":               "aprova um plano, faz o merge de uma tarefa pronta, ou abre o grupo que um moon propôs",
		"change a proposed plan or group before approving it":                                    "muda um plano ou grupo proposto antes de aprovar",
		"send a plan or a finished task back with what to change, or turn down a proposed group": "devolve um plano ou uma tarefa pronta com o que mudar, ou recusa um grupo proposto",
	})
}
