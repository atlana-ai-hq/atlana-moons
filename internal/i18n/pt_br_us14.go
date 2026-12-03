package i18n

// US-14: moons propose groups; the user approves, edits or rejects them.
func init() {
	add(map[string]string{
		"group proposal dropped": "proposta de grupo descartada",
		"%s proposed a group but isn't in any channel; the proposal was dropped": "%s propôs um grupo mas não está em nenhum canal; a proposta foi descartada",
		"not in %s, left out: %s":                                           "fora de %s, deixados de lado: %s",
		"over the limit of %d proposals per hour":                           "acima do limite de %d propostas por hora",
		"%s's group proposal %q was dropped: over the limit of %d per hour": "%s: a proposta de grupo %q foi descartada: acima do limite de %d por hora",
		"no other member left":                                              "não sobrou outro membro",
		"%s's group proposal %q was dropped: no other member is in %s":      "%s: a proposta de grupo %q foi descartada: nenhum outro membro está em %s",
		"group %q with %s (%s)":                                             "grupo %q com %s (%s)",
		"no group proposal is waiting":                                      "nenhuma proposta de grupo está esperando",
		"%s's group proposal %q was dropped: %s":                            "%s: a proposta de grupo %q foi descartada: %s",
		"%s proposes a group on %q with %s. /approve opens it, /edit lets you change it, /reject turns it down.": "%s propõe um grupo sobre %q com %s. /approve abre, /edit deixa você mudar, /reject recusa.",
		"%d more waiting.":               "mais %d esperando.",
		"pending":                        "pendente",
		"approved":                       "aprovada",
		"rejected":                       "recusada",
		"dropped":                        "descartada",
		"open the group a moon proposed": "abre o grupo que um moon propôs",
		"change a proposed group before opening it": "muda um grupo proposto antes de abri-lo",
		"turn down a proposed group":                "recusa um grupo proposto",
	})
}
