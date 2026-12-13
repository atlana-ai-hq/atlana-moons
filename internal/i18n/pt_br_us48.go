package i18n

// US-48: moons tasks on the command line.
func init() {
	add(map[string]string{
		"also list approved, cancelled and failed tasks": "lista também as tarefas aprovadas, canceladas e com falha",
		"no tasks":                            "nenhuma tarefa",
		"ID\tMOON\tSTATUS\tBRANCH\tAGE\tFROM": "ID\tMOON\tESTADO\tBRANCH\tIDADE\tORIGEM",
		"usage: moons tasks [--all] [--json] | show <id> [--json] | log <id> | prune [--older-than 30d] [--dry-run] | approve <id> [note] | reject <id> <text> | cancel <id> | discard <id> | resume <id> | resolve <id> [@moon]": "uso: moons tasks [--all] [--json] | show <id> [--json] | log <id> | prune [--older-than 30d] [--dry-run] | approve <id> [nota] | reject <id> <texto> | cancel <id> | discard <id> | resume <id> | resolve <id> [@moon]",
		"goal %s":                    "meta %s",
		"usage: moons tasks %s <id>": "uso: moons tasks %s <id>",
		"task":                       "tarefa",
		"moon":                       "moon",
		"status":                     "estado",
		"branch":                     "branch",
		"from":                       "origem",
		"started":                    "início",
		"commits":                    "commits",
		"Prompt:":                    "Prompt:",
		"Report:":                    "Relatório:",
		"only tasks that ended before this (30d, 12h, or a date)":                                        "só tarefas que terminaram antes disso (30d, 12h ou uma data)",
		"only show what would be removed":                                                                "só mostra o que seria apagado",
		"--older-than must be a duration like 30d or 12h, or a date like 2026-11-30, not %q":             "--older-than precisa ser uma duração como 30d ou 12h, ou uma data como 2026-11-30, não %q",
		"moons serve is running for this project; stop it before pruning, or use --dry-run":              "o moons serve está rodando para este projeto; pare-o antes de limpar, ou use --dry-run",
		"would remove %s (%s, %s)":                                                                       "apagaria %s (%s, %s)",
		"removed %s (%s, %s)":                                                                            "apagou %s (%s, %s)",
		"nothing to prune":                                                                               "nada para limpar",
		"no moons serve is running for this project; open moons and use /%s there, or start moons serve": "nenhum moons serve está rodando para este projeto; abra o moons e use /%s lá, ou inicie o moons serve",
		"task %s is sent back with your feedback":                                                        "a tarefa %s voltou com o seu retorno",
		"task %s is cancelled; its branch stays":                                                         "a tarefa %s foi cancelada; o branch dela fica",
		"task %s is discarded":                                                                           "a tarefa %s foi descartada",
		"task %s is resumed":                                                                             "a tarefa %s foi retomada",
	})
}
