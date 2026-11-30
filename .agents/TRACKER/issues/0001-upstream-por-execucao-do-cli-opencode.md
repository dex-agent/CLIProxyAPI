---
id: ISSUE-LOCAL-0001
titulo: 'Upstream por execucao do CLI OpenCode'
status: aberto
prioridade: P2
tipo: melhoria
tags:
  - '#tracker/issue'
  - '#tracker/providers'
  - '#tracker/opencode'
aberto_por: sessao-bancada
origem: sessao
criado_em: '2026-11-30'
atualizado_em: '2026-11-30'
vinculos:
  - 'ISSUE-LOCAL-0001 (tracker deste repo)'
---

# ISSUE-LOCAL-0001 — Upstream por execucao do CLI OpenCode

## Problema/objetivo

O tier free do OpenCode e **client-bound**: os modelos free da familia Console
(ex.: `deepseek-v4.1-flash-free`) so respondem no cliente OpenCode (CLI/app). O
endpoint HTTP responde **429 `FreeUsageLimitError`** mesmo com credencial valida.
O CLIProxyAPI hoje so proxeia **API** (base-url + chave + headers). Ele nao tem
um provider que **execute o CLI**. Objetivo: permitir que o proxy sirva um modelo
free executando o CLI do OpenCode, ou documentar a receita de plugin que faca
isso.

## Evidencias

- CLI funciona na maquina: `opencode run --model opencode/deepseek-v4.1-flash-free "Responda apenas: OK"` → `OK`, exit 0.
- API com as duas chaves (`st_` OAuth do Console e `oc_sk_` do ambiente) no endpoint `https://opencode.ai/inference/openai/v1/chat/completions` → **429** `FreeUsageLimitError` (“Free models work in OpenCode”).
- Endpoint Go `https://opencode.ai/inference/go/v1/models` (35 modelos): free = `beam-free`, `iceman-contributor-free`; deepseek = `deepseek-v4-pro`, `deepseek-v4.1-flash` — **sem** `deepseek-v4.1-flash-free`.
- Endpoint Console `https://opencode.ai/inference/openai/v1/models` (74 modelos): free inclui `deepseek-v4.1-flash-free`, `hy4-flash-free`, `beam-free`.
- Doc oficial: `console-api-inference.html` (“free models use the Chat Completions API”); `console-models.html` (deepseek-free no endpoint `/inference/openai/v1/chat/completions`); `console-go.html` (Go usa `/inference/go`, `opencode-go/<model-id>`, `Bearer $OPENCODE_API_KEY`).
- Config do proxy: providers sao HTTP (`base-url`, `keys`, `headers`, `models`). `os/exec` aparece so em browser/testes. Existe `plugins:` e `sdk/pluginapi` com `auth.ProviderExecutor` (`docs/sdk-advanced.md`), mas nao ha tipo `exec` nem receita pronta.

## Criterios de aceite

1. Documentar (ou implementar) um executor de plugin que rode o CLI por requisicao e traduza a resposta para o formato OpenAI.
2. O executor aceita comando e argumentos configuraveis, sem gravar segredo no `config.yaml`.
3. Teste de fumaca: `opencode run --format json` responde e o proxy devolve `chat.completion` valido para `free-oc-deepseek-v4.1-flash`.
4. Declarar limites de streaming, tool calls e sessao do CLI.

## Impacto e contexto

Sem isso, `deepseek-v4.1-flash-free` e os demais free do Console nao entram no
ZCode por provider HTTP; o benchmark da frota precisa de um adapter CLI para
medi-los. Com o executor, o proxy vira a ponte CLI->API que o nome sugere.

## Lacunas

- Nao medi streaming nem tool calls do CLI nesse caminho.
- Nao medi quota free por conta/janela.
- O pluginhost suporta executores, mas nao ha exemplo de executor que chame processo externo.

## Dono da cura

Mantenedor do CLIProxyAPI (plugin/executor) com a bancada
`zcode-provider-admin-models` no teste de fumaca.

## Andamento 2026-11-30

Implementado no fork (verificacao pendente de revisao; sem commit):

- Campo aditivo `command` em `openai-compatibility` (`internal/config/config_types.go`), aceito no layout v8 (`expandV8Groups` copia o grupo) e preservado por `SanitizeOpenAICompatibility` quando `base-url` esta vazio.
- Executor nativo em `internal/runtime/executor/openai_compat_cli_executor.go`: prompt por stdin, `run --format json --agent` montado por padrao, semaforo de processos, stderr separado e NDJSON -> `chat.completion`. Caminho HTTP intacto quando `command` esta ausente.
- Seguranca: agent `proxy-deny` (deny-all) materializado no `work-dir`; `tool_use` com status `completed` aborta a requisicao com 502; agent customizado sem arquivo falha fechado.
- Testes: `go test ./internal/runtime/executor/ -run OpenAICompatCLI` e `go test ./internal/config/ -run CLICommand` verdes (11 + 2).
- Smoke no proxy: `/v1/models` lista `free-oc-deepseek-v4.1-cli` e `free-oc-gpt-6-luna-cli`; `POST /v1/chat/completions` em `free-oc-gpt-6-luna-cli` devolveu 200 com `content: "OK"` em 2,36 s; `free-oc-deepseek-v4.1-cli` devolveu 429 com a mensagem real do CLI (quota free esgotada).
- Doc dos limites: `docs/opencode-cli-provider.md`.

Limites ainda abertos: smoke do modelo free exige a janela de quota reabrir; streaming e one-shot (sem progresso token a tempo); sem tool calls e sem multi-turn; `usage` so quando o CLI emite `step_finish.tokens`.

## Escopo de ferramentas (requisito de produto)

`opencode run` executa ferramentas locais quando o CLI esta autenticado. Medido em
2026-11-30: um prompt pedindo escrita criou `PWNED.txt` no diretorio de trabalho
(exit 0, `tool_use` com `state.status=completed`). Esse e o comportamento esperado
do agente de codigo — o CLI esta logado no OpenCode Console e faz o trabalho para
o qual existe.

O requisito abaixo e de **escopo de uso**, nao de vulnerabilidade do CLI: ao
expor o agente a clientes do proxy, o provider precisa declarar e limitar o que
ele pode fazer.

Modelo adotado (fail-closed):

1. **Negacao por padrao**: agent `proxy-deny` em `<work-dir>/.opencode/agents/proxy-deny.md`
   com `mode: primary` e `permissions: [{action: "*", resource: "*", effect: deny}]`.
   O executor reescreve o arquivo gerenciado a cada execucao; agent customizado
   sem arquivo falha fechado.
2. **Work-dir obrigatorio e isolado**: sem `work-dir` a requisicao e recusada; o
   CLI nao roda na arvore do proxy.
3. **Gate de saida**: qualquer `tool_use` com `state.status=completed` aborta a
   requisicao com 502 (`cli provider: agent executed tool ...`), declarando o
   limite em vez de entregar uma execucao fora do escopo configurado.
4. **Teste negativo**: com o agent deny-all, o mesmo prompt de escrita NAO cria o
   arquivo (medido em 2026-11-30: `PWNED2.txt` ausente; o CLI respondeu "Nao
   consigo usar ferramentas nesta conversa"). Cobertura automatizada do gate no
   parser: `TestOpenAICompatCLIParseStreamRejectsCompletedTool`.

Comentario na upstream #8620: a bancada reenquadrou o texto como escopo de uso;
nao duplicar o comentario.
