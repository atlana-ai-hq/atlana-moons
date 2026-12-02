package i18n

// US-9: group decision summaries and the read-only group history.
func init() {
	add(map[string]string{
		"Decision summary":   "Resumo da decisão",
		"Read-only history.": "Histórico somente leitura.",
		"The summary failed: %s. The transcript is saved; type /summarize to retry.":      "O resumo falhou: %s. A transcrição está salva; digite /summarize para tentar de novo.",
		"This group is closed; its history is read-only. /summarize retries its summary.": "Este grupo está encerrado; o histórico é somente leitura. /summarize refaz o resumo.",
		"Writing the decision summary…":                                                   "Escrevendo o resumo da decisão…",
		"no summarizer is set":                                                            "nenhum gerador de resumo configurado",
		"the group is still open":                                                         "o grupo ainda está aberto",
		"the summary came back empty":                                                     "o resumo veio vazio",
	})
}
