package i18n

// The card and the toast for what waits (mission-control US-5).
func init() {
	add(map[string]string{
		"Your answer is needed":                            "Sua resposta é necessária",
		"Ready for your review":                            "Pronto para a sua revisão",
		"The task stopped here. Nothing is merged yet.":    "A tarefa parou aqui. Nada foi mesclado ainda.",
		"/approve or /reject <what to change>":             "/approve ou /reject <o que mudar>",
		"Shift+Tab, then Enter, to look · or /approve":     "Shift+Tab e depois Enter para ver · ou /approve",
		"in the chat %s":                                   "no chat %s",
		"m opens Mission":                                  "m abre a Missão",
		"waiting for you":                                  "esperando você",
		"%s is ignored: %v":                                "%s foi ignorado: %v",
		"attention is %q; use pulse, highlight or neutral": "attention é %q; use pulse, highlight ou neutral",
		"%s and %d more":                                   "%s e mais %d",
		"%d more waiting":                                  "mais %d esperando",
	})
}
