# Workspace: vários repositórios

[English](workspace.md)

Se você tem vários repositórios lado a lado, liste-os em um arquivo e o moons diz quais ele consegue usar. Este é o primeiro passo: um workspace ainda não roda moons.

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

Todo o resto do moons funciona como antes e ignora esse arquivo. Por que é assim: [ADR 0013](adr/0013-workspace.md) (em inglês).
