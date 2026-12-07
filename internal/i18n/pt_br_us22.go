package i18n

// US-22: backup models.
func init() {
	add(map[string]string{
		"%s: %s → trying %s": "%s: %s → tentando %s",
		"%s: skipping fallback.%d: provider %s with auth %s isn't supported yet": "%s: ignorando fallback.%d: o provedor %s com auth %s ainda não é suportado",
		"Models tried: %s.":                                                 "Modelos tentados: %s.",
		"`fallback:` must be a list of backup models":                       "`fallback:` deve ser uma lista de modelos reserva",
		"at most %d backup models":                                          "no máximo %d modelos reserva",
		"each backup model is a map with provider, auth, model or endpoint": "cada modelo reserva é um mapa com provider, auth, model ou endpoint",
		"must be a string":                                                  "deve ser um texto",
		"must be an http:// or https:// URL":                                "deve ser uma URL http:// ou https://",
		"same as fallback.%d":                                               "igual a fallback.%d",
		"same as the moon's own model":                                      "igual ao modelo da própria lua",
		"unknown auth %q":                                                   "auth desconhecido %q",
		"unknown field %q":                                                  "campo desconhecido %q",
		"unknown provider %q":                                               "provedor desconhecido %q",
		"%s (fallback)":                                                     "%s (reserva)",
		"Backup models":                                                     "Modelos reserva",
		"optional, tried when the model fails: provider/model separated by ;, e.g. opencode/ollama/qwen3:8b; claude": "opcional, tentados quando o modelo falha: provider/model separados por ;, ex. opencode/ollama/qwen3:8b; claude",
		"a backup model, provider or provider/model, tried when the model fails; repeat for more":                    "um modelo reserva, provider ou provider/model, tentado quando o modelo falha; repita para mais",
		"backup model %q: unknown provider %q (write provider/model, e.g. opencode/ollama/qwen3:8b)":                 "modelo reserva %q: provedor desconhecido %q (escreva provider/model, ex. opencode/ollama/qwen3:8b)",
		"backup model %q: a local backup needs its endpoint; add it in moon.yaml under fallback":                     "modelo reserva %q: um reserva local precisa do endpoint; adicione-o no moon.yaml em fallback",
		"group rows by moon, channel, group or model":                                                                "agrupa as linhas por moon, canal, grupo ou modelo",
		"MOON · MODEL\tIN\tCACHED\tOUT\tTOKENS\tCOST":                                                                "MOON · MODELO\tENTRADA\tCACHE\tSAÍDA\tTOKENS\tCUSTO",
	})
}
