package i18n

// US-47: roles distribute starts tasks from an Atlana plan.
func init() {
	add(map[string]string{
		"streams start as tasks in the running app: open moons and type /distribute, or start moons serve and run this again": "os streams começam como tarefas no app em execução: abra o moons e digite /distribute, ou inicie o moons serve e rode isto de novo",
		"this server can't distribute streams":             "este servidor não distribui streams",
		"%s started on stream %s: %s (task %s, branch %s)": "%s começou no stream %s: %s (tarefa %s, branch %s)",
		"each stream's task runs now; /approve merges it when it reports, and the streams that wait for it become ready": "a tarefa de cada stream já roda; /approve a mescla quando ela relatar, e os streams que esperam por ela ficam prontos",
		"starting the plan's ready streams…": "iniciando os streams prontos do plano…",
		"--dry-run":                          "--dry-run (só simula)",
		"start the plan's ready streams as tasks of the free workers": "inicia os streams prontos do plano como tarefas dos workers livres",
	})
}
