package i18n

// US-6: scripts and token budget.
func init() {
	add(map[string]string{
		"script %s not run: %s":                 "script %s não rodou: %s",
		"script %s timed out after %s":          "script %s estourou o tempo após %s",
		"script %s failed with exit %d":         "script %s falhou com saída %d",
		"script %s ran in %s":                   "script %s rodou em %s",
		"script %s declined":                    "script %s recusado",
		"script %s approved":                    "script %s aprovado",
		"Run script %s (`%s`)? y = yes, n = no": "Rodar o script %s (`%s`)? y = sim, n = não",
		"Script %s changed since you approved it. Run it (`%s`)? y = yes, n = no": "O script %s mudou desde que você o aprovou. Rodar (`%s`)? y = sim, n = não",
	})
}
