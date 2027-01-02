package i18n

// Steps across repositories that an orchestrator does (US-57).
func init() {
	add(map[string]string{
		"%d of %d steps": "%d de %d passos",
		"%s is a %s; a step needs a worker or an orchestrator":                              "%s é %s; um passo precisa de um worker ou de um orquestrador",
		"(an orchestrator: it proposes a plan first, and you approve it)":                   "(um orquestrador: ele propõe um plano antes, e você aprova)",
		"a step of it was rejected or failed twice; tell its orchestrator what to do":       "um passo dele foi rejeitado ou falhou duas vezes; diga ao orquestrador o que fazer",
		"goal %s is stopped: moons started again. To go on: moons workspace goal resume %s": "o goal %s parou: o moons foi iniciado de novo. Para continuar: moons workspace goal resume %s",
		"goal %s isn't a step of a workspace goal":                                          "o goal %s não é um passo de um goal do workspace",
		"goal %s was already started":                                                       "o goal %s já foi iniciado",
		"goal %s, a step of workspace goal %s: %s":                                          "goal %s, um passo do goal %s do workspace: %s",
		"it can't be told what %s merged":                                                   "não dá para saber que merge %s fez",
		"it was stopped":                                                                    "foi parado",
		"its goal isn't there any more":                                                     "o goal dele não existe mais",
		"its plan comes first, and waits for you":                                           "o plano vem antes, e espera por você",
		"moons started again":                                                               "o moons foi iniciado de novo",
		"questions waiting for your answer: %d. Answer them with: moons workspace open":     "perguntas esperando sua resposta: %d. Responda com: moons workspace open",
		"this server can't do that; start the workspace again with this version of moons":   "este servidor não faz isso; inicie o workspace de novo com esta versão do moons",
		"workspace goal %s":                                                                 "goal %s do workspace",
	})
}
