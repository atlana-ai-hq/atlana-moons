package i18n

// US-39: following tasks: the sidebar, reports, /cancel, /discard, restore.
func init() {
	add(map[string]string{
		"working":  "trabalhando",
		"reported": "com relatório",
		"task":     "tarefa",

		"cancel a task; its branch keeps the work":                                "cancela uma tarefa; o branch dela guarda o trabalho",
		"delete a cancelled task's branch, worktree and chat":                     "apaga o branch, a worktree e o chat de uma tarefa cancelada",
		"cancelling task %s…":                                                     "cancelando a tarefa %s…",
		"task %s is cancelled; its branch %s keeps its work. /discard deletes it": "a tarefa %s foi cancelada; o branch %s guarda o trabalho dela. /discard o apaga",
		"task %s is discarded: its branch, worktree and chat are deleted":         "a tarefa %s foi descartada: o branch, a worktree e o chat dela foram apagados",
		"task %s is %s; cancel it first with /cancel":                             "a tarefa %s está %s; cancele-a antes com /cancel",
		"tasks aren't available in this session":                                  "tarefas não estão disponíveis nesta sessão",
		"name one task, or run the command in the task's chat":                    "indique uma tarefa, ou rode o comando no chat da tarefa",
		"open a task's chat, or name the task: /cancel t_…":                       "abra o chat de uma tarefa, ou indique a tarefa: /cancel t_…",
		"there is no task %s":                                                     "não há tarefa %s",

		"task %s (%s) reported:":             "a tarefa %s (%s) relatou:",
		"task %s (%s) failed: %s":            "a tarefa %s (%s) falhou: %s",
		"commit %s on %s · %d files: %s":     "commit %s em %s · %d arquivos: %s",
		"no files changed":                   "nenhum arquivo mudou",
		"moons restarted":                    "o moons reiniciou",
		"can't read the moon of task %s: %v": "não foi possível ler o moon da tarefa %s: %v",
	})
}
