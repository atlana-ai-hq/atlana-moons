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
	})
}
