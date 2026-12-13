package i18n

// US-38: delegated tasks and /delegate.
func init() {
	add(map[string]string{
		// task records
		"the task needs a prompt":           "a tarefa precisa de um prompt",
		"the prompt is longer than %d KiB":  "o prompt passa de %d KiB",
		"task %s can't go from %s to %s":    "a tarefa %s não pode ir de %s para %s",
		"invalid task id %q":                "id de tarefa inválido %q",
		"no task %s":                        "não há tarefa %s",
		"tasks/%s/task.json is for %s":      "tasks/%s/task.json é de %s",
		"task %s is %s":                     "a tarefa %s está %s",
		"no running task %s":                "não há tarefa %s rodando",
		"task %s is %s; delegate a new one": "a tarefa %s está %s; delegue uma nova",
		"task %s is already %s":             "a tarefa %s já está %s",

		// commits and the secret check
		"can't commit task %s: %v":              "não foi possível fazer commit da tarefa %s: %v",
		"possible %s in the changes of task %s": "possível %s nas mudanças da tarefa %s",
		"%s in the changes of task %s":          "%s nas mudanças da tarefa %s",
		"can't pause task %s: %v":               "não foi possível pausar a tarefa %s: %v",
		"can't save task %s: %v":                "não foi possível salvar a tarefa %s: %v",
		"watcher: %s. Nothing was committed and task %s is paused. Remove the key from %s and replace it: the provider may already have it. Then run `moons resume %s`": "vigia: %s. Nada foi para o commit e a tarefa %s está pausada. Tire a chave de %s e troque-a: o provedor pode já tê-la. Depois rode `moons resume %s`",

		// task worktrees
		"task %s already has a worktree":                                            "a tarefa %s já tem uma worktree",
		"the repository has no commit yet; commit something first":                  "o repositório ainda não tem commit; faça um commit antes",
		"branch %s already exists":                                                  "o branch %s já existe",
		"the project folder isn't in the current commit; commit it first":           "a pasta do projeto não está no commit atual; faça o commit dela antes",
		"the worktree of task %s isn't there":                                       "a worktree da tarefa %s não está lá",
		"task %s has no worktree":                                                   "a tarefa %s não tem worktree",
		"tasks need git %s or newer (%s); update git":                               "tarefas precisam do git %s ou mais novo (%s); atualize o git",
		"tasks need a git repository: run `git init` and commit your project first": "tarefas precisam de um repositório git: rode `git init` e faça o commit do projeto antes",

		// /delegate
		"start a task on a new instance of a moon": "começa uma tarefa numa nova instância de um moon",
		"prompt": "pedido",
		"/delegate works only in the app on this machine, not attached to a session":   "/delegate só funciona no app desta máquina, não conectado a uma sessão",
		"unknown_moon: there is no moon named %s":                                      "unknown_moon: não há moon chamado %s",
		"starting a task of %s…":                                                       "começando uma tarefa de %s…",
		"task %s started; its chat is open":                                            "a tarefa %s começou; o chat dela está aberto",
		"task · %s":                                                                    "tarefa · %s",
		"%s has an invalid moon file (run `moons validate`)":                           "%s tem um arquivo de moon inválido (rode `moons validate`)",
		"%s is a %s, so this task only reads files and reports what it found":          "%s é um %s, então esta tarefa só lê arquivos e conta o que achou",
		"%s has `access: %s`, so this task only reads files and reports what it found": "%s tem `access: %s`, então esta tarefa só lê arquivos e conta o que achou",
		"%s has no access set, so this task can't change files; set `access: ask` or `access: write` in its moon.yaml to let it": "%s não tem access definido, então esta tarefa não pode mudar arquivos; defina `access: ask` ou `access: write` no moon.yaml dele para deixar",
	})
}
