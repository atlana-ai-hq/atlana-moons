package i18n

// US-52: more than one orchestrator, and sub-goals.
func init() {
	add(map[string]string{
		// moon files
		"orchestrator.default is %s, which isn't a valid orchestrator": "orchestrator.default é %s, que não é um orquestrador válido",

		// the app
		"%s isn't an orchestrator; the orchestrators are: %s":       "%s não é um orquestrador; os orquestradores são: %s",
		"the orchestrator %s isn't running":                         "o orquestrador %s não está rodando",
		"none":                                                      "nenhum",
		"give an orchestrator a goal; it proposes a plan":           "dá uma meta a um orquestrador; ele propõe um plano",
		"--to needs an orchestrator's name, like --to backend-lead": "--to precisa do nome de um orquestrador, como --to backend-lead",
		"goal %s (%s)":                                              "meta %s (%s)",
		"orchestrator":                                              "orquestrador",

		"a project needs a valid moon with `role: orchestrator` to distribute streams": "o projeto precisa de um moon válido com `role: orchestrator` para distribuir streams",

		// sub-goals
		"%s is you; a step needs another moon":                                            "%s é você; um passo precisa de outro moon",
		"%s is an orchestrator that isn't running in this session":                        "%s é um orquestrador que não está rodando nesta sessão",
		"step %d (%s) is delegated to %s as sub-goal %s; the rest of goal %s is approved": "o passo %d (%s) foi delegado a %s como submeta %s; o resto da meta %s está aprovado",
		"sub-goal %s started":                                          "submeta %s iniciada",
		"sub-goal %s (%s) is done: step %d of goal %s":                 "submeta %s (%s) concluída: passo %d da meta %s",
		"goal %s is stopped: its parent goal %s stopped":               "a meta %s parou: a meta-mãe %s parou",
		"goal %s is a sub-goal of %s, which is stopped: /resume %s":    "a meta %s é submeta de %s, que está parada: /resume %s",
		"goal %s went back to %s (step %d of goal %s); it can't go on": "a meta %s voltou para %s (passo %d da meta %s); ela não pode continuar",
		"%s gave %s sub-goal %s (from goal %s): %s":                    "%s deu a %s a submeta %s (da meta %s): %s",
		"goal %s is %s already":                                        "a meta %s já está %s",
		"%s proposes a plan of %d steps for sub-goal %s › %s:":         "%s propõe um plano de %d passos para a submeta %s › %s:",
	})
}
