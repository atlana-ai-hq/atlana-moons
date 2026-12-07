package i18n

// US-13: the token usage report (`moons usage` and /usage).
func init() {
	add(map[string]string{
		"only usage since a duration (7d, 12h) or a date (2026-11-30)":                 "só o uso desde uma duração (7d, 12h) ou uma data (2026-11-30)",
		"group rows by moon, channel, group or model":                                  "agrupa as linhas por moon, canal, grupo ou modelo",
		"--by must be moon, channel, group or model, not %q":                           "--by deve ser moon, channel, group ou model, não %q",
		"--since must be a duration like 7d or 12h, or a date like 2026-11-30, not %q": "--since deve ser uma duração como 7d ou 12h, ou uma data como 2026-11-30, não %q",
		"no token usage recorded yet":                                                  "nenhum uso de tokens registrado ainda",
		"total":                                                                        "total",
		"CACHED is input the provider read from its cache; it is not in TOKENS.":       "CACHE é a entrada que o provedor leu do cache dele; não entra em TOKENS.",
		"A moon's row includes its group turns and channel summary refreshes.":         "A linha de um moon inclui seus turnos em grupos e as atualizações de resumo dos canais.",
		"CHANNEL\tIN\tCACHED\tOUT\tTOKENS\tCOST":                                       "CANAL\tENTRADA\tCACHE\tSAÍDA\tTOKENS\tCUSTO",
		"GROUP\tIN\tCACHED\tOUT\tTOKENS\tCOST":                                         "GRUPO\tENTRADA\tCACHE\tSAÍDA\tTOKENS\tCUSTO",
		"MOON\tIN\tCACHED\tOUT\tTOKENS\tCOST":                                          "MOON\tENTRADA\tCACHE\tSAÍDA\tTOKENS\tCUSTO",
		"usage reports aren't available":                                               "relatórios de uso não estão disponíveis",
		"Tokens by channel":                                                            "Tokens por canal",
		"Tokens by group":                                                              "Tokens por grupo",
		"Tokens by moon, groups and channels included":                                 "Tokens por moon, com grupos e canais",
		"%s: %d tokens (%d in / %d out)":                                               "%s: %d tokens (%d entrada / %d saída)",
	})
}
