package i18n

// US-34: custom role types.
func init() {
	add(map[string]string{
		"invalid role: use worker, orchestrator, watcher or a role from roles: in moons.yaml, or leave it out for worker": "papel inválido: use worker, orchestrator, watcher ou um papel de roles: no moons.yaml, ou deixe de fora para worker",
		"role name %q must be lowercase letters, digits and dashes, and not worker, orchestrator or watcher":              "o nome de papel %q deve ter letras minúsculas, dígitos e hífens, e não ser worker, orchestrator ou watcher",
		"unknown role %q: use worker, orchestrator or watcher, or a role defined under roles: in moons.yaml":              "papel desconhecido %q: use worker, orchestrator ou watcher, ou um papel definido em roles: no moons.yaml",
		"role %s can only read, but %s doesn't mark tool %s of server %s read_only":                                       "o papel %s só pode ler, mas %s não marca a ferramenta %s do servidor %s como read_only",
		"role %s can only read, but %s doesn't mark script %s read_only":                                                  "o papel %s só pode ler, mas %s não marca o script %s como read_only",
		"a %s moon can't run script %s: its role doesn't list it":                                                         "um moon %s não pode rodar o script %s: o papel dele não o lista",
		"a %s moon can't use tool %s: its role doesn't list it":                                                           "um moon %s não pode usar a ferramenta %s: o papel dele não a lista",
		"a %s moon can't use MCP server %s: its role lists none of its tools":                                             "um moon %s não pode usar o servidor MCP %s: o papel dele não lista nenhuma das ferramentas dele",
	})
}
