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

func init() {
	add(map[string]string{
		"there is no worker %s; add it to moons.yaml workers:":                                              "não há worker %s; adicione-o em workers: no moons.yaml",
		"%s uses an API key; a remote task runs only on the worker's own subscription CLI or a local model": "%s usa uma chave de API; uma tarefa remota só roda no CLI de assinatura do worker ou num modelo local",
		"%s on %s": "%s em %s",
		"worker host %q must be an ssh destination: letters, digits and . _ @ : / -, not starting with -": "o host de worker %q deve ser um destino ssh: letras, dígitos e . _ @ : / -, sem começar com -",
		"worker repo %q must be a git remote name: letters, digits and . _ / -, not starting with -":      "o repo de worker %q deve ser o nome de um remoto git: letras, dígitos e . _ / -, sem começar com -",
		"worker %s is listed twice":                                              "o worker %s aparece duas vezes",
		"remote workers aren't available in this session":                        "workers remotos não estão disponíveis nesta sessão",
		"invalid worker %q":                                                      "worker inválido %q",
		"task %s is %s; only a failed remote task can be retried":                "a tarefa %s está %s; só uma tarefa remota que falhou pode ser tentada de novo",
		"can't reach worker %s: %v":                                              "não foi possível alcançar o worker %s: %v",
		"task %s isn't connected to %s; `moons tasks resume %s` starts it again": "a tarefa %s não está conectada a %s; `moons tasks resume %s` a inicia de novo",
		"worker %s: %s":                                                          "worker %s: %s",
		"lost task %s on %s: %s. Its branch keeps what was pushed; `moons tasks resume %s` starts it again": "a tarefa %s em %s se perdeu: %s. O branch dela guarda o que foi enviado; `moons tasks resume %s` a inicia de novo",
		"a secret in the changes of task %s on %s: %s":                                                      "um segredo nas mudanças da tarefa %s em %s: %s",
		"a secret":                          "um segredo",
		"%s in what task %s pushed from %s": "%s no que a tarefa %s enviou de %s",
		"watcher: %s; nothing was merged. Reject the task, or remove the secret from %s and rotate it": "watcher: %s; nada foi mesclado. Rejeite a tarefa, ou remova o segredo de %s e troque-o",
		"starting a task of %s on %s…":              "iniciando uma tarefa de %s em %s…",
		"there is no git remote %s in this project": "não há remoto git %s neste projeto",
		"commit %s isn't on %s yet, so the worker can't start from it; push your branch first (git push %s)": "o commit %s ainda não está em %s, então o worker não pode começar dele; envie seu branch antes (git push %s)",
		"can't fetch %s from %s: %v": "não foi possível buscar %s de %s: %v",
		"%s on %s is at %s, but the worker last pushed %s; nothing was merged": "%s em %s está em %s, mas o worker enviou por último %s; nada foi mesclado",

		"the connection to the server was lost; if the server still runs, its work goes on: attach again to see it": "a conexão com o servidor caiu; se o servidor ainda estiver rodando, o trabalho dele continua: conecte de novo para ver",
	})
}
