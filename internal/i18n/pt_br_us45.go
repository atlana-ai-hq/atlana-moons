package i18n

// US-45: the orchestrator adds a watcher and gets its alerts.
func init() {
	add(map[string]string{
		"the orchestrator %s has no moon file":                                          "o orquestrador %s não tem arquivo de moon",
		"%s added the watcher %s (read only); it watches the tasks started from now on": "%s criou o watcher %s (só leitura); ele vigia as tarefas iniciadas a partir de agora",
		"watcher: %s (%s) on task %s, step %d of goal %s; %s was told":                  "watcher: %s (%s) na tarefa %s, passo %d da meta %s; %s foi avisado",
	})
}
