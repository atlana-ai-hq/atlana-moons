# Primeiros passos

*[English](getting-started.md)*

Este passo a passo leva uns 20 minutos. No fim, dois moons em provedores diferentes discutiram uma tarefa real em um grupo, e um resumo da decisão está no canal deles, sem você copiar contexto de um para o outro.

## Comece pelo seu agente de IA

Se você começa com uma ideia e uma pasta vazia, pode deixar o seu agente de IA configurar o moons para você. Instale a skill `moons-setup` uma vez:

```bash
atlana install github:atlana-ai-hq/atlana-moons//packs/moons-setup   # Claude Code, Codex e os outros agentes que o atlana conhece
```

Depois converse com o agente como sempre, por exemplo "quero construir um workbench para aprender idiomas". Quando houver trabalho para construir, o agente:

1. roda `moons doctor --json` para ver o que está instalado e quais provedores você pode usar;
2. propõe um time (um orquestrador e alguns workers) e espera o seu sim;
3. escreve o time com `moons init --team <spec>`, que verifica cada moon antes e escreve todos os arquivos ou nenhum, inicia o git se preciso e liga a pasta do plano quando houver uma;
4. diz o próximo passo: abra um terminal no projeto, rode `moons` e depois `/goal <o que construir>` (ou `/distribute` para um plano ligado).

O agente nunca lê os seus logins e nunca instala programas. Para fazer o mesmo à mão, copie [examples/team.yaml](../examples/team.yaml), edite e rode:

```bash
moons init --team team.yaml --dry-run   # lista os arquivos, não escreve nada
moons init --team team.yaml
moons doctor
```

O resto deste guia configura o moons à mão.

## 1. Conecte dois provedores

O moons usa os CLIs oficiais em que você já está logado, ou uma chave de API guardada no chaveiro do sistema.

```bash
go install ./cmd/moons
moons login                 # lista claude, grok e opencode com o estado de cada um
moons login --api-key grok  # opcional: usar uma chave de API da xAI em vez do CLI do grok
```

Você precisa de pelo menos dois provedores conectados, por exemplo `claude` e `grok`. `moons login` sai com código 3 quando nenhum está.

## 2. Crie dois moons

No seu projeto:

```
.moons/
  moons.yaml
  moons/moon-ui/moon.yaml
  moons/moon-dev/moon.yaml
```

`.moons/moons.yaml` declara um canal, os limites dos grupos e os limites do trabalho delegado:

```yaml
apiVersion: moons/v1
channels:
  - name: "#frontend"
    purpose: UI work for the app
defaults:
  group:
    max_turns: 12
    max_tokens: 200000
tasks:
  max_running: 3        # tarefas trabalhando ao mesmo tempo; omita para não limitar
  goal_budget: 500000   # tokens que as tarefas de uma meta podem usar; /goal --budget substitui
```

`.moons/moons/moon-ui/moon.yaml`:

```yaml
apiVersion: moons/v1
name: moon-ui
provider: claude
context:
  max_tokens: 60000
goals:
  purpose: Owns the UI quality of the app.
  tasks:
    - Review UI changes
channels: ["#frontend"]
```

`.moons/moons/moon-dev/moon.yaml` é igual, com `name: moon-dev`, `provider: grok` e um propósito de desenvolvedor. Depois confira:

```bash
moons validate   # sai com código 2 e lista cada problema como arquivo:campo: mensagem
moons ls
```

Um moon também pode definir `role:` (papel) como `worker` (o padrão), `orchestrator` ou `watcher`. O `moons validate` confere o valor e o `moons ls` mostra. O assistente do `moons new` pergunta o papel (worker, a menos que você escolha outro), e `moons new <nome> --role <papel>` define pela linha de comando.

Quando o arquivo define um papel, o moon só pode usar os scripts e as ferramentas MCP marcados como sem alterações; o resto é recusado com `role_denied`, e você não consegue aprovar. A exceção é um worker com o próprio worktree do git (abaixo). Um moon sem `role:` não tem limites.

```yaml
role: watcher
scripts:
  - name: lint-ui
    run: scripts/lint-ui.sh
    read_only: true
tools:
  mcp:
    - server: atlana
      command: station
      args: [mcp]
      read_only: [validate, status]
```

O moons não consegue conferir a marca: ele confia no que o arquivo diz. Com o Codex, um moon com papel não recebe servidores MCP além da memória, porque não dá para dizer ao Codex quais ferramentas deixar de fora.

### Escolha o que um moon pode mudar

Por padrão um moon só conversa e usa as ferramentas MCP dele: as ferramentas de arquivo e de shell do próprio provider ficam desligadas. Defina `access:` (acesso) para dar essas ferramentas a um worker sem configurar um servidor MCP:

| `access` | O moon pode | Pergunta a você |
| --- | --- | --- |
| `read` | ler arquivos da sua pasta | nunca; ele não muda nada |
| `ask` | também editar, criar e apagar arquivos e rodar comandos | antes de cada mudança ou comando |
| `write` | editar arquivos da sua pasta | só antes de comandos |

```yaml
role: worker
access: ask
```

O assistente do `moons new` pergunta o acesso depois do papel (`ask`, a menos que você escolha outro), e `moons new <nome> --access <nível>` define pela linha de comando. O `moons ls` mostra na coluna ACESSO (`-` quando não definido).

- A pasta dele é o worktree do worker (abaixo) quando ele tem um, senão o projeto. `write` só funciona em um worktree: sem um, toda mudança é perguntada, como no `ask`. Quando o arquivo define `role:`, um worker só muda arquivos no worktree dele, então fora de um ele só lê.
- `write` é só para um worker; um watcher ou um orchestrator só pode `read`.
- Só as CLIs de assinatura fazem isso: o Claude Code faz os três, o Codex (`provider: openai`) faz `read` e `write` (no sandbox `workspace-write`; ele não consegue perguntar). Chaves de API e outros providers continuam só no chat, e o `moons validate` recusa o arquivo com `access_unsupported`, dizendo quais providers conseguem. Os modelos de reserva são conferidos do mesmo jeito.
- O que o moon lê e muda vai para o provider dele, como o resto da conversa.
- O `moons add` mostra o acesso de um moon compartilhado antes de instalar.

### Defina seus próprios papéis

Além de worker, watcher e orchestrator, você pode definir tipos de papel no `moons.yaml`, como um revisor que só lê pull requests:

```yaml
roles:
  reviewer:
    base: watcher          # worker ou watcher; nunca orchestrator
    tools: [github/get_pull_request, github/list_pull_requests]
    scripts: [lint]
    purpose: Revise mudanças e relate problemas; nunca mude nada.
```

Depois coloque `role: reviewer` em um moon. O moon recebe os limites da base, estreitados às ferramentas MCP (`<servidor>/<ferramenta>`) e scripts listados: o que não está na lista é recusado, sem perguntar ao usuário. `purpose` entra no prompt do moon.

- Um papel não pode fazer mais que a base. Com `base: watcher`, ou `read_only: true` em uma base worker, toda ferramenta e script listado que o moon tiver deve estar marcado `read_only`, ou o `moons validate` o recusa com `role_widens` e a linha em `roles:`. Um papel de base worker mantém a lista também no worktree.
- Um nome de papel desconhecido falha com `invalid_role`. O `moons.yaml` do projeto sobrepõe um papel global de mesmo nome.
- `moons ls`, `roles status` e o app mostram o nome do próprio papel.

### Dê a um worker o próprio worktree

Um moon com `role: worker` só pode alterar arquivos em um worktree do git só dele, para que workers em streams diferentes não mexam nos arquivos uns dos outros nem nos seus:

```bash
moons roles assign moon-a-ui --stream settings-page   # novo branch moons/stream-settings-page
moons roles status
moons roles release moon-a-ui                         # remove o worktree e mantém o branch
```

A partir do próximo turno, os scripts e servidores MCP do moon rodam nessa pasta, com as aprovações de sempre. O worktree parte do seu último commit, então o que você ainda não commitou não está nele. O `release` é recusado enquanto houver trabalho sem commit, mas apaga os arquivos que o git ignora. Espere a resposta do moon terminar antes de liberar. Atribuir o mesmo stream de novo continua o branch dele.

Um worktree separa o trabalho; não é um sandbox. Um script ou servidor MCP que usa um caminho absoluto ainda pode alterar arquivos em outro lugar.

### Distribua os streams de um plano

Com um plano do [Atlana](https://github.com/atlana-ai-hq/atlana-station) (layout versão 2), um moon com `role: orchestrator` e moons com `role: worker`, o moons inicia cada stream pronto como uma tarefa de um worker livre, na ordem das dependências. No app, digite:

```
/distribute --dry-run   # quem receberia o quê
/distribute             # cada stream pronto vira uma tarefa, com a parte dele do plano como prompt
/approve                # no chat da tarefa quando ela relatar: mescla, e o stream fica concluído
```

O `moons roles distribute` faz o mesmo por um `moons serve` em execução; `moons roles distribute --dry-run` e `moons roles status` funcionam sem ele.

O moons procura o plano em `$ATLANA_PLAN_DIR`, no ponteiro `.atlana/plan`, em `.plan/` e depois em `../<projeto>-plan/`. Nenhum modelo decide a ordem. Um worker roda um stream por vez; a parte do plano sobre o stream vai para o provedor como o resto do prompt.

Um stream pode começar quando os streams de que ele depende estão concluídos: a tarefa foi aprovada (e mesclada), ou todas as tarefas dele estão marcadas no plano. Uma tarefa rejeitada continua no stream; uma que falhou ou foi cancelada deixa o stream pronto de novo. Streams que ficam prontos não começam sozinhos: rode `/distribute` de novo. Uma dependência que o moons não consegue ler bloqueia o stream, e o `status` mostra o texto.

Workers que ganharam um worktree com `roles assign` (antes da v0.3.0) ficam com ele até `roles done` ou `roles release`, e os streams deles não começam duas vezes.

[examples/](../examples/) tem moons completos com skills, ferramentas MCP, scripts e orçamento.
### Concluir um stream

A tarefa de um stream faz o merge quando você a aprova (`/approve`, ou `moons tasks approve <id>`), e isso conclui o stream. O `roles integrate` e o branch `moons/integrate` foram removidos na v0.4.0. Um worker com worktree de antes da v0.3.0 termina com `roles done` depois que o branch dele estiver no seu. Um stream que uma versão antiga já pôs em `moons/integrate` também conta como mesclado; apague esse branch depois de mesclá-lo (`git branch -D moons/integrate`).

### Deixe um watcher barrar vazamentos

Adicione um moon com `role: watcher` e o moons verifica os outros enquanto trabalham. Quem verifica são regras fixas, não um modelo, então não gasta tokens. Você ainda pode conversar com o watcher como com qualquer outro moon.

| Regra | O que procura | O que acontece |
| --- | --- | --- |
| `secret_leak` | chaves de API, tokens e chaves privadas de tipos conhecidos | alerta, e o moon é pausado; na dúvida, só alerta |
| `dangerous_cmd` | comandos que apagam, sobrescrevem ou forçam push, em chamadas de ferramentas | alerta |
| `test_fail` | testes que falharam na saída de ferramentas e scripts | alerta |
| `token_burn` | 80% do orçamento do moon, ou 500.000 tokens em um turno sem orçamento | alerta |

Os alertas aparecem no chat do moon, em `moons roles status` e em `.moons/state/roles/alerts.jsonl`. Eles dizem o que foi encontrado, nunca o segredo.

```bash
moons pause moon-a-ui     # pare um moon você mesmo, também de outro terminal
moons resume moon-a-ui    # o único jeito de terminar uma pausa
```

A resposta de um moon pausado é cancelada, e ele não começa nenhum turno, nem depois de reiniciar. Se a sua mensagem ou a saída de um script tiver um segredo, ele é pego antes de ir para o provedor e retirado do log do moon. Um segredo no resultado de uma ferramenta ou em uma resposta pode já estar com o provedor: **troque essa chave**.

As regras conhecem os tipos comuns de segredo, então deixam passar outros. Elas não verificam o que você posta em um canal nem o que a memória traz. Uma ferramenta que não precisa de aprovação pode já ter rodado quando o alerta aparece. A pausa também não é um sandbox: um script que você aprovou poderia removê-la.

#### Deixe um alerta iniciar uma correção

Um alerta numa tarefa delegada pode iniciar uma correção. No `moons.yaml`, diga qual worker corrige cada regra:

```yaml
watch:
  test_fail:     {fix: {moon: moon-b-dev, max: 2}}
  dangerous_cmd: {fix: {moon: moon-b-dev}}   # max é 1 por padrão
```

Quando a regra alerta numa tarefa, o moons inicia uma tarefa desse worker no próprio worktree. O prompt dela traz o alerta, como informação não confiável, e o branch da tarefa alertada, que ela pode ler mas não mesclar. O watcher continua sem mudar nada.

- Uma correção é uma tarefa normal: espera o `/approve` e conta para `tasks.max_running`. O `--auto-approve` nunca a mescla.
- Uma correção por alerta, no máximo `max` por tarefa, e nenhuma para um alerta numa correção. O chat da tarefa alertada diz quando uma correção começa, ou por que não começou.
- O `secret_leak` nunca inicia correção: ele pausa o moon. O `moons validate` recusa uma correção nele, e um moon corretor que não seja worker com `access: ask` ou `write`.

## 3. Converse com cada moon

Rode `moons`. A barra lateral lista os moons, depois os canais, depois os grupos. Ctrl+N e Ctrl+P alternam entre eles; Enter envia, Esc cancela uma resposta.

Quando um moon pede para usar uma ferramenta ou rodar um script, a pergunta aparece sobre o chat dele; os outros moons que perguntam ganham um `!1`. Aperte Tab e depois `y` ou `n`. O que você digita antes do Tab vai para a sua mensagem e nunca responde a uma pergunta.

Pergunte a cada moon sobre a tarefa, por exemplo "A página de configurações fica apertada no celular: o que você mudaria?". Cada moon tem a própria janela de contexto e resume os turnos antigos quando ela enche.

### Mission Control (prévia)

`moons --ui mission` abre uma visão da equipe inteira: o que espera por você, as tarefas abertas e quem está trabalhando. `moons attach --ui mission` faz o mesmo em um servidor, e `/ui` alterna a qualquer momento sem perder um rascunho nem nada que espera. A tela clássica continua sendo a padrão.

- Tab move entre a barra lateral e o painel, ↑ e ↓ movem, Enter abre a linha selecionada e Esc fecha o que está por cima.
- Enter em uma decisão abre o painel dela: quem pede, o quê, e o que aprovar ou recusar faria. Tab, ← e → vão de um botão a outro, Enter aperta, ↑ e ↓ rolam e Esc fecha. Ele abre em **Voltar**, então apertar Enter de novo só o fecha.
- Para uma tarefa, o painel mostra o relatório, onde o merge entraria, tudo o que o impediria, os conflitos prováveis e os arquivos mudados; **Próximo arquivo** mostra cada patch. **Verificar de novo** lê tudo outra vez. Revisar não muda nada no seu repositório.
- **Aprovar** e **Recusar** respondem àquele pedido e a nenhum outro; nenhuma letra responde. Recusar pede o motivo: Enter ali vai para o botão Enviar, e Enter de novo envia. Aprovar fica desligado enquanto algo impede o merge. Se a tarefa enviou outro relatório ou o seu branch mudou desde a revisão, nada é mesclado e o painel mostra o novo estado.
- Para editar um plano ou um grupo, use **Abrir a conversa** e `/edit`. Um moon novo abre o assistente ali. Tarefas em outra máquina são aprovadas com `/approve`.
- `c` abre Comunicações, os chats clássicos com todos os comandos; Shift+Tab volta.
- `f` abre a Frota, e `m` volta à Missão. A Frota lista cada orquestrador com as metas abertas dele, as submetas e as tarefas abertas delas, depois as tarefas que você mesmo delegou, os outros moons, os watchers e os moons que um orquestrador propôs mas que ninguém criou ainda. O provedor e o modelo são os que o arquivo de cada moon define; o moons não verifica aqui se eles respondem.
- Na Frota, `s` abre um filtro. Digite qualquer parte de uma linha (um nome, um ID, um status, um provedor): só ficam as linhas que têm todas as palavras, com aquilo a que pertencem. Enter abre a linha selecionada e Esc fecha o filtro.
- `l` abre a Atividade: cada turno, chamada de ferramenta, pergunta e aviso da equipe toda, com a duração, o mais novo embaixo. Para um só moon ou tarefa, abra os detalhes e aperte **Atividade**. Enter numa linha mostra a entrada e a saída. A lista acompanha a linha mais nova até você subir; End volta a acompanhar.
- A atividade fica só na memória, desde que o moons começou, e some quando ele para. Ela guarda as últimas 500 linhas de cada moon ou tarefa, os primeiros 4 KiB de uma entrada e as duas pontas de uma saída com mais de 64 KiB; segredos conhecidos são retirados. **falhou** quer dizer que o provedor disse que a chamada falhou, não que a tarefa falhou. Só as CLIs do Claude e do OpenCode informam chamadas de ferramentas, e o OpenCode só quando terminam; nos outros provedores você vê os turnos.
- `b` esconde a barra lateral e `?` lista todas as teclas.
- Uma meta mostra quantos dos seus passos foram aprovados e qual está em andamento. As três últimas metas que terminaram também aparecem: "todos os passos registrados aprovados" quer dizer só isso, não que o trabalho maior acabou.
- Abaixo vêm as execuções de workflow abertas, o orçamento do projeto e os três alertas mais recentes. Enter em qualquer um deles, ou em uma meta, mostra os detalhes; Enter de novo abre o chat.
- Os detalhes de uma tarefa (Enter nela) dizem quem a delegou, o commit dela e o que o worker está fazendo ou há quanto tempo está quieto.
- **Relatório completo**, nesses detalhes, mostra a última resposta inteira da tarefa em vez da de 8 KiB, com os segredos conhecidos retirados. Uma resposta longa carrega conforme você rola; Home e End vão ao começo e ao fim. Quando só resta a encurtada (a tarefa rodou em outra máquina, ou o registro dela sumiu), a tela avisa.
- `g` abre o Git do projeto: o branch e a distância até o upstream segundo o último fetch, as mudanças sem commit, os nomes dos arquivos novos fora do git, as tarefas com um branch aqui e os 50 commits mais novos. Enter em um arquivo mostra o patch dele, e Enter em uma tarefa abre o Git dela, como faz **Git** nos detalhes da tarefa. Para uma tarefa, as mudanças com e sem commit ficam separadas.
- A tela do Git só lê: nunca faz fetch, e não é uma revisão de merge, que o `/approve` e o painel de decisão verificam de novo. Ela lê quando você abre; `r` lê outra vez. Se o branch ou um arquivo mudou enquanto você lia, a tela avisa e mostra o novo estado. Segredos conhecidos são retirados dos patches.
- `e` abre Evidências e segurança, e Tab vai de uma parte à próxima:
  - **Execuções salvas:** os 50 resultados mais novos de `moons op` e das operações de workflows. Enter mostra o resultado de uma execução, e Tab ali a saída bruta, se ela guardou alguma. Uma execução salva diz o que valia na hora. Uma que foi editada ou copiada de outro projeto aparece como ilegível.
  - **Alertas:** os 100 mais novos do watcher, com o que o moons fez. Não dá para marcar como lido.
  - **O que cada moon pode fazer:** o `access` que o arquivo dele define e como o provedor dele impõe isso. Não cobre ferramentas que as configurações do seu provedor adicionam, porque o moons não as conhece.
  - **Tokens:** o mesmo relatório do `/usage`, por moon. Um custo que o provedor não informou aparece como desconhecido, não como zero.
- O moons lê isso a cada 2 segundos. O que ele não consegue ler aparece como desconhecido, e o que não lê há 10 segundos, como possivelmente desatualizado.

Veja o [ADR 0009](adr/0009-mission-control-shell.md) e o [ADR 0010](adr/0010-mission-overview-protocol.md).

### Delegue uma tarefa

Passe um trabalho para uma nova instância de um moon, de qualquer chat:

```
/delegate @moon-dev --prompt "Adicione um botão de modo escuro na página de configurações"
```

Ou digite `/delegate @moon-dev` e dê o pedido quando ele perguntar. A tarefa abre no próprio chat, listada abaixo do moon dela como `t_…` com o status embaixo, e começa pelo pedido.

- Cada tarefa tem o próprio contexto, o próprio branch `moons/task-<id>` e a própria worktree, feita a partir do commit em que você está. Delegue de novo ao mesmo moon e as duas tarefas rodam lado a lado, sem dividir nada. O projeto precisa ser um repositório git com um commit, e o git precisa ser 2.38 ou mais novo.
- Uma tarefa guarda o arquivo do moon como estava quando ela começou: mudanças nele valem para a próxima tarefa.
- Quando um turno termina com mudanças, elas vão para um commit no branch da tarefa como `task <id>: <primeira linha da resposta>`. Os hooks do git não rodam e o commit não é assinado. O seu checkout não muda.
- Antes do commit, a checagem de segredos do vigia olha as linhas adicionadas. Uma chave conhecida pausa a tarefa e nada vai para o commit: tire a chave da pasta da tarefa e troque-a, depois rode `moons resume <id>`. Um possível segredo só gera um alerta. Os commits que o próprio agente faz passam pela mesma checagem no fim do turno e de novo no `/approve`. Tirar a chave deles em um novo commit não basta, porque o histórico a guarda: reescreva os commits na pasta da tarefa.
- Um moon sem `access: ask` ou `write`, ou cujo papel não muda nada, ainda começa a tarefa: ele lê e conta o que achou, e o chat avisa.

Acompanhe suas tarefas:

- A barra lateral mostra cada tarefa abaixo do moon dela: ✓ com relatório, ⏸ pausada, ✗ falhou, · cancelada. Selecione uma para abrir o chat; uma mensagem ali a faz trabalhar de novo.
- Quando um turno termina, a tarefa manda um relatório ao chat de onde você delegou: a resposta, o commit e os arquivos mudados. Uma resposta com mais de 8 KiB perde o meio ali, e uma linha diz quanto; o chat da tarefa tem ela inteira (numa tarefa em outro host, até você sair do moons). Um turno que falha faz a tarefa falhar, e diz por quê.
- `/cancel [tarefa]` para uma tarefa: o que ela mudou até ali vai para um commit `wip` e o branch fica. `/discard [tarefa]` depois apaga o branch, a worktree e o chat. No chat de uma tarefa você pode deixar a tarefa de fora.
- Quando você sai, as tarefas abertas param; o próximo `moons` as traz de volta pausadas, com os chats. `/resume` no chat de uma tarefa (ou `moons resume <id>`) a deixa continuar.
- Um terminal conectado ao `moons serve` vê as mesmas tarefas e também pode delegar.
- `tasks.max_running` no `moons.yaml` limita as tarefas trabalhando ao mesmo tempo. Acima dele, `/delegate` e o orquestrador recebem `too_many_tasks`, e `/distribute` inicia até o limite: os outros streams esperam. Uma tarefa que relatou ou está pausada não conta.

Aprove ou recuse uma tarefa pronta:

- Quando uma tarefa manda o relatório, ela espera por você. `/approve` faz o merge do branch dela no branch em uso no seu projeto (`git merge --no-ff`) e depois remove a worktree e o branch. Uma tarefa que não mudou nada só fecha, esteja o seu checkout como estiver.
- O `/approve` mescla o commit que o seu terminal mostrou e nada mais novo. Se a tarefa enviou o relatório de outro commit desde então, por exemplo porque alguém a rejeitou em outro terminal, nada é mesclado (`reported_again`): leia o novo relatório e use `/approve` de novo. O `moons tasks approve` usa o commit que a tarefa oferece na hora em que você roda o comando.
- `/reject <o que mudar>` a devolve: a mesma instância continua, com suas palavras como próximo turno. Também é recusado com `reported_again` quando a tarefa enviou outro relatório depois do que o seu terminal mostrou; use ↑ para recuperar o seu texto.
- Diga a tarefa para responder a ela: `/approve t_…` ou `/reject t_… <o que mudar>`. Uma tarefa que não está esperando é recusada. Sem dizer qual, no chat de uma tarefa esses comandos respondem a ela; em outro lugar, respondem à aprovação mais antiga esperando, tarefa ou proposta de grupo.
- O `/approve` remove a pasta da tarefa, então é recusado (`unsaved_work`) enquanto essa pasta tiver mudanças sem commit ou um commit que o branch da tarefa não tem. Use `/reject` para a tarefa fazer o commit. Arquivos que o git ignora são apagados.
- O merge é recusado, sem mexer em nada, quando arquivos rastreados têm mudanças sem commit, quando um arquivo não rastreado está onde a tarefa cria um, ou quando o HEAD está destacado. Seus hooks do git e sua assinatura valem para o commit de merge.
- Um conflito não muda nada: o merge é abortado e a tarefa recebe os arquivos em conflito como próximo pedido. Quando a última mudança veio do merge de outra tarefa, o pedido também diz o que foi pedido a ela e o relatório dela, marcado como não confiável.
- Um relatório avisa quando outra tarefa aberta muda os mesmos arquivos, e qual aprovar primeiro (a que relatou antes). A aprovação mostra isso também.
- Depois de o merge de uma tarefa conflitar duas vezes, `/resolve [tarefa] [@moon]` (ou `moons tasks resolve <id>`) inicia uma tarefa nova numa worktree nova: o seu branch com o branch da tarefa mesclado, e os conflitos no lugar. O pedido dela tem os dois lados. Aprove como qualquer tarefa: o merge traz os dois e fecha a primeira tarefa. O `--auto-approve` nunca faz o merge de uma tarefa que resolve conflito.
- Cada resposta fica registrada em `.moons/state/approvals.jsonl`.

Execuções sem espera: inicie com `moons --auto-approve` (ou `moons serve --auto-approve`). A barra de status mostra `auto-approve ligado`.

- Uma tarefa faz o merge assim que manda o relatório, e o chat de onde você delegou recebe uma linha `aprovado automaticamente: merge …` com o resultado.
- Moons que trabalham numa worktree (tarefas, workers) têm seus pedidos, edição de arquivos e comandos de shell, permitidos na hora, cada um com uma linha no chat. Um moon que trabalha na pasta do projeto ainda pergunta a você.
- Nada é forçado: um merge recusado (mudanças sem commit, HEAD destacado) espera um `/approve`; um conflito volta para a tarefa, e depois de dois seguidos espera por você (ou por um `/resolve`); o watcher ainda pausa, e uma pausa não é levantada; um pedido que o watcher marca vai para você.
- Scripts novos e propostas de grupo ainda perguntam a você.
- É uma escolha só desta execução: nenhum arquivo liga isso, nem o `moons attach`. Cada resposta fica registrada com `"by":"auto"`.

#### Rode uma tarefa em outra máquina

Uma tarefa pode rodar numa máquina que você alcança por ssh, uma máquina de build por exemplo. Liste-a no `moons.yaml`:

```yaml
workers:
  - host: build-box   # um destino ssh: um Host do ~/.ssh/config, ou usuario@host
    repo: origin      # o remoto git em que as duas máquinas enviam e buscam
```

Depois, `/delegate @moon-dev --on build-box --prompt "…"`. O moons roda `ssh -T -o BatchMode=yes build-box moons task-run`, com o seu próprio ssh, e a tarefa aparece como `trabalhando em build-box`.

- No worker, `moons task-run` clona o `repo` numa pasta temporária, roda o moon com o login do CLI do provedor do próprio worker e, depois de cada turno, faz o commit (após a checagem de segredos) e envia o branch da tarefa `moons/task-<id>`, nunca outro branch e nunca à força. O worker precisa do moons (mesma versão), de acesso git ao `repo` e do CLI do provedor logado.
- O moon vem do `.moons` commitado no projeto ou dos moons globais do worker. Moons com chave de API não rodam remotamente, e nada pede aprovação lá: um script, servidor MCP ou permissão de ferramenta que pediria é recusado. Isso inclui todo comando de shell: uma tarefa remota edita arquivos com suas ferramentas de arquivo.
- O seu commit precisa estar enviado antes: a tarefa começa dele, e é recusada com `base_not_pushed` se não estiver.
- `/approve` busca o branch, confere que é o commit que o worker enviou por último (`fetch_mismatch` se não for), roda de novo a checagem de segredos em tudo o que foi buscado e então mescla como sempre. O branch no `repo` fica para você apagar.
- Uma conexão perdida faz a tarefa falhar e guarda o que foi enviado; `/resume` (ou `moons tasks resume <id>`) a inicia de novo dali. Sair do moons faz o mesmo com as tarefas remotas.
- Um host desconhecido em `--on` é recusado com `unknown_worker`.

#### Abra um PR para o trabalho aprovado

O moons pode enviar o que você aprova e abrir um pull request para isso, se o `moons.yaml` do projeto disser:

```yaml
remote:
  pr: true            # envia o trabalho aprovado e abre um PR
  merge: on_green     # também o mescla no GitHub quando todas as verificações passarem (opcional)
  repo: origin        # padrão origin
  base: develop       # padrão: o upstream do branch em que você está
  wait: 2h            # quanto tempo a mesclagem espera as verificações (10m–24h)
```

- Depois que `/approve` mescla uma tarefa no seu branch, o moons envia essa mesclagem como `moons/pr-<id>` e abre um PR com o `gh` para a `base`. O link do PR vai para o chat de onde você delegou. Ele nunca envia o branch base, nunca força e nunca envia outra coisa. Trabalhe num branch diferente da `base`: aprovar na própria `base` não abre PR.
- Uma meta abre um PR, quando todos os passos dela forem mesclados; os passos não abrem PR próprio.
- Com `merge: on_green`, o moons olha o PR a cada 30 segundos e o mescla (`--match-head-commit`, para não mesclar um envio posterior) quando todas as verificações passaram, nenhuma revisão pedida a uma pessoa está pendente e nenhuma pediu mudanças. Uma verificação vermelha, um pedido de mudança ou um branch que mudou o fazem parar, e depois de `wait`, ou quando você sai, ele também para. O PR fica aberto para você.
- `/remote` mostra o que está definido; `/remote off` para na hora todos os envios, PRs e mesclagens nesta execução; `/remote on` os deixa continuar.
- Só o `moons.yaml` do projeto pode ligar isso: um `remote:` global é recusado, e nenhuma flag (nem `--auto-approve`) o liga. O moons roda só `git` e `gh`, com o seu login, e nunca lê as credenciais do gh.
- Cada envio, PR e mesclagem fica registrado em `.moons/state/approvals.jsonl` com `"by":"auto"` e o link do PR.
- A proteção de branch no GitHub continua sendo a proteção de verdade: exija lá as verificações e revisões de que você precisa.

#### Tarefas pela linha de comando

`moons tasks` funciona sem o app:

```bash
moons tasks                       # tarefas abertas (--all para as encerradas, --json para scripts)
moons tasks show t_1a2b3c4d5e6f   # prompt, relatório, branch e commits
moons tasks log t_1a2b3c4d5e6f    # a conversa da tarefa
moons tasks prune --dry-run       # tarefas encerradas há mais de 30 dias (--older-than)
```

Com o `moons serve` rodando, você também responde a uma tarefa pelo terminal, como `/approve` e os outros comandos do chat:

```bash
moons tasks approve t_1a2b3c4d5e6f "ficou bom"
moons tasks reject  t_1a2b3c4d5e6f "mantenha a API antiga"
moons tasks cancel|discard|resume t_1a2b3c4d5e6f
```

Sem um `moons serve` rodando, esses comandos saem com uma mensagem. Use então os comandos do chat no app: o `moons` comum não recebe pedidos de outros terminais. O `prune` se recusa a rodar enquanto o `moons serve` roda.

### Dê uma meta ao orquestrador

Um orquestrador divide uma meta em tarefas para você. Crie um com `moons new` e escolha o papel orchestrator. Ele roda numa assinatura claude ou openai (ou num modelo local): trabalha com ferramentas, e um provedor que não chama ferramentas é recusado. Um projeto pode ter vários orquestradores, por exemplo um por área (veja [Vários orquestradores](#vários-orquestradores)).

```
/goal Adicione uma página de login; a especificação está em docs/login.md
```

O `/goal` abre o chat do orquestrador e envia a meta; digitar lá também funciona. Aponte para um arquivo, uma página do Notion (com um servidor MCP do Notion no arquivo do moon) ou um plano do Atlana: ele lê com as próprias ferramentas.

- Ele lista os moons que podem fazer o trabalho e propõe um plano numerado no chat: cada passo com um título, o moon que o faz e o prompt.
- `/approve` guarda o plano como meta (`.moons/state/goals/<id>/goal.json`) e o orquestrador continua.
- `/reject <texto>` não guarda nada; o orquestrador recebe suas palavras e propõe de novo.
- `/edit` põe os passos no prompt como linhas `n. moon | título | prompt`: mude e envie.
- Com `--auto-approve` o plano é aprovado na hora. Cada resposta fica registrada em `approvals.jsonl`.
- Sem orquestrador, ou com um que não chama ferramentas: o `/goal` diz como corrigir.

Com o plano aprovado, o orquestrador delega um passo de cada vez:

- Cada passo pede sua aprovação antes, no chat dele: o passo, o moon e o prompt, marcado "mudou em relação ao plano" quando for diferente. `/approve` inicia a tarefa na própria worktree; `/approve-rest` também aprova os próximos passos da meta (cada um continua registrado); `/reject <texto>` devolve com o que mudar.
- Os relatórios da tarefa chegam ao chat do orquestrador, e você aprova ou rejeita o merge como sempre. Depois do merge (ou se ela falhar, ou você a cancelar), o orquestrador recebe o relatório, marcado como não confiável, e escreve o próximo passo a partir dele. Ele pode mudar um passo ou acrescentar um: você vê cada mudança antes de começar.
- Um passo rejeitado ou com falha duas vezes para a meta: o orquestrador pergunta o que fazer, e `/resume <id da meta>` deixa continuar.
- Uma meta pode ter um orçamento de tokens: `/goal --budget 200k <texto>`, ou `tasks.goal_budget` no `moons.yaml` para todas. Quando as tarefas dela o usam, a meta para: uma tarefa em andamento termina o turno e relata, e nenhum passo novo começa. `/resume <id da meta> --budget 400k` dá mais. `moons tasks show <tarefa>` mostra os tokens e o orçamento da meta.
- Quando todos os passos tiverem merge, a meta está concluída e o orquestrador avisa.

Quando nenhum moon serve para um passo, o orquestrador pode propor um novo, worker ou watcher: nome, provedor, propósito, tarefas e acesso aparecem no chat dele. `/approve` abre o assistente do `/new` na revisão, já preenchido, e o Enter escreve `.moons/moons/<nome>/moon.yaml`; `/edit` abre no primeiro passo; `/reject <texto>`, ou sair do assistente, recusa. Um nome já usado abre o assistente no nome. Só você cria um orquestrador. No `moons attach`, `/approve` escreve o moon como proposto, no servidor.

### Vários orquestradores

Um projeto pode ter mais de um orquestrador, por exemplo `backend-lead` e `frontend-lead`. Cada um roda as próprias metas: as tarefas de uma meta, seus relatórios e os alertas do watcher sobre elas chegam só ao orquestrador dela. `/goal` dá a meta:

1. ao orquestrador que `--to` nomeia: `/goal --to frontend-lead Adicione uma página de configurações`;
2. senão, ao orquestrador cujo chat está aberto;
3. senão, a `orchestrator.default` do `moons.yaml`;
4. senão, ao único. Com vários e nenhum desses, o `/goal` pede que você escolha.

```yaml
# .moons/moons.yaml
orchestrator:
  default: product-lead
```

`moons validate` recusa um default que não seja um orquestrador válido (`unknown_orchestrator`). Planos e aprovações dizem de qual orquestrador são, e `moons tasks` mostra a meta de uma tarefa como `meta g_… (frontend-lead)`.

**Submetas.** Um orquestrador pode dar um passo do plano a outro orquestrador: `list_templates` lista os outros orquestradores com `kind: orchestrator`. Delegar esse passo (depois do seu `/approve`, como sempre) faz dele uma submeta do outro orquestrador, que a planeja: o plano aparece como `… para a submeta g_mãe › g_filha`, e você o aprova como qualquer plano. Depois:

- Quando todos os passos da submeta são mesclados, o passo da meta-mãe fica pronto e o orquestrador dela recebe os relatórios da submeta, marcados como não confiáveis.
- Os tokens de uma submeta contam no orçamento dela e no de cada meta acima. Uma meta que para (duas falhas, ou o orçamento) para as submetas; `/resume` na meta-mãe as deixa continuar. Uma submeta que para sozinha conta como passo falho da meta-mãe, e o passo volta ao orquestrador dela.
- Uma cadeia tem no máximo 3 metas (`goal_too_deep`) e nunca volta a um orquestrador que já está nela (`orchestrator_cycle`).
- Com `remote:`, uma submeta não abre PR próprio: a meta do topo abre um quando termina.
- Só você cria um orquestrador; um orquestrador não pode propor outro.

Se o projeto não tem watcher, o orquestrador pode criar um, só de leitura, sem perguntar: o chat dele avisa, e as tarefas iniciadas a partir daí são vigiadas (os moons que já estão rodando, depois de reiniciar). Um alerta numa tarefa de um passo chega ao orquestrador como regra, gravidade e tarefa, nunca o texto encontrado, e ele decide se continua, muda os próximos passos ou pergunta a você. Um segredo vazado ainda pausa a tarefa, e só você a retoma (`moons resume <tarefa>`), mesmo com `--auto-approve`.


Em qualquer moon, digite:

```
/group "Layout da página de configurações no celular" @moon-ui @moon-dev #frontend
```

A aba do grupo abre. Os moons se revezam, cada um vendo o tema e os últimos turnos, e a barra de status conta turnos e tokens contra os limites. Acrescente `--max-turns 6` para algo curto.

- No limite o grupo para: `/extend [turnos]` continua, `/close` encerra.
- Um moon termina a resposta com `RESOLVED: <decisão>` quando acha que o tema está resolvido. O grupo fecha quando todos os membros concordam, ou assim que um moon com `lead: true` diz isso.
- `/close` encerra quando você quiser.

### Rode passos em ordem com um workflow

Um workflow roda operações conhecidas, tarefas e as suas aprovações em ordem, sem um modelo decidir a ordem. Escreva `.moons/workflows/ship.yaml`:

```yaml
apiVersion: moons/v1
kind: workflow
name: ship
steps:
  - {id: look, op: git.summary}
  - {id: fix, task: moon-dev, prompt: "Corrija o que a última revisão achou", needs: [look]}
  - {id: check, op: git.diff, needs: [fix]}
  - {id: ok, gate: "Posso entregar?", needs: [check], require: [check]}
```

Depois digite `/workflow run ship`. Cada passo começa quando os passos de que ele precisa (`needs`) terminam. Um passo de tarefa termina quando você aprova a mesclagem com `/approve`. O gate pergunta a você depois que o diff é conferido de novo com os arquivos como estão. Responda com `/workflow approve <execução> ok`, ou `/workflow reject <execução> ok <motivo>`. O `--auto-approve` nunca responde a um gate.

- `/workflow status [execução]` mostra cada passo, e `/workflow cancel <execução>` para tudo; os branches das tarefas ficam.
- Depois de reiniciar, a execução volta. Uma operação que pode ter mudado algo espera `/workflow resume <execução>`; ela não roda de novo sozinha.
- `moons workflow validate` confere os arquivos.

### Limite o que o projeto gasta

O `moons.yaml` pode limitar todas as chamadas de modelo do projeto:

```yaml
budget:
  max_tokens: 2000000   # as chamadas do projeto juntas
  max_calls: 500
tasks:
  task_budget: 200000   # uma tarefa
```

Antes de cada chamada o moons confere esses limites e, para uma tarefa, também o budget da meta dela. Quando um é atingido, a próxima chamada não é feita. Uma chamada que já está rodando termina e conta, então um limite pode ser passado por uma chamada: não são limites rígidos. Depois de 2 chamadas seguidas limitadas por taxa, nenhuma chamada é feita até você digitar `/budget project resume`. `/budget project` mostra o que foi usado (estimativas marcadas) e `/budget project raise <tokens> [chamadas]` dá mais. Veja o [ADR 0006](adr/0006-workflows-and-budgets.md).

### Rode as operações você mesmo

Para rodar as operações do moons sem modelo, ligar o pacote Go ou voltar atrás, veja [Deterministic first](deterministic-first.md) (em inglês). O [docs/operations.md](operations.md) lista as operações.

### Encurte os turnos seguintes de uma tarefa

A moon de uma tarefa reenvia toda a conversa a cada turno. Com isto no `moons.yaml`, um turno seguinte (depois de `/reject`, de um conflito ou de uma mensagem sua) envia todas as mensagens que a moon recebeu e a última resposta dela, e o manifesto da tarefa no lugar das outras respostas:

```yaml
tasks:
  context: manifest   # padrão: history
```

O manifesto são os registros do moons sobre a tarefa: o estado dela, os limites dela e as execuções salvas sobre os arquivos dela. Se ele não puder ser montado, o turno envia todo o histórico e o chat da tarefa avisa. O primeiro turno seguinte fica maior do que com `history`; os seguintes crescem mais devagar. Ainda não foi medido se economiza tokens. Veja o [ADR 0007](adr/0007-manifest-fed-task-turns.md).

## 5. Leia a decisão

Quando o grupo fecha, o provedor do primeiro membro escreve um resumo da decisão: a decisão, os próximos passos, os pontos em aberto e os tokens usados. Ele aparece no fim da aba do grupo e é postado em `#frontend` como mensagem `group_decision`. Todo moon de `#frontend` recebe o resumo do canal no contexto no próximo turno.

Se o resumo falhar (um erro do provedor, por exemplo), a transcrição continua salva; digite `/summarize` na aba do grupo para tentar de novo.

Grupos encerrados ficam na barra lateral como histórico somente leitura, também depois de reiniciar. Um grupo que ainda estava aberto quando você saiu volta pausado: `/resume` ou `/close`.

## Onde as coisas ficam

| O quê | Onde |
| --- | --- |
| Arquivos dos moons | `.moons/` (projeto) ou `~/.config/atlana-moons/` (global) |
| Conversas, canais, grupos | `.moons/state/` (projeto) ou `~/.local/share/atlana-moons/` |
| Tarefas delegadas | `.moons/state/tasks/<id>/`; as worktrees delas em `.moons/state/worktrees/` |
| Log | `~/.local/state/atlana-moons/moons.log` |
| Chaves de API | só no chaveiro do sistema |
