package i18n

// US-26: worktrees for workers.
func init() {
	add(map[string]string{
		"stream id %q must be lowercase letters, digits and dashes":                                    "o id de stream %q só pode ter letras minúsculas, números e hífens",
		"%s already works on stream %s; release it first with `moons roles release %s`":                "%s já trabalha no stream %s; libere antes com `moons roles release %s`",
		"branch %s is already checked out in %s":                                                       "o branch %s já está em uso em %s",
		"the project folder isn't in branch %s; commit it first":                                       "a pasta do projeto não está no branch %s; faça commit dela antes",
		"the worktree of %s isn't there; release it with `moons roles release %s` and assign it again": "o worktree de %s não está lá; libere com `moons roles release %s` e atribua de novo",
		"%s has no worktree": "%s não tem worktree",
		"%s isn't a worktree of this repository; check it and remove it yourself":           "%s não é um worktree deste repositório; confira e remova você mesmo",
		"%s has uncommitted work; commit or discard it first":                               "%s tem trabalho sem commit; faça commit ou descarte antes",
		"%s isn't on a branch, so its commits could be lost; switch to one first":           "%s não está em um branch, então os commits podem se perder; mude para um antes",
		"git isn't installed or isn't on PATH":                                              "o git não está instalado ou não está no PATH",
		"usage: moons roles assign <moon> --stream <id> | release <moon> | status [--json]": "uso: moons roles assign <moon> --stream <id> | release <moon> | status [--json]",
		"usage: moons roles assign <moon> --stream <id>":                                    "uso: moons roles assign <moon> --stream <id>",
		"usage: moons roles release <moon>":                                                 "uso: moons roles release <moon>",
		"usage: moons roles status [--json]":                                                "uso: moons roles status [--json]",
		"the stream to work on, such as us-26-s1":                                           "o stream em que trabalhar, como us-26-s1",
		"moon %s is invalid; run `moons validate` for details":                              "o moon %s é inválido; rode `moons validate` para ver os detalhes",
		"no moon named %s": "nenhum moon chamado %s",
		"only a worker gets a worktree; set `role: worker` in the moon.yaml of %s":          "só um worker recebe worktree; defina `role: worker` no moon.yaml de %s",
		"%s works on stream %s in %s (branch %s)":                                           "%s trabalha no stream %s em %s (branch %s)",
		"removed the worktree of %s; its commits are on branch %s":                          "worktree de %s removido; os commits estão no branch %s",
		"no worker has a worktree; give one with `moons roles assign <moon> --stream <id>`": "nenhum worker tem worktree; dê um com `moons roles assign <moon> --stream <id>`",
		"MOON\tSTREAM\tBRANCH\tWORKTREE":                                                    "MOON\tSTREAM\tBRANCH\tWORKTREE",
	})
}
