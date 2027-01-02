# Workspace: vários repositórios

[English](workspace.md)

Se você tem vários repositórios lado a lado, liste-os em um arquivo e o moons diz quais ele consegue usar. Ele também consegue rodar os moons de todos em um só terminal.

## Escreva o arquivo

Coloque o `moons-workspace.yaml` na pasta acima dos seus repositórios:

```yaml
apiVersion: moons/v1
kind: Workspace
id: acme
projects:
  app:
    path: app
    remote: github.com/acme/app    # opcional: recusa outro repositório no lugar dele
    plan: plans/app-plan           # opcional: a pasta do plano Atlana do projeto
  site:
    path: site
```

Os nomes têm letras minúsculas, números e hífens. Os caminhos ficam dentro dessa pasta. A pasta em si não precisa ser um repositório Git, e o moons nunca a transforma em um.

## Verifique

```sh
moons workspace validate   # o arquivo e as pastas; sai com 2 quando algo não pode ser usado
moons workspace doctor     # também o branch, os arquivos alterados, os moons e o plano de cada projeto
```

Os dois aceitam `--root <pasta>` e `--json`. Eles só leem: nada é clonado, baixado ou alterado, e nenhum modelo é chamado.

| Ele diz | O que fazer |
| --- | --- |
| é o mesmo repositório que … | Dois nomes levam ao mesmo repositório, muitas vezes um worktree. Fique com um |
| ele e … estão um dentro do outro | Fique com um |
| … leva para fora da pasta do workspace | Mova o repositório ou tire-o da lista |
| o origin deste repositório é outro | Corrija o `remote` ou veja o que há nessa pasta |
| aviso: … é outra cópia do mesmo repositório remoto | Tudo bem se você quis listar dois clones |
| plano: só para pessoas | O plano não tem `plan.yml`, então o moons não distribui o trabalho dele |

`ok` quer dizer que o moons achou o repositório e consegue lê-lo. O `doctor` não consegue ver se o app do moons está aberto ali e não testa os provedores: para isso, rode `moons doctor` no projeto.

## Rode os moons

```sh
moons workspace serve
```

Ele inicia um moons separado para cada projeto que pode ser usado e tem moons, e diz quais ficaram de fora e por quê. Deixe esse terminal aberto; Ctrl+C para todos. Nada trabalha até você entregar uma tarefa, em outro terminal na mesma pasta:

```sh
moons workspace delegate app/dev "Corrija o erro de digitação na ajuda"
moons workspace tasks                                      # as tarefas de cada projeto, como app/<id>
moons workspace tasks show app/<id>                        # o que entraria no merge, e onde
moons workspace tasks approve app/<id> --commit 1a2b3c4    # o commit que o show mostrou
```

`reject <projeto>/<id> <texto>`, `cancel`, `discard` e `resume` funcionam do mesmo jeito. Um nome sempre leva o projeto: só `dev` é recusado, mesmo que apenas um projeto tenha um `dev`.

**Aprovar exige o `show` antes.** É recusado se a tarefa, o seu branch ou o repositório mudou desde então, e aí você olha de novo. Por isso, depois de aprovar uma tarefa, rode o `show` outra vez antes de aprovar a próxima do mesmo projeto.

## Veja tudo em uma tela

```sh
moons workspace open
```

Ela lista o que espera por você em cada projeto, os projetos e os goals que estão rodando. Aperte Enter em uma pergunta para abrir o projeto dela naquela pergunta. Você responde ali, com os botões que já conhece do [Mission Control](mission-control.pt-BR.md); a lista não responde nada.

- **Esc** em Missão ou Frota de um projeto volta para a lista. Ctrl+C volta de qualquer lugar do projeto, também de uma conversa. O que você estava escrevendo fica lá.
- **A primeira linha** diz em que projeto e branch você está.
- **q** sai da tela. Seus moons continuam trabalhando, porque quem os roda é o `moons workspace serve`.
- Um projeto que para aparece como "sem conexão" e volta sozinho quando rodar de novo.

Para abrir um projeto só, use o app de sempre: `moons attach --root app`.

## Um goal em vários repositórios

Quando o trabalho de um repositório precisa esperar outro, escreva os passos em um arquivo:

```yaml
# rename-flag.yaml
apiVersion: moons/v1
kind: WorkspaceGoal
title: Renomear a opção --root
budget: 300k                     # opcional: tokens para todos os passos juntos
steps:
  contract: {moon: app/dev, prompt: "Adicione --dir e mantenha --root funcionando"}
  client:   {moon: site/dev, needs: [contract], prompt: "Use --dir ao chamar o app"}
```

```sh
moons workspace goal check rename-flag.yaml     # acha erros, não inicia nada
moons workspace goal start rename-flag.yaml     # mostra todos os passos e pergunta
moons workspace goal                            # em que pé está cada passo, e o que fazer
moons workspace goal resume <goal>              # tenta de novo os parados, acorda os pausados
moons workspace goal cancel <goal>
```

Enquanto `moons workspace serve` roda, ele inicia cada passo quando os passos de que ele precisa tiveram o merge. Aqui, `contract` começa logo, e `client` depois que você aprovar `contract` com `tasks show` e `tasks approve`, como acima. O moon do passo também recebe os commits e os relatórios dos passos que ele esperou.

- **Só o merge conta,** nunca o que um relatório diz. Se você tirar o merge do branch antes de o próximo passo começar, o passo espera. Um `git revert` não é percebido.
- **Para esperar também uma release,** escreva `needs: [{step: contract, tag: v0.2.0}]`. A tag precisa estar na sua cópia do repositório e conter o merge. O moons não busca, cria nem publica nada.
- **Um passo que falhou, foi cancelado ou descartado** segura só os passos que precisam dele. `resume` tenta de novo como uma nova tarefa; `resume <goal> <passo>`, só aquele. Nada que já teve merge é desfeito.
- **Se o moons parou enquanto pedia um passo** e não sabe se ele começou, o passo para e espera por você, para nenhum trabalho ser feito e pago duas vezes.
- **No limite do orçamento, nenhum passo novo começa.** O que está rodando não é cortado, então um goal pode passar um pouco. `resume <goal> --budget 500k` aumenta, e `none` remove.
- **Um moon pode pedir uma permissão,** e o passo dele espera a sua resposta. O `moons workspace open` mostra isso.
- **Um passo pode ser de um orquestrador,** como em `moon: app/lead`. Ele propõe um plano, e você aprova o plano, os passos e os merges naquele projeto. O passo termina quando todos os merges dele estão no branch. O que ele usa para planejar não entra nos tokens do goal. Se o moons for iniciado de novo no meio, o passo para e espera pelo `resume`.
- `start` guarda a própria cópia dos passos: editar o arquivo depois não muda nada.
- `cancel` para os passos que estão trabalhando. O que já foi entregue continua seu para aprovar ou não.

### O que saber

- Enquanto um workspace está com um projeto, o `moons` comum e o `moons serve` não abrem ali, e vice-versa. Use `moons attach`.
- Se os moons de um projeto caírem, os outros continuam. Rode `moons workspace serve` de novo em outro terminal para iniciar o que falta. As tarefas dele voltam.
- Cada projeto guarda as próprias tarefas, orçamento e permissões: um script que você liberou em um é perguntado de novo no outro. Todos usam o login do Claude, do Codex ou de outro provedor do seu computador.
- **Os projetos não são isolados uns dos outros.** Um moon com acesso `write` roda com os seus direitos, e um worktree não é uma sandbox.
- `--auto-approve` não é aceito.
- Um moons mais antigo não conhece a trava. O workspace percebe um `moons serve` antigo, e um app antigo se o projeto tiver um orquestrador. Feche qualquer outro.
- É testado no macOS e no Linux. No Windows, não é testado.

Todo o resto do moons funciona como antes e ignora esse arquivo. Por que é assim: [ADR 0013](adr/0013-workspace.md), [ADR 0014](adr/0014-workspace-projects.md), [ADR 0015](adr/0015-workspace-goals.md), [ADR 0016](adr/0016-workspace-screen.md) e [ADR 0017](adr/0017-workspace-orchestrators.md) (em inglês).
