---
dex_contract: spt
version: 3
status: 'EXECUCAO'
owner: 'paula-planeja-spt (desenho) + sessao do repo (execucao)'
date: '2026-11-30'
workspace: 'C:\CodexProjetos\CLIProxyAPI'
abertura:
  contexto: 'Tier free do OpenCode e client-bound: CLI responde, API HTTP devolve 429 FreeUsageLimitError (ISSUE-LOCAL-0001, upstream #8620, memorias de 2026-11-24). O proxy so proxeia HTTP. F5/F6 medidos em 2026-11-30: opencode run executa ferramentas locais quando autenticado (comportamento esperado do agente de codigo; criou PWNED.txt no teste) e o provider limita o escopo por agent deny-all (CLI recusa tools, arquivo nao criado, exit 0). NDJSON real do CLI: step_start, text(part.text), tool_use, step_finish(reason,cost,tokens), error (medido 3x + fonte viva run.ts no mentor). Prompt por stdin funciona.'
  ferramentas: 'openai-compatibility como infra reusada (auth, /v1/models, prefix, alias, hot-reload, management, payload barrier); internal/runtime/executor como casa do executor; moego/json + moego/ojson obrigatorios; os/exec + bufio.Scanner; golang.org/x/sync para semaforo; .agents/scripts/start-proxy.ps1 para o smoke; opencode.cmd como executavel Windows (o bare opencode e script sh do npm).'
  mentor: 'mentor-documental-opencode (interrogado 4x: run.ts NDJSON, permissions, .opencode/agents/<nome>.md, OPENCODE_CONFIG_*); skill opencode-cli para o preflight operacional. Sem mentor Go na casa: contrato tecnico e docs/sdk-advanced.md + codigo do repo.'
origin: 'GO do dono em 2026-11-30 no workspace CLIProxyAPI: implementar executor CLI para o tier free do OpenCode, com decisao de arquitetura tomada pelo dono (campo aditivo command em openai-compatibility).'
goal:
  id: 'provider-cli-opencode-free-2026-11-30'
  title: 'Provider CLI para o tier free do OpenCode'
  objective: 'Servir os modelos free do OpenCode pelo CLIProxyAPI executando o CLI por requisicao com agent deny-all, sem tocar no comportamento HTTP dos providers existentes.'
context: 'O proxy so fala HTTP; o free do OpenCode exige o cliente. O CLI ja esta instalado e autenticado (opencode v2.2.0), responde por stdin e emite NDJSON tipado.'
problem: 'Nenhum cliente OpenAI-compativel consegue usar deepseek-v4.1-flash-free e demais free do Console porque a API direta responde 429.'
decision: 'Adicionar campo aditivo command em OpenAICompatibility e um executor nativo (CGO_ENABLED=0) que spawna o CLI com agent deny-all, traduz o NDJSON para chat.completion e declara os limites de streaming, tool calls e sessao.'
scope:
  include:
    - 'Campo command (path, args, agent, model-prefix, prompt-via, work-dir, max-concurrent, timeout-seconds) em OpenAICompatibility'
    - 'Executor nativo openai-compat com caminho CLI e tradutor NDJSON -> chat.completion'
    - 'Agent deny-all materializado de forma idempotente no work-dir configurado'
    - 'Testes unitarios RED->GREEN (parser, traducao, bloqueio de tool, config parse)'
    - 'Documentacao dos limites e smoke real do caminho CLI'
  exclude:
    - 'Alterar o comportamento HTTP de openai-compatibility quando command estiver ausente'
    - 'Streaming incremental real (o CLI e one-shot) e reconstrucao de tool calls'
    - 'Multi-turn/sessao persistente entre requests'
    - 'Mexer em internal/translator/ e nos demais providers'
requirements:
  - id: REQ-01
    statement: 'Campo command e opcional e aditivo; providers HTTP existentes seguem identicos.'
    criteria:
      - id: C-01
        statement: 'ParseConfigBytes aceita command e o executor HTTP nao muda quando command e nil.'
  - id: REQ-02
    statement: 'O executor spawna o CLI com prompt por stdin e captura stdout/stderr separados, sem segredo no config.yaml.'
    criteria:
      - id: C-02
        statement: 'Teste com binario fake prova stdin recebido e NDJSON parseado do stdout.'
  - id: REQ-03
    statement: 'A resposta do CLI vira chat.completion com content concatenado e usage quando step_finish trouxer tokens.'
    criteria:
      - id: C-03
        statement: 'Traducao de fixture real produz choices[0].message.content e usage coerentes.'
  - id: REQ-04
    statement: 'O escopo de ferramentas e declarado e limitado (requisito de produto ao expor o agente a clientes): agent deny-all exigido e verificado antes do spawn.'
    criteria:
      - id: C-04
        statement: 'O executor falha fechado quando o agent deny-all nao esta verificavel.'
      - id: C-07
        statement: 'Um evento tool_use com status completed aborta a requisicao com 502.'
  - id: REQ-05
    statement: '/v1/models anuncia os modelos do provider CLI via campo models existente.'
    criteria:
      - id: C-05
        statement: 'Smoke no proxy lista free-oc-deepseek-v4.1-flash-free quando configurado.'
  - id: REQ-06
    statement: 'gofmt, build e go test verdes, comparando com a baseline de 9 falhas conhecidas de ambiente.'
    criteria:
      - id: C-06
        statement: 'go build exit 0 e go test sem falha nova atribuivel a mudanca.'
plan:
  - 'A-01 escrever fixtures NDJSON a partir das linhas reais medidas'
  - 'A-02 teste RED do parser e da traducao'
  - 'A-03 struct de config + validacao + teste de parse v8'
  - 'A-04 runner CLI (LookPath .cmd, stdin, stderr, semaforo, ctx)'
  - 'A-05 tradução para chat.completion e ExecuteStream one-shot'
  - 'A-06 dispatch aditivo no OpenAICompatExecutor'
  - 'A-07 gofmt/build/test e comparacao de baseline'
  - 'A-08 smoke real no proxy com modelo Go (free bloqueado por quota)'
  - 'A-09 docs de limites + recibo + issue local'
tasks:
  - id: A-01
    action: 'Criar fixtures NDJSON a partir das saidas reais medidas (step_start, text, step_finish com tokens, error 429).'
    covers: [REQ-03]
    done_when: [C-03]
    depends_on: []
    evidence_requirements:
      - id: ER-01
        proves: [C-03]
        method: test
        procedure: 'go test -run TestParseOpencodeNDJSON ./internal/runtime/executor/ -v'
        expectation:
          kind: command_exit
          expected_exit_code: 0
  - id: A-02
    action: 'Teste RED do parser/traducao antes da implementacao.'
    covers: [REQ-03]
    done_when: [C-03]
    depends_on: [A-01]
    evidence_requirements:
      - id: ER-02
        proves: [C-03]
        method: test
        procedure: 'go test ./internal/runtime/executor/ -run TestOpencodeCLI falha antes e passa depois'
        expectation:
          kind: command_exit
          expected_exit_code: 0
  - id: A-03
    action: 'Adicionar OpenAICompatibilityCommand e campo Command (yaml command) com teste de ParseConfigBytes.'
    covers: [REQ-01]
    done_when: [C-01]
    depends_on: []
    evidence_requirements:
      - id: ER-03
        proves: [C-01]
        method: test
        procedure: 'go test ./internal/config/ -run TestParseCommandProvider -v'
        expectation:
          kind: command_exit
          expected_exit_code: 0
  - id: A-04
    action: 'Implementar runner do CLI: LookPath com .cmd/.exe, prompt via stdin, stderr separado, semaforo e ctx.'
    covers: [REQ-02]
    done_when: [C-02]
    depends_on: [A-02]
    evidence_requirements:
      - id: ER-04
        proves: [C-02]
        method: test
        procedure: 'go test ./internal/runtime/executor/ -run TestOpencodeCLIRunner -v'
        expectation:
          kind: command_exit
          expected_exit_code: 0
  - id: A-05
    action: 'Traduzir NDJSON para chat.completion e implementar ExecuteStream one-shot com [DONE].'
    covers: [REQ-03]
    done_when: [C-03]
    depends_on: [A-04]
    evidence_requirements:
      - id: ER-05
        proves: [C-03]
        method: test
        procedure: 'go test ./internal/runtime/executor/ -run TestOpencodeCLICompletion -v'
        expectation:
          kind: command_exit
          expected_exit_code: 0
  - id: A-06
    action: 'Dispatch aditivo no OpenAICompatExecutor e exigencia fail-closed do agent deny-all.'
    covers: [REQ-04]
    done_when: [C-04, C-07]
    depends_on: [A-05]
    evidence_requirements:
      - id: ER-06
        proves: [C-04, C-07]
        method: test
        procedure: 'go test ./internal/runtime/executor/ -run "TestEnsureOpenAICompatCLIAgentFileFailsClosedForCustomAgent|TestOpenAICompatCLIParseStreamRejectsCompletedTool" -v'
        expectation:
          kind: command_exit
          expected_exit_code: 0
  - id: A-07
    action: 'Rodar gofmt, build e go test comparando com a baseline das 9 falhas conhecidas.'
    covers: [REQ-06]
    done_when: [C-06]
    depends_on: [A-06]
    evidence_requirements:
      - id: ER-07
        proves: [C-06]
        method: command
        procedure: 'source .agents/scripts/go-env.sh && gofmt -l . && go build -o test-output ./cmd/server && go test ./... > .agents/receipts/W33-go-test.txt 2>&1; medir exit sem pipe'
        expectation:
          kind: command_exit
          expected_exit_code: 0
  - id: A-08
    action: 'Smoke real: subir o proxy e servir um modelo do provider CLI.'
    covers: [REQ-05]
    done_when: [C-05]
    depends_on: [A-07]
    evidence_requirements:
      - id: ER-08
        proves: [C-05]
        method: command
        procedure: 'start-proxy.ps1 + GET /v1/models e POST /v1/chat/completions no modelo configurado; saida salva em .agents/receipts/W33-smoke.txt'
        expectation:
          kind: command_exit
          expected_exit_code: 0
closure_gates:
  - 'Atualizar ISSUE-LOCAL-0001 com o resultado e o limite de quota free medido.'
  - 'Declarar limites (streaming one-shot, sem tool calls, sessao nova) na doc e no AGENTS local.'
  - 'Nenhum segredo no config.yaml; command sem chave.'
risks:
  - 'Quota free esgotada ate ~21:00 local de 2026-11-30 (retryAfterMs 18.3M): smoke do free bloqueado; usar opencode-go/gpt-6-luna para provar o caminho CLI.'
  - 'Spaw por requisicao: risco de exaustao de processos; mitigado por max-concurrent e ctx.'
  - 'opencode e script sh no Windows: resolucao por .cmd/.exe precisa de teste explicito.'
uncertainties:
  - 'Valores terminais de step_finish.reason nao estao totalmente enumerados (medidos stop/tool-calls); o parser deve tratar reason desconhecido como terminal depois da ultima mensagem.'
  - 'Quota free reabre em janela nao exata; o smoke do free-oc so sera possivel quando o fornecedor liberar.'
gates:
  - 'spt preflight retorna achados=0 antes da execucao.'
validation:
  - 'go test ./internal/runtime/executor/ ./internal/config/ -run OpencodeCLI|CommandProvider -v'
  - 'go build -o test-output ./cmd/server'
execution_prompt: |
  /GOAL
  Execute o trilho .agents/PLAN-TASKS/2026-11-30-provider-cli-opencode-free.md no workspace C:\CodexProjetos\CLIProxyAPI, mantendo o caminho HTTP de openai-compatibility intacto, com agent deny-all obrigatorio e limites declarados.
---

# Provider CLI para o tier free do OpenCode

Trilho criado em 2026-11-30 a partir do GO do dono e da decisao de arquitetura tomada na sessao (campo aditivo `command` em `openai-compatibility`).

## Forma exata do campo (decisao registrada 2026-11-30)

`openai-compatibility[]` ganha o bloco opcional `command` (aditivo; ausente mantem o caminho HTTP intacto):

| Campo YAML | Tipo | Default | Validacao |
|---|---|---|---|
| `command.path` | string | obrigatorio | resolvido por `LookPath`; no Windows `.cmd`/`.bat` executam via `cmd.exe /c` |
| `command.args` | lista | `[]` | quando vazio, o executor usa o subcomando `run`; quando presente, substitui a lista |
| `command.agent` | string | `proxy-deny` | agent deny-all; agent customizado sem arquivo falha fechado |
| `command.model-prefix` | string | vazio | prefixado ao modelo upstream (`opencode/`, `opencode-go/`) |
| `command.prompt-via` | `stdin`/`arg` | `stdin` | `stdin` evita o limite de linha de comando do Windows |
| `command.work-dir` | string | obrigatorio | diretorio do processo e raiz do agent gerenciado |
| `command.max-concurrent` | int | 2 | teto 64 |
| `command.timeout-seconds` | int | 0 | 0 = sem timeout local; o contexto da requisicao manda |
| `command.manage-agent-file` | bool | true | reescreve o agent gerenciado a cada execucao |

Criterios de aceite adicionais (bancada 2026-11-30):

- Teste negativo: com o agent deny-all, prompt que tenta escrever arquivo NAO cria o arquivo (medido: `PWNED2.txt` ausente).
- NDJSON: concatenar todos os `text`, terminar no `step_finish`, `error` aborta, stderr separado do stdout.
- Baseline das 9 falhas conhecidas medida antes/depois; falha antiga nao e regressao da mudanca.
- Free: smoke `nao_medido` ate a janela reabrir (~21:00); caminho CLI provado com `opencode-go/gpt-6-luna`.
- `go test`, `go build -o test-output ./cmd/server` e `gofmt` verdes no escopo tocado.
