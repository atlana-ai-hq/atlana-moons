package i18n

// US-30: roles in the app.
func init() {
	add(map[string]string{
		"paused (you)":                        "pausado (por você)",
		"paused (watcher)":                    "pausado (pelo watcher)",
		"%s is paused; /resume lets it go on": "%s está pausado; /resume deixa continuar",
		"the watcher paused %s. Replace the key first: the provider may already have it. Then run /resume %s again": "o watcher pausou %s. Troque a chave antes: o provedor pode já ter recebido. Depois rode /resume %s de novo",
		"roles aren't available in this session": "papéis não estão disponíveis nesta sessão",
		"select a moon first":                    "selecione um moon primeiro",
		"usage: /pause [moon] or /resume [moon]": "uso: /pause [moon] ou /resume [moon]",
		"no alerts":                              "nenhum alerta",
		"last %d alert(s):":                      "últimos %d alerta(s):",
		"paused":                                 "pausado",
		"alerted":                                "só alerta",
		"resume a paused moon, or the group in a group view": "retoma um moon pausado, ou o grupo na tela de um grupo",
		"pause a moon":                     "pausa um moon",
		"show the watcher's latest alerts": "mostra os últimos alertas do watcher",
	})
}
