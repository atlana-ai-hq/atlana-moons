package i18n

// US-6: scripts and token budget.
func init() {
	add(map[string]string{
		"script %s not run: %s":         "script %s não rodou: %s",
		"script %s timed out after %s":  "script %s estourou o tempo após %s",
		"script %s failed with exit %d": "script %s falhou com saída %d",
		"script %s ran in %s":           "script %s rodou em %s",
		"script %s declined":            "script %s recusado",
		"script %s approved":            "script %s aprovado",
		"Run script %s (`%s`)? The approval covers the moon folder only, not files outside it. Tab to answer, then y = yes, n = no":                                   "Rodar o script %s (`%s`)? A aprovação cobre só a pasta do moon, não arquivos fora dela. Tab para responder, depois y = sim, n = não",
		"Script %s changed since you approved it. Run it (`%s`)? The approval covers the moon folder only, not files outside it. Tab to answer, then y = yes, n = no": "O script %s mudou desde que você o aprovou. Rodar (`%s`)? A aprovação cobre só a pasta do moon, não arquivos fora dela. Tab para responder, depois y = sim, n = não",
		"no moon selected": "nenhum moon selecionado",
	})
}

func init() {
	add(map[string]string{
		"the session used %d of its %d tokens":                 "a sessão usou %d dos seus %d tokens",
		"the new budget must be above the tokens already used": "o novo orçamento precisa ser maior que os tokens já usados",
		"the budget was ended":                                 "o orçamento foi encerrado",
		"budget %d / %d":                                       "orçamento %d / %d",
		"this moon has no budget":                              "este moon não tem orçamento",
		"usage: /budget <tokens> or /budget end":               "uso: /budget <tokens> ou /budget end",
		"session ended at its budget; /budget <n> resumes it":  "sessão encerrada no orçamento; /budget <n> a retoma",
		"budget set to %d tokens":                              "orçamento definido em %d tokens",
		"Budget reached (%d / %d tokens). Type /budget <n> to raise it and resume, or /budget end to stop here.": "Orçamento atingido (%d / %d tokens). Digite /budget <n> para aumentá-lo e continuar, ou /budget end para parar aqui.",
		"no moon selected": "nenhum moon selecionado",
	})
}
