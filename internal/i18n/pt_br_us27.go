package i18n

// US-27: distributing the plan's streams.
func init() {
	add(map[string]string{
		"can't open the plan folder: %v":                        "não foi possível abrir a pasta do plano: %v",
		"can't read plan.yml: %v":                               "não foi possível ler o plan.yml: %v",
		"plan layout version %d isn't supported (version 2 is)": "a versão %d do layout do plano não é suportada (a 2 é)",
		"can't read the stories: %v":                            "não foi possível ler as histórias: %v",
		"no \"Depends on\" line":                                "sem a linha \"Depends on\"",
		"%s isn't a plan file, or is too big":                   "%s não é um arquivo do plano, ou é grande demais",
		"%s isn't on branch %s, so its work may be elsewhere":   "%s não está no branch %s, então o trabalho pode estar em outro lugar",
		"branch %s has no commits yet":                          "o branch %s ainda não tem commits",
		"branch %s isn't merged into the project's current branch. If you squashed or rebased it, tick its tasks in the plan and run `moons roles release %s`": "o branch %s não foi mesclado no branch atual do projeto. Se você fez squash ou rebase, marque as tarefas dele no plano e rode `moons roles release %s`",
		"can't read .moons/state/%s: %v": "não foi possível ler .moons/state/%s: %v",
		"the worktree is gone, but stream %s couldn't be recorded as done (%v); tick its tasks in the plan":                                           "o worktree foi removido, mas não deu para registrar o stream %s como concluído (%v); marque as tarefas dele no plano",
		"usage: moons roles assign <moon> --stream <id> | distribute [--dry-run] | integrate <moon> | done <moon> | release <moon> | status [--json]": "uso: moons roles assign <moon> --stream <id> | distribute [--dry-run] | integrate <moon> | done <moon> | release <moon> | status [--json]",
		"usage: moons roles done <moon>":            "uso: moons roles done <moon>",
		"usage: moons roles distribute [--dry-run]": "uso: moons roles distribute [--dry-run]",
		"stream %s is done; %s is free":             "stream %s concluído; %s está livre",
		"only show who would get what":              "só mostra quem receberia o quê",
		"a project needs exactly one valid moon with `role: orchestrator` to distribute streams; it has %d": "o projeto precisa de exatamente um moon válido com `role: orchestrator` para distribuir streams; ele tem %d",
		"no plan found; point .atlana/plan at its folder":                                                   "nenhum plano encontrado; aponte .atlana/plan para a pasta dele",
		"%s would get stream %s: %s":                                                                        "%s receberia o stream %s: %s",
		"%s got stream %s: %s (branch %s)":                                                                  "%s recebeu o stream %s: %s (branch %s)",
		"nothing was assigned":                                                                              "nada foi atribuído",
		"send each of these workers a message to start; the stream's plan is in its prompt":                 "mande uma mensagem a cada um desses workers para começar; o plano do stream está no prompt dele",
		"stream %s is ready and waits for a free worker (no_free_worker)":                                   "o stream %s está pronto e espera um worker livre (no_free_worker)",
		"stream %s waits for %s":                                                                            "o stream %s espera por %s",
		"stream %s is blocked: moons can't read its dependency: %s":                                         "o stream %s está bloqueado: o moons não consegue ler a dependência dele: %s",
		"STREAM\tSTATUS\tWORKER\tBRANCH\tWORKTREE":                                                          "STREAM\tSTATUS\tWORKER\tBRANCH\tWORKTREE",
		"%d stream(s) done":                                                                                 "%d stream(s) concluído(s)",
		"assigned":                                                                                          "atribuído",
		"queued":                                                                                            "na fila",
		"waiting":                                                                                           "esperando",
		"blocked":                                                                                           "bloqueado",
	})
}
