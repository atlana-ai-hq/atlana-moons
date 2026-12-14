package i18n

// US-33: workers on another machine.
func init() {
	add(map[string]string{
		"%s uses an API key; a remote task runs only on this host's own subscription CLI or a local model": "%s usa uma chave de API; uma tarefa remota só roda no CLI de assinatura deste host ou num modelo local",
		"a remote task may only push %s, not %q":                                                           "uma tarefa remota só pode enviar %s, não %q",
		"a secret in the task's changes: nothing was committed or pushed":                                  "um segredo nas mudanças da tarefa: nada foi commitado nem enviado",
		"can't clone the repository: %v":                                                                   "não foi possível clonar o repositório: %v",
		"can't push %s: %v":                                                                                "não foi possível enviar %s: %v",
		"commit %s isn't on the remote: %v":                                                                "o commit %s não está no remoto: %v",
		"expected a task, got %q":                                                                          "esperava uma tarefa, veio %q",
		"invalid base commit %q":                                                                           "commit base inválido %q",
		"invalid commit to resume from %q":                                                                 "commit de retomada inválido %q",
		"invalid moon name %q":                                                                             "nome de moon inválido %q",
		"invalid repository URL %q":                                                                        "URL de repositório inválida %q",
		"refused %s: a remote task can't ask for permission":                                               "%s recusado: uma tarefa remota não pode pedir permissão",
		"task %s can't start here: it needs its own branch %s and to be working":                           "a tarefa %s não pode começar aqui: ela precisa do próprio branch %s e estar em andamento",
		"task-run needs the task on stdin":                                                                 "o task-run precisa da tarefa na entrada padrão",
		"the connection closed":                                                                            "a conexão fechou",
		"the task failed":                                                                                  "a tarefa falhou",
		"the task was cancelled":                                                                           "a tarefa foi cancelada",
		"there is no moon named %s on this host: commit it in the project's .moons or add it to this host's global moons": "não há moon chamado %s neste host: commite-o no .moons do projeto ou adicione-o aos moons globais deste host",
		"unexpected %s message: %v":                                                "mensagem %s inesperada: %v",
		"unexpected line from the other side: %v":                                  "linha inesperada do outro lado: %v",
		"usage: moons task-run (started by moons over ssh; reads a task on stdin)": "uso: moons task-run (iniciado pelo moons via ssh; lê uma tarefa da entrada padrão)",
	})
}
