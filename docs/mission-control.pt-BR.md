# Mission Control

*[English](mission-control.md)*

O Mission Control é uma segunda tela dos mesmos moons: o que espera por você, o que a equipe está fazendo e o que cada resposta mudaria. É uma prévia e você a liga. A tela clássica continua sendo a padrão, e tudo o que ela faz segue funcionando.

## Abrir

```sh
moons --ui mission                      # aqui
moons attach --ui mission               # um `moons serve` nesta máquina
moons attach --ui mission user@host     # um em outra máquina
```

`/ui` alterna entre as duas telas a qualquer momento. Um rascunho, um turno em andamento e tudo o que espera ficam como estão. A escolha não é salva: o próximo `moons` abre a tela clássica de novo.

Funciona a partir de 80 colunas por 24 linhas. Com menos de 60 colunas, a barra lateral some. Com `NO_COLOR` definido não há cor, e com um locale que não é UTF-8 as marcas são ASCII puro. Todo estado tem uma palavra: a cor nunca é o único sinal.

## Navegar

| Tecla | O que faz |
| --- | --- |
| Tab | Vai da barra lateral ao painel, ou de um botão a outro no que está aberto |
| ↑ ↓ | Move ou rola |
| Enter | Abre a linha selecionada ou aperta o botão. Na linha do menu lateral da tela que já está aberta, vai para essa tela: na Missão, para a próxima decisão |
| Esc | Fecha o que está por cima |
| `m` `f` `c` | Missão, Frota, Comunicações |
| `l` `g` `e` | Atividade, Git, Evidências e segurança |
| `s` | Filtra, na Frota |
| `b` | Esconde ou mostra a barra lateral |
| `/` | Digita um comando no chat |
| `?` | Lista todas as teclas |

Comunicações são os chats clássicos, com todos os comandos. Shift+Tab volta de lá.

## Responder a uma decisão

1. O canto de cima à direita diz quantas decisões esperam. **Próxima decisão**, na Missão, lista todas: merges, planos, delegações, moons e grupos propostos, etapas de workflow, permissões e scripts. Embaixo do merge de uma tarefa, diz quais arquivos ela mudou e o que foi pedido a ela.
2. Aperte Enter em uma. O painel dela diz quem pede, o quê, e o que cada resposta faria. Ele abre em **Voltar**, então um segundo Enter só o fecha.
3. Vá até **Aprovar** ou **Recusar** com Tab e aperte Enter. Nenhuma letra responde a uma decisão. Os botões respondem àquele pedido e a nenhum outro.
4. **Recusar** pede o motivo. Enter vai para o botão Enviar, e Enter de novo envia.

Para o merge de uma tarefa, o painel também mostra:

- **o relatório**, o commit que ela oferece e o branch em que ele entraria;
- **o que o impede**, como mudanças sem commit na sua pasta. Aprovar fica desligado enquanto algo impede. Resolva e aperte **Verificar de novo**;
- **os conflitos prováveis**, que não impedem: um merge com conflito é desfeito e volta para a tarefa;
- **os arquivos mudados**: **Próximo arquivo** mostra cada patch.

Em um chat, um cartão amarelo acima do campo de mensagem diz quando aquele chat espera por você, enquanto esperar. Quando algo chega em outro lugar, um aviso pequeno aparece por 8 segundos e o contador fica. O aviso volta para o que ainda espera: quando você responde a outra coisa e uma vez por minuto. Nenhum dos dois usa teclas, então você pode continuar digitando. De um chat que espera, Shift+Tab vai para a Missão com aquela decisão selecionada, e Enter a abre. `/approve` no chat também funciona, sem a revisão. No chat da própria tarefa, ele não precisa do ID. Em outro lugar, digite `/approve` e um espaço: aparece a lista das tarefas que esperam, ↑ e ↓ escolhem uma, e Tab ou Enter escreve o ID. Outro Enter aprova.

Revisar não muda nada no seu repositório. Aprovar mescla o commit que você revisou no branch que você viu. Se a tarefa enviou outro relatório ou o branch mudou desde então, nada é mesclado e o painel mostra o novo estado.

Uma tarefa que só relatou não tem nada para mesclar. Você pode aprová-la mesmo com mudanças sem commit na sua pasta.

Algumas respostas ainda são dadas no chat (**Abrir a conversa** leva até lá): editar um plano ou um grupo com `/edit`, o assistente de um moon novo e o `/approve` de uma tarefa que rodou em outra máquina.

### Escolha a força do destaque

O que espera por você fica destacado no contador, na barra lateral e nas listas, com o texto "esperando você". Quando chega, e quando o aviso volta, o destaque pulsa por até 5 segundos e depois fica parado.

Para mudar isso, crie `~/.config/atlana-moons/screen.yaml` com uma linha:

```yaml
attention: highlight
```

- `pulse`: o destaque, com o pulso curto. É o padrão.
- `highlight`: o destaque, sem nenhum movimento.
- `neutral`: sem destaque, e os estados do Mission Control em cores neutras. O texto e os sinais ficam.

O arquivo é seu, não do projeto: o `moons.yaml` não tem isso, então cada pessoa da equipe escolhe o seu. O moons lê o arquivo ao iniciar e nunca escreve nele. Com `moons attach`, vale o arquivo da máquina em que você digita. Se ele tiver um erro, o moons avisa e usa o padrão. Com `NO_COLOR` definido, nada pulsa.

## Ver o que está acontecendo

### Missão

- **Metas** mostram quantos dos seus passos foram aprovados e qual está em andamento. "Todos os passos registrados aprovados" quer dizer só isso, não que o trabalho maior acabou.
- **Tarefas** mostram o que o worker está fazendo. Depois de um minuto sem nada do provedor, a linha diz há quanto tempo. Isso não é uma falha: alguns modelos pensam por minutos, e alguns provedores não dizem nada até terminar. Em um caso o turno termina sozinho: veja [abaixo](#perguntas) a pergunta sobre um turno em silêncio.
- **Workflows, o orçamento e os três alertas mais recentes** vêm abaixo.
- **Detalhes:** Enter em uma linha os mostra. Os de uma tarefa têm **Atividade**, **Relatório completo** e **Git**.
- **Relatório completo** mostra a última resposta inteira. Os chats recebem no máximo 8 KiB dela: o começo, o fim e uma nota do que ficou de fora. Quando só resta a versão curta (a tarefa rodou em outra máquina, ou o registro dela sumiu), a tela avisa.

### Frota

Cada orquestrador com suas metas, submetas e tarefas abertas, depois as tarefas que você mesmo delegou, os outros moons, os watchers e os moons que um orquestrador propôs mas ninguém criou. `s` filtra por qualquer parte de uma linha. O provedor e o modelo são os do arquivo de cada moon; o moons não verifica aqui se eles respondem.

### Atividade

Cada turno, chamada de ferramenta, pergunta e aviso da equipe, com a duração. Enter mostra a entrada e a saída de uma chamada. A lista acompanha a linha mais nova até você subir; End volta a acompanhar.

- Fica só na memória e some quando o moons para.
- Guarda as últimas 500 linhas de cada moon ou tarefa, os primeiros 4 KiB de uma entrada e as duas pontas de uma saída com mais de 64 KiB.
- **falhou** quer dizer que o provedor disse que a chamada falhou, não que a tarefa falhou.
- Só as CLIs do Claude e do OpenCode informam chamadas de ferramentas, e o OpenCode só quando terminam. Nos outros provedores você vê os turnos.

### Git

O branch do projeto, a distância até o upstream segundo o último fetch, o que mudou, os nomes dos arquivos fora do git, as tarefas com um branch aqui e os 50 commits mais novos. Enter em um arquivo mostra o patch dele. Para uma tarefa, as mudanças com e sem commit ficam separadas.

Ele só lê e nunca faz fetch. A leitura acontece quando você abre; `r` lê outra vez. Não é uma revisão de merge: o painel de decisão e o `/approve` verificam tudo de novo.

### Evidências e segurança

Tab vai de uma parte à próxima.

- **Execuções salvas:** os 50 resultados mais novos de `moons op` e das operações de workflows. Uma execução salva diz o que valia na hora. Uma que foi editada ou copiada de outro projeto aparece como ilegível.
- **Alertas:** os 100 mais novos do watcher, com o que o moons fez. Não dá para marcar como lido.
- **O que cada moon pode fazer:** o `access` que o arquivo dele define e como o provedor impõe isso. Não cobre ferramentas que as configurações do seu provedor adicionam.
- **Tokens:** o mesmo relatório do `/usage`. Um custo que o provedor não informou aparece como desconhecido, não como zero.

O moons lê tudo isso a cada 2 segundos. O que ele não consegue ler aparece como desconhecido, e o que não lê há 10 segundos, como possivelmente desatualizado. Segredos conhecidos são retirados da atividade, dos relatórios, dos patches e das evidências; um segredo de um formato que o moons não conhece ainda pode aparecer.

## Voltar atrás

**Para a tela clássica:** digite `/ui`, ou inicie o `moons` sem `--ui mission`. Não há nada para converter ou limpar.

**Para a v0.11.0:**

1. Pare todo `moons` e `moons serve` do projeto, em cada máquina de onde você se conecta.
2. Instale a v0.11.0 em todas: `go install github.com/atlana-ai-hq/atlana-moons/cmd/moons@v0.11.0`. As duas pontas do `moons attach` precisam da mesma versão.
3. Inicie. Seus arquivos de moons, o `moons.yaml` e o `.moons/state/` são os mesmos: a v0.12.0 não move arquivos e só adiciona um `.moons/state/goals.lock` vazio. A v0.11.0 ignora esse arquivo e o seu `screen.yaml`. As tarefas em andamento voltam pausadas, como depois de qualquer reinício.

O que você perde está no [changelog](../CHANGELOG.md) (em inglês), inclusive as correções de segurança. Na v0.11.0, um `y` digitado no meio de uma mensagem pode responder a uma pergunta de permissão, e o `/approve` pode apagar trabalho que uma tarefa não colocou em um commit.

## Perguntas

**Aprovar diz "bloqueado". E agora?** O painel lista cada motivo. Quase sempre a sua pasta tem mudanças sem commit: faça o commit ou um stash e aperte **Verificar de novo**.

**Uma tarefa não diz nada há dez minutos. Travou?** O moons não tem como saber: só sabe que o provedor não enviou nada. Abra a **Atividade** da tarefa para ver a última coisa que ela fez, e use `/cancel <tarefa>` se não quiser esperar. O branch dela fica.

**O moons para algum turno em silêncio?** Em um caso. Quando a CLI do Codex, do Gemini, do Grok ou do OpenCode não imprime nada nos primeiros 5 minutos de um turno, o moons a encerra e mostra um erro. Se o moon tem um modelo reserva, o mesmo pedido vai para ele, e um passo de workflow com `retries` pode tentar de novo. Uma CLI que já imprimiu algo nunca é encerrada por ficar quieta, e o Claude e as chaves de API não têm esse limite. Os 5 minutos não podem ser mudados.

**O relatório termina com uma pergunta. Onde eu respondo?** Abra o **Relatório completo** para ler tudo e responda com **Recusar** e o seu texto: a mesma tarefa continua com ele.

**Fechei o terminal enquanto algo esperava.** Com o `moons serve`, conecte de novo e aquilo ainda espera. O chat de um moon que está trabalhando mostra o que foi pedido e a resposta até ali, e continua a partir daí. Os chats de turnos que já terminaram começam vazios: leia a última resposta de uma tarefa no **Relatório completo** dela. Sem ele, as tarefas em andamento voltam pausadas, e um merge que esperava continua esperando. Uma pergunta de permissão termina junto com o turno dela.

**Como seleciono texto com o mouse?** O moons usa o mouse para cliques e rolagem, então segure uma tecla enquanto arrasta: Fn no Terminal do macOS (Option em algumas versões), Option no iTerm2 e Shift na maioria dos outros.

**Há dois terminais conectados. Quem responde?** O primeiro. O outro vê a decisão sair da lista.

**O Mission Control chama um modelo?** Não. Ele mostra o que o moons já sabe. Só as suas mensagens, tarefas e metas chamam modelos.

**Um moon diz que não tem acesso a uma ferramenta que meu provedor tem.** O moons não repassa o que você configurou no app do provedor. Um moon tem as ferramentas que o arquivo dele dá.

**Aparece "pode estar desatualizado".** A conexão ou o servidor está lento. A tela mantém o que leu por último. Nada é aprovado com dados velhos: uma resposta é sempre verificada de novo.

Mais (em inglês): [ADR 0009](adr/0009-mission-control-shell.md) (a tela), [ADR 0010](adr/0010-mission-overview-protocol.md) e [ADR 0011](adr/0011-decision-panel.md) (o que um servidor envia e como uma revisão é verificada), [ADR 0012](adr/0012-engineering-views.md) (Atividade, Git, Evidências).
