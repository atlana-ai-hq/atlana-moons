package i18n

// US-28: the watcher, alerts and pauses.
func init() {
	add(map[string]string{
		"can't read the alerts: %v":                               "não foi possível ler os alertas: %v",
		"%s is paused; run `moons resume %s` to let it go on":     "%s está pausado; rode `moons resume %s` para ele continuar",
		"%s is paused: %s; run `moons resume %s` to let it go on": "%s está pausado: %s; rode `moons resume %s` para ele continuar",
		"its reply":                         "na resposta dele",
		"your message":                      "na sua mensagem",
		"a script's output":                 "na saída de um script",
		"a call to %s":                      "em uma chamada a %s",
		"the result of %s":                  "no resultado de %s",
		"%d of the budget's %d tokens used": "%d dos %d tokens do orçamento usados",
		"more than %d tokens in one turn":   "mais de %d tokens em um turno",
		"%s in %s":                          "%s %s",
		"possible %s in %s":                 "possível %s %s",
		"dangerous command (%s) in %s":      "comando perigoso (%s) %s",
		"failing tests in %s":               "testes falhando %s",
		"watcher: %s (%s)":                  "watcher: %s (%s)",
		"can't save the pause, so it ends when moons restarts: %v": "não foi possível salvar a pausa, então ela termina quando o moons reiniciar: %v",
		"can't save the alert: %v":                                 "não foi possível salvar o alerta: %v",
		"watcher: %s. %s is paused. Replace that key: the provider may already have it. Then run `moons resume %s`": "watcher: %s. %s está pausado. Troque essa chave: o provedor pode já ter ela. Depois rode `moons resume %s`",
		"usage: moons pause <moon>":       "uso: moons pause <moon>",
		"usage: moons resume <moon>":      "uso: moons resume <moon>",
		"can't pause %s: %v":              "não foi possível pausar %s: %v",
		"can't resume %s: %v":             "não foi possível retomar %s: %v",
		"%s can go on; send it a message": "%s pode continuar; mande uma mensagem",
		"%s isn't paused":                 "%s não está pausado",
		"no moon named %s":                "nenhum moon chamado %s",
		"Last alerts:":                    "Últimos alertas:",
	})
}
