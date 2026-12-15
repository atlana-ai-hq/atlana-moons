package i18n

// US-52: more than one orchestrator, and sub-goals.
func init() {
	add(map[string]string{
		// moon files
		"orchestrator.default is %s, which isn't a valid orchestrator": "orchestrator.default é %s, que não é um orquestrador válido",

		// the app
		"%s is an orchestrator; a step needs another moon":          "%s é um orquestrador; um passo precisa de outro moon",
		"%s isn't an orchestrator; the orchestrators are: %s":       "%s não é um orquestrador; os orquestradores são: %s",
		"the orchestrator %s isn't running":                         "o orquestrador %s não está rodando",
		"none":                                                      "nenhum",
		"give an orchestrator a goal; it proposes a plan":           "dá uma meta a um orquestrador; ele propõe um plano",
		"--to needs an orchestrator's name, like --to backend-lead": "--to precisa do nome de um orquestrador, como --to backend-lead",
		"goal %s (%s)":                                              "meta %s (%s)",
		"orchestrator":                                              "orquestrador",
	})
}
