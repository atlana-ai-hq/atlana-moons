package i18n

// A task's full report (mission-control US-4).
func init() {
	add(map[string]string{
		"%d bytes":                      "%d bytes",
		"Full report":                   "Relatório completo",
		"The task hasn't reported yet.": "A tarefa ainda não entregou um relatório.",
		"The task is working again. This is its last report.":                                                                                                "A tarefa voltou a trabalhar. Este é o último relatório dela.",
		"The task reported again. This is the new report, from its start.":                                                                                   "A tarefa entregou outro relatório. Este é o novo, desde o começo.",
		"The task ran on %s and only the shortened report is here: its middle may be missing. Ask in the task's chat for the rest.":                          "A tarefa rodou em %s e só o relatório encurtado está aqui: pode faltar o meio. Peça o resto no chat da tarefa.",
		"The task's log doesn't have this report, so this is the shortened one moons keeps: its middle may be missing. Ask in the task's chat for the rest.": "O registro da tarefa não tem este relatório, então este é o encurtado que o moons guarda: pode faltar o meio. Peça o resto no chat da tarefa.",
		"this session can't read task reports":                                                                                                               "esta sessão não consegue ler relatórios de tarefas",
	})
}
