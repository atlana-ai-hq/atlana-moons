package i18n

// US-12: the command palette and argument prompts.
func init() {
	add(map[string]string{
		"/%s cancelled":                                        "/%s cancelado",
		"/%s · %s":                                             "/%s · %s",
		"no matching command":                                  "nenhum comando corresponde",
		"pick at least two moons with Space":                   "escolha pelo menos dois moons com Espaço",
		"there is no %s to pick":                               "não há %s para escolher",
		"type it below · Enter confirm · Esc cancel":           "digite abaixo · Enter confirma · Esc cancela",
		"type the %s":                                          "digite %s",
		"↑/↓ choose · Enter confirm · Esc cancel":              "↑/↓ escolhe · Enter confirma · Esc cancela",
		"↑/↓ choose · Enter pick · Tab fill · Esc close":       "↑/↓ escolhe · Enter seleciona · Tab completa · Esc fecha",
		"↑/↓ choose · Tab or Enter fill in the ID · Esc close": "↑/↓ escolhe · Tab ou Enter preenche o ID · Esc fecha",
		"↑/↓ choose · Space pick · Enter confirm · Esc cancel": "↑/↓ escolhe · Espaço marca · Enter confirma · Esc cancela",

		// command descriptions (commandInfos)
		"open a channel":                                    "abre um canal",
		"add a moon to a channel":                           "adiciona um moon a um canal",
		"raise the token budget (or end the session at it)": "aumenta o orçamento de tokens (ou encerra a sessão nele)",
		"open a group discussion":                           "abre uma discussão em grupo",
		"pick moons and a topic, then open a group":         "escolhe moons e um tema e abre um grupo",
		"close the group":                                   "encerra o grupo",
		"let a group stopped at a limit continue":           "deixa um grupo parado num limite continuar",
		"resume a paused group":                             "retoma um grupo pausado",
		"write or retry a closed group's decision summary":  "escreve ou refaz o resumo da decisão de um grupo encerrado",
		"show tokens used per moon, channel or group":       "mostra os tokens usados por moon, canal ou grupo",

		// argument names (ArgSpec.Name)
		"channel":                "canal",
		"moon":                   "moon",
		"members":                "membros",
		"topic":                  "tema",
		"turns":                  "turnos",
		"tokens, or end":         "tokens, ou end",
		"moon, channel or group": "moon, channel ou group",
	})
}
