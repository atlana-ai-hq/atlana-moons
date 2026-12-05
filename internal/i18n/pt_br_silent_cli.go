package i18n

// A provider CLI that prints nothing (out of credit, rate-limited, stuck).
func init() {
	add(map[string]string{
		"%s hasn't answered for %s; still waiting (Esc cancels)": "%s não responde há %s; ainda esperando (Esc cancela)",
		". Last from %s: %s":                       ". Última mensagem do %s: %s",
		"%s gave no answer in %s and was stopped.": "%s não respondeu em %s e foi parado.",
		"Last from %s: %s.":                        "Última mensagem do %s: %s.",
		"Run `%s` yourself to see what it says, and check its login, model and quota.":                                                                     "Rode `%s` você mesmo para ver o que ele diz, e confira o login, o modelo e a cota.",
		"Its model may be out of credit or rate-limited: run `opencode run \"hi\"` to see the error, and pick a model you can use with `opencode models`.": "O modelo pode estar sem crédito ou com limite de uso: rode `opencode run \"hi\"` para ver o erro e escolha um modelo que você possa usar com `opencode models`.",
		"opencode can't use %s: %s": "o opencode não consegue usar %s: %s",
	})
}
