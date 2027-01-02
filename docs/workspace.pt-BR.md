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

Para conversar com os moons de um projeto, responder a uma permissão ou usar goals, abra nele o app de sempre: `moons attach --root app`.

### O que saber

- Enquanto um workspace está com um projeto, o `moons` comum e o `moons serve` não abrem ali, e vice-versa. Use `moons attach`.
- Se os moons de um projeto caírem, os outros continuam. Rode `moons workspace serve` de novo em outro terminal para iniciar o que falta. As tarefas dele voltam.
- Cada projeto guarda as próprias tarefas, orçamento e permissões: um script que você liberou em um é perguntado de novo no outro. Todos usam o login do Claude, do Codex ou de outro provedor do seu computador.
- **Os projetos não são isolados uns dos outros.** Um moon com acesso `write` roda com os seus direitos, e um worktree não é uma sandbox.
- `--auto-approve` não é aceito.
- Um moons mais antigo não conhece a trava. O workspace percebe um `moons serve` antigo, e um app antigo se o projeto tiver um orquestrador. Feche qualquer outro.
- É testado no macOS e no Linux. No Windows, não é testado.

Todo o resto do moons funciona como antes e ignora esse arquivo. Por que é assim: [ADR 0013](adr/0013-workspace.md) e [ADR 0014](adr/0014-workspace-projects.md) (em inglês).
