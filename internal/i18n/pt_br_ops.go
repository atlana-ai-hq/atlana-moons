package i18n

// Operations without a model (docs/adr/0001-deterministic-operations.md).
func init() {
	add(map[string]string{
		"usage: moons op list | moons op run <id> [--input json] [--allow cap,…] [--json]": "uso: moons op list | moons op run <id> [--input json] [--allow cap,…] [--json]",
		"the operation's input, a JSON object":                                             "a entrada da operação, um objeto JSON",
		"what it may do besides read: test, build, write, network":                         "o que ela pode fazer além de ler: test, build, write, network",
		"unknown capability %q":                                                            "capacidade desconhecida %q",
		"the output was cut":                                                               "a saída foi cortada",
		"%s wants to run script %s, which changed since you approved it:":                  "%s quer rodar o script %s, que mudou desde que você o aprovou:",
		"%s wants to run a new script, %s:":                                                "%s quer rodar um script novo, %s:",
		"Approve it? Type yes or no: ":                                                     "Aprovar? Digite sim ou não: ",
		"check the project's and the global moon files":                                    "confere os arquivos de moon do projeto e os globais",
		"run one script a moon declares":                                                   "roda um script que um moon declara",

		"there is no operation %q":                         "não existe a operação %q",
		"operation %s is at version %d, not %d":            "a operação %s está na versão %d, não %d",
		"%s needs %q, which this call doesn't allow":       "%s precisa de %q, que esta chamada não permite",
		"the operation took too long":                      "a operação demorou demais",
		"the operation was cancelled":                      "a operação foi cancelada",
		"%s returned no valid status":                      "%s não devolveu um estado válido",
		"%s returned an output that isn't JSON":            "%s devolveu uma saída que não é JSON",
		"the input is too large":                           "a entrada é grande demais",
		"the input must be one JSON object":                "a entrada deve ser um único objeto JSON",
		"the input isn't valid JSON":                       "a entrada não é um JSON válido",
		"unknown input field %q":                           "campo de entrada desconhecido %q",
		"input field %q is there twice":                    "o campo de entrada %q aparece duas vezes",
		"input field %q can't be null":                     "o campo de entrada %q não pode ser null",
		"input field %q is required":                       "o campo de entrada %q é obrigatório",
		"input field %q must be of type %s":                "o campo de entrada %q deve ser do tipo %s",
		"%s's moon file is invalid (run `moons validate`)": "o arquivo do moon %s é inválido (rode `moons validate`)",
		"%s declares no script %s":                         "%s não declara o script %s",
		"script %s took too long":                          "o script %s demorou demais",
		"script %s ended with exit code %d":                "o script %s terminou com o código de saída %d",
		"script %s couldn't start: its program or interpreter is missing or can't run":                                    "o script %s não pôde iniciar: o programa ou o interpretador dele não existe ou não roda",
		"script %s of %s is new or changed and a person has to approve it: run it in a terminal, or answer it in the app": "o script %s de %s é novo ou mudou e uma pessoa precisa aprová-lo: rode-o em um terminal ou responda no app",
	})
}
