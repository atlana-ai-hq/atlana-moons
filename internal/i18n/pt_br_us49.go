package i18n

// US-49: limits on delegated work.
func init() {
	add(map[string]string{
		"stream %s is ready and waits for a working task to report (tasks.max_running)":                              "o stream %s está pronto e espera uma tarefa em andamento relatar (tasks.max_running)",
		"%d tasks are working, the most tasks.max_running allows; wait for one to report, or raise it in moons.yaml": "%d tarefas estão trabalhando, o máximo que tasks.max_running permite; espere uma relatar, ou aumente o limite no moons.yaml",
	})
}
