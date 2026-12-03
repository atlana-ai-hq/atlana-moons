package i18n

// US-13: group turns and channel summaries count against each moon's budget.
func init() {
	add(map[string]string{
		"%s's budget reached": "orçamento de %s atingido",
		"%s used its token budget. Type /budget <n> on %s or /extend [turns] to continue, or /close to end the group.": "%s usou seu orçamento de tokens. Digite /budget <n> em %s ou /extend [turnos] para continuar, ou /close para encerrar o grupo.",
	})
}
