package i18n

// US-41: --auto-approve.
func init() {
	add(map[string]string{
		"answer every approval yes for this run":                                                "responde sim a toda aprovação nesta execução",
		"--auto-approve works with moons and moons serve, not %s":                               "--auto-approve funciona com moons e moons serve, não com %s",
		"attach can't turn on --auto-approve: start the server with moons serve --auto-approve": "o attach não liga o --auto-approve: inicie o servidor com moons serve --auto-approve",
		"usage: moons serve [--root dir] [--auto-approve]":                                      "uso: moons serve [--root pasta] [--auto-approve]",
		"auto-approve on":                        "auto-approve ligado",
		"auto-approved: %s %s":                   "aprovado automaticamente: %s %s",
		"not merged: %v. It waits for /approve.": "sem merge: %v. Ela espera um /approve.",
		"task %s's merge conflicted %d times in a row; auto-approve leaves it to you: /approve, /reject or /resolve": "o merge da tarefa %s conflitou %d vezes seguidas; o auto-approve deixa com você: /approve, /reject ou /resolve",
	})
}
