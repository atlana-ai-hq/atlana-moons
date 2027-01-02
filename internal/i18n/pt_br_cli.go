package i18n

func init() {
	add(map[string]string{
		"print the version and exit":                                      "mostra a versão e sai",
		"output language: en or pt-BR":                                    "idioma da saída: en ou pt-BR",
		"unknown language %q (use en or pt-BR)":                           "idioma desconhecido %q (use en ou pt-BR)",
		"unknown command %q":                                              "comando desconhecido %q",
		"print JSON":                                                      "imprime JSON",
		"can't read the config: %v":                                       "não foi possível ler a config: %v",
		"can't save the config: %v":                                       "não foi possível salvar a config: %v",
		"unknown provider %q (known: %s)":                                 "provedor desconhecido %q (conhecidos: %s)",
		"run `moons login %s` to use it again":                            "rode `moons login %s` para usá-lo de novo",
		"PROVIDER\tMODE\tSTATUS\tDETAILS":                                 "PROVEDOR\tMODO\tESTADO\tDETALHES",
		"usage: moons logout <provider>":                                  "uso: moons logout <provedor>",
		"%s is disconnected for moons; its own CLI login was not changed": "%s foi desconectado no moons; o login do próprio CLI não foi alterado",
		"skipping %s: invalid moon file (run `moons validate`)":           "ignorando %s: arquivo de moon inválido (rode `moons validate`)",
		"skipping %s: provider %s isn't supported yet":                    "ignorando %s: o provedor %s ainda não é suportado",
		"skipping %s: %v":                                                 "ignorando %s: %v",
		"moons crashed: %v (details in the log)":                          "o moons travou: %v (detalhes no log)",
		"moons crashed (details in the log)":                              "o moons travou (detalhes no log)",
		"subscription":                                                    "assinatura",
		"api_key":                                                         "chave de API",
		"connected":                                                       "conectado",
		"not_installed":                                                   "não instalado",
		"not_logged_in":                                                   "sem login",
		"outdated":                                                        "desatualizado",
		"disconnected":                                                    "desconectado",
		"error":                                                           "erro",
		`Usage: moons [--lang en|pt-BR] [--ui classic|mission] [--auto-approve] [command]

With no command, moons opens the terminal app.

Commands:
  login [provider] [--json]   show and enable the providers moons can use
  logout <provider>           stop moons from using a provider
  validate [root] [--json]    check moon files (default: global and ./.moons)
  ls [--root dir] [--json] [--sources]
                              list moons and where they come from (--sources: what add pinned)
  new [--global]              create a moon with a short wizard
  new <name> --provider p --purpose "…" --task "…" [flags]
                              create a moon without the wizard (flags: moons new -h)
  init --team <file> [--force] [--dry-run] [--json]
                              write a whole team from one spec (made for AI agents)
  doctor [--json]             what is installed, which providers work, and the project's state
  workspace validate|doctor [--root dir] [--json]
                              check the repositories listed in moons-workspace.yaml
  workspace serve [--root dir]
                              run the moons of every listed repository
  workspace delegate <project>/<moon> "<prompt>"
                              hand a task to a moon of one project
  workspace tasks [--all] [--json] | show <project>/<id> [--json]
                              the tasks of every project, and what approving one would merge
  workspace tasks approve <project>/<id> --commit <commit> [note]
                              merge the commit that show printed
  workspace tasks reject <project>/<id> <text> | cancel|discard|resume <project>/<id>
  workspace goal check|start <file> [--yes]
                              a goal whose steps are in several repositories
  workspace goal [<goal>] [--all] [--json] | resume <goal> [step] [--budget 300k|none] | cancel <goal>
                              where each step stands; let a goal go on, or stop it
  add <source|name> [--to moon] [--global] [--force] [--yes]
                              install moons, or a pack into a moon, from github:owner/repo//path@ref
                              or by name from Constellations
  search [words] [--kind moon|pack]
                              find shared moons and packs in Constellations
  publish <moon> --source github:…
                              print the Constellations entry for a moon (sends nothing)
  constellations check [file] validate a constellations.json
  serve [--root dir] [--auto-approve]
                              run the project's moons with no TUI, for "moons attach"
  attach [user@host] [--root dir] [--ui classic|mission]
                              open the TUI on a running "moons serve", here or over ssh
  remove <moon> | --pack <pack> --from <moon>
                              remove what add installed
  usage [--since 7d] [--by moon|channel|group] [--json]
                              tokens used per moon, channel or group
  memory [--root dir] [--json]
                              each moon's Basalto memory and how its model reads it
  roles assign <moon> --stream <id>
                              give a worker its own git worktree for a stream
  roles distribute [--dry-run]
                              start the plan's ready streams as tasks, through moons serve
  roles done <moon>           free a worker whose stream is merged
  roles release <moon>        remove a worker's worktree and keep its branch
  roles status [--json]       show the streams and who works on them, pauses and alerts
  tasks [--all] [--json]      list delegated tasks; tasks show|log <id> for one
  tasks prune [--older-than 30d] [--dry-run]
                              remove the folders of tasks that ended
  tasks approve <id> [note] | reject <id> <text> | cancel|discard|resume <id>
                              answer a task through the running "moons serve"
  tasks resolve <id> [@moon]  resolve a task's merge conflict in a new task, through "moons serve"
  pause <moon>                stop a moon now; it starts no turn until you resume it
  resume <moon>               let a paused moon go on
  op list [--json]            list the operations moons runs without a model
  op run <id> [--input json] [--allow cap,…] [--log file] [--reuse] [--json]
                              run one; exits 2 when it was refused and never ran
  op enable|disable <pack>    let this project use a pack, such as go (go.test, go.build, go.vet)
  workflow [list] | validate | show <run>
                              the workflows in .moons/workflows and their runs
  workflow run <name> | status [run] | cancel|resume <run> | approve|reject <run> <step>
                              run one or answer its gate, through "moons serve"
  budget [status]             what the project's model calls used, against moons.yaml budget:
  budget raise <tokens> [calls] | reset | resume
                              change it after a typed yes, through "moons serve"
  help                        show this help

Flags:
  --version                   print the version
  --ui classic|mission        the view to open; /ui switches (default: classic)
  --auto-approve              answer every approval yes for this run: task merges, and
                              ask prompts of moons working in a worktree
`: `Uso: moons [--lang en|pt-BR] [--ui classic|mission] [--auto-approve] [comando]

Sem comando, o moons abre o app de terminal.

Comandos:
  login [provedor] [--json]   mostra e ativa os provedores que os moons podem usar
  logout <provedor>           impede os moons de usar um provedor
  validate [raiz] [--json]    verifica os arquivos de moon (padrão: global e ./.moons)
  ls [--root dir] [--json] [--sources]
                              lista os moons e de onde eles vêm (--sources: o que o add fixou)
  new [--global]              cria um moon com um assistente curto
  new <nome> --provider p --purpose "…" --task "…" [flags]
                              cria um moon sem o assistente (flags: moons new -h)
  init --team <arquivo> [--force] [--dry-run] [--json]
                              escreve um time inteiro a partir de uma spec (feito para agentes de IA)
  doctor [--json]             o que está instalado, quais provedores funcionam e o estado do projeto
  workspace validate|doctor [--root dir] [--json]
                              verifica os repositórios listados no moons-workspace.yaml
  workspace serve [--root dir]
                              roda os moons de cada repositório listado
  workspace delegate <projeto>/<moon> "<prompt>"
                              entrega uma tarefa a um moon de um projeto
  workspace tasks [--all] [--json] | show <projeto>/<id> [--json]
                              as tarefas de cada projeto, e o que aprovar uma delas faria merge
  workspace tasks approve <projeto>/<id> --commit <commit> [nota]
                              faz merge do commit que o show mostrou
  workspace tasks reject <projeto>/<id> <texto> | cancel|discard|resume <projeto>/<id>
  workspace goal check|start <arquivo> [--yes]
                              um goal com passos em vários repositórios
  workspace goal [<goal>] [--all] [--json] | resume <goal> [passo] [--budget 300k|none] | cancel <goal>
                              em que pé está cada passo; deixa um goal continuar, ou o para
  add <source|name> [--to moon] [--global] [--force] [--yes]
                              instala moons, ou um pack num moon, de github:owner/repo//path@ref
                              ou pelo nome, do Constellations
  search [words] [--kind moon|pack]
                              procura moons e packs compartilhados no Constellations
  publish <moon> --source github:…
                              mostra o item do Constellations para um moon (não envia nada)
  constellations check [file] valida um constellations.json
  serve [--root dir] [--auto-approve]
                              roda os moons do projeto sem TUI, para o "moons attach"
  attach [user@host] [--root dir] [--ui classic|mission]
                              abre a TUI num "moons serve" rodando, aqui ou via ssh
  remove <moon> | --pack <pack> --from <moon>
                              remove o que o add instalou
  usage [--since 7d] [--by moon|channel|group] [--json]
                              tokens usados por moon, canal ou grupo
  memory [--root dir] [--json]
                              a memória Basalto de cada moon e como o modelo a lê
  roles assign <moon> --stream <id>
                              dá a um worker um worktree git próprio para um stream
  roles distribute [--dry-run]
                              inicia os streams prontos do plano como tarefas, pelo moons serve
  roles done <moon>           libera um worker cujo stream já foi mesclado
  roles release <moon>        remove o worktree de um worker e mantém o branch
  roles status [--json]       mostra os streams e quem trabalha neles, pausas e alertas
  tasks [--all] [--json]      lista as tarefas delegadas; tasks show|log <id> para uma
  tasks prune [--older-than 30d] [--dry-run]
                              apaga as pastas das tarefas que terminaram
  tasks approve <id> [nota] | reject <id> <texto> | cancel|discard|resume <id>
                              responde a uma tarefa pelo "moons serve" em execução
  tasks resolve <id> [@moon]  resolve o conflito de merge de uma tarefa numa tarefa nova, pelo "moons serve"
  pause <moon>                para um moon agora; ele não começa turnos até você retomar
  resume <moon>               deixa um moon pausado continuar
  op list [--json]            lista as operações que o moons roda sem um modelo
  op run <id> [--input json] [--allow cap,…] [--log arquivo] [--reuse] [--json]
                              roda uma; sai com 2 quando foi recusada e não rodou
  op enable|disable <pacote>  deixa este projeto usar um pacote, como o go (go.test, go.build, go.vet)
  workflow [list] | validate | show <execução>
                              os workflows em .moons/workflows e suas execuções
  workflow run <nome> | status [execução] | cancel|resume <execução> | approve|reject <execução> <passo>
                              roda um ou responde ao gate dele, pelo "moons serve"
  budget [status]             o que as chamadas de modelo do projeto usaram, contra o budget: do moons.yaml
  budget raise <tokens> [chamadas] | reset | resume
                              muda isso depois de um sim digitado, pelo "moons serve"
  help                        mostra esta ajuda

Flags:
  --version                   mostra a versão
  --ui classic|mission        a tela a abrir; /ui alterna (padrão: classic)
  --auto-approve              responde sim a toda aprovação nesta execução: merges de
                              tarefas e pedidos de moons que trabalham numa worktree
`,
	})
}
