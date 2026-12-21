package i18n

// Saved runs (docs/adr/0003-saved-runs.md).
func init() {
	add(map[string]string{
		"more: --input '{\"run\":\"%s\",\"log\":%v,\"offset\":%d}'": "mais: --input '{\"run\":\"%s\",\"log\":%v,\"offset\":%d}'",
		"saved as %s":                                                         "salvo como %s",
		"this run wasn't saved: %s":                                           "esta execução não foi salva: %s",
		"this project keeps no runs":                                          "este projeto não guarda execuções",
		"the saved result is cut":                                             "o resultado salvo está cortado",
		"the saved raw output is cut":                                         "a saída bruta salva está cortada",
		"run %s made no raw output":                                           "a execução %s não gerou saída bruta",
		"page through a saved run's result or raw output":                     "pagina o resultado ou a saída bruta de uma execução salva",
		"sum up saved runs and say whether the evidence is complete":          "resume execuções salvas e diz se a evidência está completa",
		"there is no saved run %s in this project; old ones are removed":      "não há execução salva %s neste projeto; as antigas são removidas",
		"the saved run %s is too old to count; run the operation again":       "a execução salva %s é antiga demais para valer; rode a operação de novo",
		"the saved run %s was changed or comes from another project":          "a execução salva %s foi alterada ou vem de outro projeto",
		"the saved run %s can't be read":                                      "a execução salva %s não pode ser lida",
		"run must be a run's ID, and offset can't be negative":                "run deve ser o ID de uma execução, e offset não pode ser negativo",
		"runs must be 1 to %d different run IDs, separated by spaces":         "runs deve ter de 1 a %d IDs de execução diferentes, separados por espaços",
		"no full run of %s is among these":                                    "não há uma execução completa de %s entre estas",
		"%d problem(s) in these runs":                                         "%d problema(s) nestas execuções",
		"the evidence isn't complete: %d problem(s)":                          "a evidência não está completa: %d problema(s)",
		"this run isn't about the same project or task":                       "esta execução não é sobre o mesmo projeto ou tarefa",
		"the files changed since this run; run it again":                      "os arquivos mudaram desde esta execução; rode-a de novo",
		"this run was made by another version of the operation; run it again": "esta execução foi feita por outra versão da operação; rode-a de novo",
		"this run doesn't say which state of the files it is about":           "esta execução não diz sobre qual estado dos arquivos ela é",
	})
}
