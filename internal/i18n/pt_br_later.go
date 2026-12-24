package i18n

// US-17: Constellations, the shared catalogue of moons and packs.
func init() {
	add(map[string]string{
		"%s from %s is invalid: %s":                "%s de %s é inválido: %s",
		"%s has no %s":                             "%s não tem %s",
		"%s is a moon, not a pack: leave out --to": "%s é um moon, não um pack: tire o --to",
		"%s is a pack: add it to a moon with `moons add %s --to <moon>`": "%s é um pack: adicione-o a um moon com `moons add %s --to <moon>`",
		"%s is listed twice": "%s aparece duas vezes",
		"%s isn't in Constellations; try `moons search %s`": "%s não está no Constellations; tente `moons search %s`",
		"%s isn't valid JSON: %v":                           "%s não é um JSON válido: %v",
		"Install %s (%s) by %s from %s at %s? Its content is untrusted and its scripts will ask before they run. [y/N] ": "Instalar %s (%s) de %s, vindo de %s em %s? O conteúdo não é confiável e os scripts vão pedir aprovação antes de rodar. [s/N] ",
		"Install one with `moons add <name>` (packs: `moons add <name> --to <moon>`).":                                   "Instale um com `moons add <nome>` (packs: `moons add <nome> --to <moon>`).",
		"NAME\tKIND\tDESCRIPTION\tTAGS\tSOURCE":                                                                          "NOME\tTIPO\tDESCRIÇÃO\tTAGS\tORIGEM",
		"Nothing was installed.":                                                                                         "Nada foi instalado.",
		"an unknown author":                                                                                              "um autor desconhecido",
		"can't read Constellations: %v":                                                                                  "não foi possível ler o Constellations: %v",
		"download the Constellations catalogue again":                                                                    "baixa de novo o catálogo do Constellations",
		"install a Constellations entry without asking":                                                                  "instala um item do Constellations sem perguntar",
		"nothing in Constellations matches":                                                                              "nada no Constellations corresponde",
		"offline: using the Constellations catalogue from %s ago":                                                        "offline: usando o catálogo do Constellations de %s atrás",
		"only moons or only packs":                                                                                       "só moons ou só packs",
		"usage: moons add <source|name> [--to moon] [--global] [--force] [--yes]":                                        "uso: moons add <origem|nome> [--to moon] [--global] [--force] [--yes]",
		"usage: moons search [words] [--kind moon|pack] [--json] [--refresh]":                                            "uso: moons search [palavras] [--kind moon|pack] [--json] [--refresh]",
		"where others download it: github:owner/repo//path@ref":                                                          "de onde os outros baixam: github:owner/repo//path@ref",
		"comma-separated tags":                                                                                           "tags separadas por vírgula",
		"the author to show":                                                                                             "o autor a mostrar",
		"usage: moons publish <moon> --source github:owner/repo//path@ref [--tags a,b] [--author name]":                  "uso: moons publish <moon> --source github:owner/repo//path@ref [--tags a,b] [--author nome]",
		"%s doesn't validate; fix it before publishing":                                                                  "%s não passa na validação; corrija antes de publicar",
		"the entry isn't valid for Constellations":                                                                       "o item não é válido para o Constellations",
		"Add this entry to %s in %s with a pull request. Nothing was sent.":                                              "Adicione este item a %s em %s com um pull request. Nada foi enviado.",
		"usage: moons constellations check [constellations.json]":                                                        "uso: moons constellations check [constellations.json]",
		"%s is valid: %d entries":                                                                                        "%s é válido: %d itens",
	})
}

// US-16.
func init() {
	add(map[string]string{
		"attached to %s":    "conectado a %s",
		"%s isn't a folder": "%s não é uma pasta",
		"the project folder (default: the current one)":      "a pasta do projeto (padrão: a atual)",
		"a server already runs for this project (%s)":        "já há um servidor rodando para este projeto (%s)",
		"serving %d moons on %s; attach with `moons attach`": "servindo %d moons em %s; conecte com `moons attach`",
		"server stopped": "servidor parado",
		"unexpected message from the other side: %v":            "mensagem inesperada do outro lado: %v",
		"the connection to the server closed":                   "a conexão com o servidor fechou",
		"the server closed the connection before answering":     "o servidor fechou a conexão antes de responder",
		"unexpected %q from the server":                         "%q inesperado do servidor",
		"another attached terminal denied an approval request":  "outro terminal conectado negou um pedido de aprovação",
		"another attached terminal allowed an approval request": "outro terminal conectado permitiu um pedido de aprovação",
		"the server didn't answer in time":                      "o servidor não respondeu a tempo",
		"expected hello":                                        "esperava hello",
		"bad %s request: %v":                                    "pedido %s inválido: %v",
		"there is no moon %q":                                   "não existe o moon %q",
		"usage isn't available":                                 "o uso não está disponível",
		"unknown request %q":                                    "pedido desconhecido %q",
		"that group proposal was already %s":                    "essa proposta de grupo já foi %s",
	})
}

// US-16 stream 3: attach.
func init() {
	add(map[string]string{
		"the project folder on the server (default: the current one)":                                             "a pasta do projeto no servidor (padrão: a atual)",
		"bridge stdin and stdout to the local server (what ssh runs)":                                             "liga stdin e stdout ao servidor local (o que o ssh roda)",
		"usage: moons attach [user@host] [--root dir] [--ui classic|mission] | moons attach --stdio [--root dir]": "uso: moons attach [usuario@host] [--root pasta] [--ui classic|mission] | moons attach --stdio [--root pasta]",
		"no server runs for this project; start one with `moons serve`":                                           "nenhum servidor roda para este projeto; inicie um com `moons serve`",
		"%q isn't a host (use user@host)":                                                                         "%q não é um host (use usuario@host)",
		"the connection to the server was lost: %v":                                                               "a conexão com o servidor caiu: %v",
		"detached; the server keeps running":                                                                      "desconectado; o servidor continua rodando",
		"ssh isn't installed":                                                                                     "o ssh não está instalado",
		"no server runs for %s on %s; start one there with `moons serve`":                                         "nenhum servidor roda para %s em %s; inicie um lá com `moons serve`",
		"protocol mismatch: this side speaks v%d, the other v%d; upgrade moons on the other side":                 "protocolo incompatível: este lado fala v%d, o outro v%d; atualize o moons do outro lado",
		"protocol mismatch: this side speaks v%d, the other v%d; upgrade moons on this side":                      "protocolo incompatível: este lado fala v%d, o outro v%d; atualize o moons deste lado",
		"leave the server running and close this terminal":                                                        "deixa o servidor rodando e fecha este terminal",
		"this TUI isn't attached to a server; ctrl+c quits":                                                       "esta TUI não está conectada a um servidor; ctrl+c sai",
	})
}

// US-18: team catalogues.
func init() {
	add(map[string]string{
		"offline: using %s from %s ago":            "offline: usando %s de %s atrás",
		"NAME\tKIND\tDESCRIPTION\tTAGS\tCATALOGUE": "NOME\tTIPO\tDESCRIÇÃO\tTAGS\tCATÁLOGO",
		"Install one with `moons add <name>` (packs: `moons add <name> --to <moon>`; a name in several catalogues: owner/repo/name).":   "Instale um com `moons add <nome>` (packs: `moons add <nome> --to <moon>`; um nome em vários catálogos: owner/repo/nome).",
		"a catalogue checkout: copy the moon into its moons/ folder and add the entry":                                                  "um checkout de catálogo: copia o moon para a pasta moons/ dele e adiciona o item",
		"usage: moons publish <moon> (--source github:owner/repo//path@ref | --into <catalogue checkout>) [--tags a,b] [--author name]": "uso: moons publish <moon> (--source github:owner/repo//path@ref | --into <checkout do catálogo>) [--tags a,b] [--author nome]",
		"copied %s into %s and listed it in %s; commit it and open a pull request. Nothing was pushed.":                                 "copiei %s para %s e listei em %s; faça o commit e abra um pull request. Nada foi enviado.",
		"%s is invalid: %s": "%s é inválido: %s",
		"%s is already listed with source %s; change or remove that entry first":                                                                    "%s já está listado com a origem %s; mude ou remova esse item antes",
		"Install %s (%s) by %s from %s at %s, listed in %s? Its content is untrusted; its scripts and MCP servers will ask before they run. [y/N] ": "Instalar %s (%s) de %s, vindo de %s em %s, listado em %s? O conteúdo não é confiável; os scripts e servidores MCP vão pedir aprovação antes de rodar. [s/N] ",
		"source %q must stay inside the catalogue repo":                                                                                             "a origem %q precisa ficar dentro do repo do catálogo",
		"%s is in several catalogues; pick one: %s":                                                                                                 "%s está em vários catálogos; escolha um: %s",
	})
}
