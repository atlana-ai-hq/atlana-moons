package i18n

// US-40: approving or rejecting a finished task.
func init() {
	add(map[string]string{
		"note": "nota",
		"text": "texto",

		"the task's folder %s has changes that aren't committed (%d): %s. Removing the folder would delete them. /reject the task so it commits them, or take them out of there yourself":                          "a pasta da tarefa %s tem mudanças sem commit (%d): %s. Remover a pasta as apagaria. Use /reject para a tarefa fazer o commit delas, ou tire-as de lá você mesmo",
		"the task's folder %s is at commit %s, which its branch %s doesn't have. Removing the folder could lose it. /reject the task so it brings that work to its branch, or check out the branch there yourself": "a pasta da tarefa %s está no commit %s, que o branch dela %s não tem. Remover a pasta poderia perdê-lo. Use /reject para a tarefa levar esse trabalho ao branch, ou faça checkout do branch lá você mesmo",
		"%s has uncommitted changes; commit or stash them, then /approve again":                "%s tem mudanças sem commit; faça commit ou stash delas e depois /approve de novo",
		"%s has untracked files the merge would overwrite: %s; move them, then /approve again": "%s tem arquivos não rastreados que o merge sobrescreveria: %s; mova-os e depois /approve de novo",
		"HEAD is detached in the project folder; check out a branch, then /approve again":      "o HEAD está destacado na pasta do projeto; faça checkout de um branch e depois /approve de novo",
		"task branch conflicts with %s in: %s; nothing was merged":                             "o branch da tarefa conflita com %s em: %s; nada foi mesclado",
		"git merge failed, nothing was merged: %v":                                             "o git merge falhou, nada foi mesclado: %v",
		"the merge stopped and couldn't be aborted: %v; run git merge --abort":                 "o merge parou e não pôde ser abortado: %v; rode git merge --abort",
		"merged, but the task's worktree or branch is still there: %v":                         "mesclado, mas a worktree ou o branch da tarefa continua lá: %v",
		"the branch %s is gone":                                                                   "o branch %s não existe mais",
		"the task has the conflict as its next prompt":                                            "a tarefa recebeu o conflito como próximo pedido",
		"the answer wasn't logged: %v":                                                            "a resposta não foi registrada: %v",
		"merge task %s (%s): %s":                                                                  "merge da tarefa %s (%s): %s",
		"nothing to approve":                                                                      "nada para aprovar",
		"nothing to approve for task %s":                                                          "nada para aprovar na tarefa %s",
		"say what to change: /reject <text>":                                                      "diga o que mudar: /reject <texto>",
		"task %s is paused; /resume it first":                                                     "a tarefa %s está pausada; dê /resume antes",
		"task %s is %s; only a reported task can be approved or rejected":                         "a tarefa %s está %s; só uma tarefa com relatório pode ser aprovada ou recusada",
		"merging task %s…":                                                                        "fazendo o merge da tarefa %s…",
		"task %s is merged into %s (%s); its worktree and branch are removed":                     "a tarefa %s foi mesclada em %s (%s); a worktree e o branch dela foram removidos",
		"task %s is approved; it changed nothing, so nothing was merged":                          "a tarefa %s foi aprovada; ela não mudou nada, então nada foi mesclado",
		"task %s is back at work with what you said":                                              "a tarefa %s voltou ao trabalho com o que você disse",
		"/edit changes a group proposal; to change a task's work, /reject it with what to change": "/edit muda uma proposta de grupo; para mudar o trabalho de uma tarefa, dê /reject com o que mudar",
		"a group proposal takes no text: /approve, /edit or /reject":                              "uma proposta de grupo não leva texto: /approve, /edit ou /reject",

		"/approve %s merges it into your branch; /reject %s <text> sends it back with what to change.": "/approve %s faz o merge no seu branch; /reject %s <texto> a devolve com o que mudar.",
		"task %s isn't waiting for an answer": "a tarefa %s não está esperando uma resposta",

		"Merging this task's branch %s into %s conflicts in: %s. Nothing was merged. Merge %s into this branch (git merge %s) and resolve the conflicts. The other side is approved work: keep its changes as well as yours, so both intents survive. Drop part of it only if it truly contradicts your task, and then say in your report exactly what you dropped and why. Report again when done.": "O merge do branch desta tarefa %s em %s conflita em: %s. Nada foi mesclado. Faça o merge de %s neste branch (git merge %s) e resolva os conflitos. O outro lado é trabalho aprovado: mantenha as mudanças dele junto com as suas, para que as duas intenções sobrevivam. Descarte parte dele só se contradisser de fato a sua tarefa, e então diga no relatório exatamente o que descartou e por quê. Relate de novo quando terminar.",
	})
}
