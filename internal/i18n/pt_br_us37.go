package i18n

// US-37: what a moon may change (access).
func init() {
	add(map[string]string{
		"invalid access: use read, ask or write, or leave it out":                 "access inválido: use read, ask ou write, ou deixe de fora",
		"`access: write` is only for a worker, not a %s; use read or ask":         "`access: write` é só para um worker, não para um %s; use read ou ask",
		"a %s may only read: use `access: read` or leave it out":                  "um %s só pode ler: use `access: read` ou deixe de fora",
		"%s can't do `access: %s`; use a subscription of %s, or leave access out": "%s não faz `access: %s`; use uma assinatura de %s, ou deixe access de fora",
		"`access: %s` works only through a subscription CLI (%s), not auth %s":    "`access: %s` só funciona pela CLI de uma assinatura (%s), não com auth %s",
		"unknown access %q": "access desconhecido %q",
		"codex can't do `access: %s`; use read or write": "o codex não faz `access: %s`; use read ou write",
		"Access":                            "Acesso",
		"what may it change? ↑/↓ to choose": "o que ele pode mudar? ↑/↓ para escolher",
		"read":                              "read",
		"ask":                               "ask",
		"write":                             "write",
		"none":                              "nenhum",
		"reads files in its folder; changes nothing":                                   "lê arquivos da sua pasta; não muda nada",
		"may edit files and run commands, asking you first each time":                  "pode editar arquivos e rodar comandos, perguntando antes a cada vez",
		"edits files in its worktree without asking; commands are still asked":         "edita arquivos na sua worktree sem perguntar; comandos ainda são perguntados",
		"chat and MCP tools only, as before":                                           "só chat e ferramentas MCP, como antes",
		"what it may change: read, ask or write; empty keeps file and shell tools off": "o que ele pode mudar: read, ask ou write; vazio deixa as ferramentas de arquivo e shell desligadas",
		"NAME\tSOURCE\tROLE\tACCESS\tPROVIDER\tSTATUS":                                 "NOME\tORIGEM\tPAPEL\tACESSO\tPROVEDOR\tESTADO",
		"ACCESS -: set access: to let it change files (read, ask or write)":            "ACESSO -: defina access: para deixar ele mudar arquivos (read, ask ou write)",
		"%s: access %s (it may use the provider's file and shell tools)":               "%s: access %s (pode usar as ferramentas de arquivo e shell do provider)",
		"%s: --access is read, ask or write":                                           "%s: --access é read, ask ou write",
	})
}
