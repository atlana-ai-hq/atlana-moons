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
		"attached to %s": "conectado a %s",
	})
}
