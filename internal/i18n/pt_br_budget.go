package i18n

// Deterministic-first US-4: budgets.
func init() {
	add(map[string]string{
		"  breaker open since %s: %s; /budget project resume lets calls go on":                                              "  disjuntor aberto desde %s: %s; /budget project resume deixa as chamadas seguirem",
		"  budget.json can't be read (%s): no model calls until /budget project reset":                                      "  o budget.json não pode ser lido (%s): nenhuma chamada de modelo até /budget project reset",
		"  calls %d of %s, %d running":                                                                                      "  chamadas %d de %s, %d em andamento",
		"  tokens %d of %s (%d estimated)":                                                                                  "  tokens %d de %s (%d estimados)",
		"%d calls in a row were rate limited":                                                                               "%d chamadas seguidas foram limitadas por taxa",
		"%s the project's budget? Type yes or no: ":                                                                         "%s o budget do projeto? Digite sim ou não: ",
		"The task's budget is used (%d / %d tokens). Type /budget <n> to raise it and resume, or /budget end to stop here.": "O budget da tarefa acabou (%d / %d tokens). Digite /budget <n> para aumentá-lo e continuar, ou /budget end para parar aqui.",
		"a budget is raised, reset or resumed by a person: run this on a terminal, or use /budget project in moons":         "um budget é aumentado, zerado ou retomado por uma pessoa: rode isto num terminal, ou use /budget project no moons",
		"budget.json isn't a budget file":                                                                                   "o budget.json não é um arquivo de budget",
		"budgets aren't available in this session":                                                                          "budgets não estão disponíveis nesta sessão",
		"goal %s can't be read: %v":                                                                                         "o objetivo %s não pode ser lido: %v",
		"goal %s used %d of its %d tokens; /resume %s --budget raises it":                                                   "o objetivo %s usou %d de seus %d tokens; /resume %s --budget o aumenta",
		"no cap": "sem limite",
		"no model calls: %s; a person resumes with /budget project resume": "nenhuma chamada de modelo: %s; uma pessoa retoma com /budget project resume",
		"project budget since %s:":                           "budget do projeto desde %s:",
		"the breaker isn't open":                             "o disjuntor não está aberto",
		"the new budget must be above what the project used": "o novo budget deve ficar acima do que o projeto usou",
		"the project made %d of its %d model calls; a person raises it with /budget project raise": "o projeto fez %d de suas %d chamadas de modelo; uma pessoa aumenta com /budget project raise",
		"the project used %d of its %d tokens; a person raises it with /budget project raise":      "o projeto usou %d de seus %d tokens; uma pessoa aumenta com /budget project raise",
		"the project's budget can't be read (%s); a person resets it with /budget project reset":   "o budget do projeto não pode ser lido (%s); uma pessoa o zera com /budget project reset",
		"the project's budget can't be read; reset it first with /budget project reset":            "o budget do projeto não pode ser lido; zere-o antes com /budget project reset",
		"the task used %d of its %d tokens":                                                        "a tarefa usou %d de seus %d tokens",
		"usage: moons budget [status] | raise <tokens> [calls] | reset | resume":                   "uso: moons budget [status] | raise <tokens> [chamadas] | reset | resume",
		"usage: /budget project [status] | raise <tokens> [calls] | reset | resume":                "uso: /budget project [status] | raise <tokens> [chamadas] | reset | resume",
		"raise the token budget (or end the session at it); project for the project's budget":      "aumenta o budget de tokens (ou encerra a sessão nele); project para o budget do projeto",
	})
}
