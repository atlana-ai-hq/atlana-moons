package i18n

// Ecosystem US-2: Moons execution safety and durable task lifecycle.
func init() {
	add(map[string]string{
		"the branch %s moved since the task reported (%s, now %s); nothing was merged. /reject it so the task reports what it has now": "o branch %s mudou desde o relatório da tarefa (%s, agora %s); nada foi mesclado. Use /reject para que a tarefa relate o que tem agora",
		"%s already exists on %s at another commit; nothing was pushed":                                                                "%s já existe em %s em outro commit; nada foi enviado",
		"%s is already pushed, but gh couldn't list its PRs: %v":                                                                       "%s já foi enviado, mas o gh não conseguiu listar os PRs dele: %v",
		"found the PR for %s, opened before moons stopped":                                                                             "PR de %s encontrado, aberto antes de o moons parar",
		"moons restarted after merging this task as %s, before recording it; /approve records that merge, nothing is merged again":     "o moons reiniciou depois de mesclar esta tarefa como %s, antes de registrar isso; /approve registra essa mesclagem, nada é mesclado de novo",
		"task %s was merged as %s before moons stopped; auto-approve leaves recording it to you: /approve":                             "a tarefa %s foi mesclada como %s antes de o moons parar; a aprovação automática deixa o registro com você: /approve",
		"the task was already merged as %s before moons stopped; recorded, nothing merged again":                                       "a tarefa já tinha sido mesclada como %s antes de o moons parar; registrado, nada foi mesclado de novo",
		"the branch %s has commits after the merged one; it was kept":                                                                  "o branch %s tem commits depois do que foi mesclado; ele foi mantido",
		"another merge is in progress in the project folder; nothing of this task was merged: %v":                                      "outra mesclagem está em andamento na pasta do projeto; nada desta tarefa foi mesclado: %v",
	})
}
