package i18n

// US-35: approved work as a PR, merged on green.
func init() {
	add(map[string]string{
		"Goal %s: every step is merged.":                                          "Meta %s: todos os passos foram mesclados.",
		"no PR for %s: %v. The local merge stands.":                               "nenhum PR para %s: %v. A mesclagem local continua valendo.",
		"opened %s for %s":                                                        "abriu %s para %s",
		"it merges on the host once every check passes":                           "ele é mesclado no host quando todas as verificações passarem",
		"remote PRs are off: set remote: {pr: true} in the project's moons.yaml":  "PRs remotos estão desligados: defina remote: {pr: true} no moons.yaml do projeto",
		"usage: /remote [on|off]":                                                 "uso: /remote [on|off]",
		"Opened by moons for work you approved.":                                  "Aberto pelo moons para um trabalho que você aprovou.",
		"remote.merge must be off or on_green, not %q":                            "remote.merge deve ser off ou on_green, não %q",
		"remote.merge: on_green needs remote.pr: true":                            "remote.merge: on_green precisa de remote.pr: true",
		"remote.repo %q must be a git remote name":                                "remote.repo %q deve ser o nome de um remoto git",
		"remote.base %q must be a branch name":                                    "remote.base %q deve ser o nome de um branch",
		"remote.wait %q must be a duration from 10m to 24h":                       "remote.wait %q deve ser uma duração de 10m a 24h",
		"remote: may only be set in the project's moons.yaml, not the global one": "remote: só pode ser definido no moons.yaml do projeto, não no global",
		"merge on the host: off":                                                  "mesclar no host: desligado",
		"merge on the host: when green, waiting up to %s":                         "mesclar no host: quando verde, esperando até %s",
		"on":                            "ligados",
		"off for this run (/remote on)": "desligados nesta execução (/remote on)",
		"remote PRs: %s; push to %s; %s; %d PR(s) waiting to merge":                                                "PRs remotos: %s; envia para %s; %s; %d PR(s) esperando para mesclar",
		"gh isn't installed or isn't on PATH; install the GitHub CLI to open PRs":                                  "o gh não está instalado ou não está no PATH; instale o GitHub CLI para abrir PRs",
		"gh isn't logged in; run `gh auth login`":                                                                  "o gh não está logado; rode `gh auth login`",
		"the work was merged into %s, the PR's base itself; nothing was pushed. Work on another branch to get PRs": "o trabalho foi mesclado em %s, a própria base do PR; nada foi enviado. Trabalhe em outro branch para ter PRs",
		"%s already exists on %s; nothing was pushed":                                                              "%s já existe em %s; nada foi enviado",
		"can't push %s to %s: %v":                                                                                  "não foi possível enviar %s para %s: %v",
		"push %s to %s":                                                                                            "enviar %s para %s",
		"pushed %s, but gh couldn't open the PR: %v":                                                               "enviou %s, mas o gh não conseguiu abrir o PR: %v",
		"pushed %s, but gh didn't say which PR it opened":                                                          "enviou %s, mas o gh não disse qual PR abriu",
		"open a PR for %s into %s":                                                                                 "abrir um PR de %s para %s",
		"%s has no upstream on %s to open a PR into; set remote.base in moons.yaml":                                "%s não tem upstream em %s para abrir um PR; defina remote.base no moons.yaml",
		"can't tell the GitHub repository of %s":                                                                   "não foi possível saber o repositório GitHub de %s",
		"it was merged by someone else":                                                                            "outra pessoa o mesclou",
		"it was closed":                                                                                            "ele foi fechado",
		"its branch moved after moons pushed it":                                                                   "o branch dele mudou depois que o moons o enviou",
		"a review asked for changes":                                                                               "uma revisão pediu mudanças",
		"it conflicts with its base":                                                                               "ele conflita com a base",
		"check %s is %s":                                                                                           "a verificação %s está %s",
		"stop waiting to merge %s":                                                                                 "parar de esperar para mesclar %s",
		"not merging %s: %s. The PR stays open for you.":                                                           "%s não será mesclado: %s. O PR fica aberto para você.",
		"/remote off":                                 "/remote off",
		"gh couldn't merge it: %v":                    "o gh não conseguiu mesclá-lo: %v",
		"merge %s":                                    "mesclar %s",
		"merged %s: every check passed":               "%s mesclado: todas as verificações passaram",
		"its checks didn't all pass within %s (%s)":   "as verificações não passaram todas em %s (%s)",
		"moons stopped":                               "o moons parou",
		"remote PRs aren't available in this session": "PRs remotos não estão disponíveis nesta sessão",
	})
}

func init() {
	add(map[string]string{
		"on|off": "ligar|desligar",
		"show what remote: does with approved work, or turn it off or on for this run": "mostra o que remote: faz com o trabalho aprovado, ou o desliga ou liga nesta execução",
	})
}
