package i18n

func init() {
	add(map[string]string{
		"Message the moon · Enter sends · Alt+Enter new line · Esc cancels": "Mensagem ao moon · Enter envia · Alt+Enter nova linha · Esc cancela",
		"cancelled": "cancelado",
		"context compacted: %d older turns summarized":                             "contexto compactado: %d turnos antigos resumidos",
		"No moons. Create .moons/moons/<name>/moon.yaml and run `moons validate`.": "Nenhum moon. Crie .moons/moons/<nome>/moon.yaml e rode `moons validate`.",
		"you":                   "você",
		"Moons":                 "Moons",
		"ctrl+n/p switch":       "ctrl+n/p troca",
		"←/→ switch":            "←/→ troca",
		"ctrl+c quit":           "ctrl+c sai",
		"tokens %d in / %d out": "tokens %d entrada / %d saída",
		"idle":                  "ocioso",
		"running":               "rodando",
		"waiting_approval":      "aguardando aprovação",
		"budget_exceeded":       "orçamento esgotado",
	})
}
