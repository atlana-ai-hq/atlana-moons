package i18n

// US-31: a role when creating a moon.
func init() {
	add(map[string]string{
		"Role": "Papel",
		"a role limits the moon to its job; ↑/↓ to choose": "um papel limita o moon ao trabalho dele; ↑/↓ para escolher",
		"worker":       "worker",
		"orchestrator": "orchestrator",
		"watcher":      "watcher",
		"no role":      "sem papel",
		"does the work; writes only in its own worktree":             "faz o trabalho; só escreve no próprio worktree",
		"hands out streams and checks the results":                   "distribui os streams e confere os resultados",
		"watches the other moons and pauses one that leaks a secret": "vigia os outros moons e pausa o que vazar um segredo",
		"no limits, as before roles":                                 "sem limites, como antes dos papéis",
		"worker, orchestrator or watcher; empty sets no role":        "worker, orchestrator ou watcher; vazio não define papel",
		"%s: --role is worker, orchestrator or watcher":              "%s: --role é worker, orchestrator ou watcher",
	})
}
