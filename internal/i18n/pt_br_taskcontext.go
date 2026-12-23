package i18n

// Deterministic-first US-6: manifest-fed task turns.
func init() {
	add(map[string]string{
		"the manifest isn't about this task":                                         "o manifesto não é desta tarefa",
		"this turn sends the task's whole history: its manifest can't be built (%v)": "este turno envia todo o histórico da tarefa: o manifesto dela não pôde ser montado (%v)",
	})
}
