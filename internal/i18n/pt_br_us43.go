package i18n

// US-43: the orchestrator delegates its goal step by step.
func init() {
	add(map[string]string{
		// goals
		"there is no goal %s":   "não existe a meta %s",
		"goal %s isn't stopped": "a meta %s não está parada",
		"/approve-rest answers a delegation; a plan takes /approve, /edit or /reject":             "/approve-rest responde a uma delegação; um plano aceita /approve, /edit ou /reject",
		"/edit changes a plan or a group; to change a delegation, /reject it with what to change": "/edit muda um plano ou um grupo; para mudar uma delegação, use /reject com o que mudar",
		"step %d (%s) is delegated to %s as task %s; the rest of goal %s is approved":             "o passo %d (%s) foi delegado a %s como a tarefa %s; o resto da meta %s está aprovado",
		"task %s started":     "a tarefa %s começou",
		"the rest of goal %s": "o resto da meta %s",
		"goal %s is stopped: step %d was rejected or failed %d times. Tell %s what to do, then /resume %s.": "a meta %s parou: o passo %d foi rejeitado ou falhou %d vezes. Diga a %s o que fazer e depois use /resume %s.",
		"goal %s is done: all %d steps are approved":                                                        "a meta %s está concluída: os %d passos foram aprovados",

		// the TUI
		"approve the orchestrator's delegation and the rest of its goal": "aprova a delegação do orquestrador e o resto da meta",
		"%s asks to delegate step %d of goal %s to @%s: %s":              "%s pede para delegar o passo %d da meta %s a @%s: %s",
		"(changed from the plan)":                                        "(mudou em relação ao plano)",
		"/approve starts the task; /approve-rest also approves the goal's later steps; /reject <text> sends it back with what to change.": "/approve inicia a tarefa; /approve-rest também aprova os próximos passos da meta; /reject <texto> devolve com o que mudar.",
		"step approved, with the rest of goal %s; %s goes on":                                                                             "passo aprovado, com o resto da meta %s; %s continua",
		"step approved; %s goes on":           "passo aprovado; %s continua",
		"step rejected; %s has what you said": "passo rejeitado; %s recebeu o que você disse",
		"goal %s goes on":                     "a meta %s continua",
		"no delegation waits; /approve-rest answers the orchestrator's delegate request": "nenhuma delegação espera; /approve-rest responde ao pedido de delegação do orquestrador",
	})
}
