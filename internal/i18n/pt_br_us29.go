package i18n

// US-29: integrating and checking streams.
func init() {
	add(map[string]string{
		"your current branch and %s change the same lines":                                  "o seu branch atual e %s mudam as mesmas linhas",
		"git can't merge (git 2.38 or newer is needed): %v":                                 "o git não conseguiu mesclar (é preciso git 2.38 ou mais novo): %v",
		"branch %s is already merged; run `moons roles done %s`":                            "o branch %s já foi mesclado; rode `moons roles done %s`",
		"branch %s conflicts with the finished work":                                        "o branch %s conflita com o trabalho já concluído",
		"branch %s changed while it was being checked; run the command again":               "o branch %s mudou enquanto era conferido; rode o comando de novo",
		"%s links to a spec that can't be read: %v":                                         "%s aponta para uma spec que não dá para ler: %v",
		"stream %s isn't in the plan, so there is no spec to check":                         "o stream %s não está no plano, então não há spec para conferir",
		"the plan links no spec for this stream":                                            "o plano não aponta nenhuma spec para este stream",
		"too big to check: the changes have %d KB and the specs %d KB (at most %d KB each)": "grande demais para conferir: as mudanças têm %d KB e as specs %d KB (no máximo %d KB cada)",
		"the stream changes nothing":                                                        "o stream não muda nada",
		"found a %s in the changes or the plan, so nothing was sent":                        "há um segredo (%s) nas mudanças ou no plano, então nada foi enviado",
		"the check didn't finish: %v":                                                       "a conferência não terminou: %v",
		"the orchestrator's answer wasn't clear; run the command again":                     "a resposta do orquestrador não foi clara; rode o comando de novo",
		"doesn't match %s":                    "não bate com %s",
		"can't save the report: %v":           "não foi possível salvar o relatório: %v",
		"usage: moons roles integrate <moon>": "uso: moons roles integrate <moon>",
		"a project needs exactly one valid moon with `role: orchestrator` to check streams; it has %d": "o projeto precisa de exatamente um moon válido com `role: orchestrator` para conferir streams; ele tem %d",
		"pass":                         "ok",
		"FAIL":                         "FALHOU",
		"%s: stream %s isn't done: %s": "%s: o stream %s não está concluído: %s",
		"stream %s is merged on the local branch %s; %s is free":                 "o stream %s foi mesclado no branch local %s; %s está livre",
		"review and test %s, then merge it into your branch; nothing was pushed": "revise e teste %s e depois mescle no seu branch; nada foi enviado ao remoto",
		"provider %s with auth %s isn't supported yet":                           "o provedor %s com auth %s ainda não é suportado",
		"%s (%s) is checking the changes against the spec…":                      "%s (%s) está conferindo as mudanças com a spec…",
		"stream %s failed its check on %s: %s":                                   "o stream %s falhou na conferência de %s: %s",
	})
}
