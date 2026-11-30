# Napkin — CLIProxyAPI

Ideias/táticas brutas desta sessão (promoção → GATILHOS-VIVOS quando validadas).

- (W-1) Go não no PATH do Windows — toolchain vivendo no module cache `go/pkg/mod/golang.org/toolchain@...`; acha-se por telemetria `AppData/Roaming/go/telemetry`.
- (W19) `rg` com o glob negativo `!**/.agents/**` zera qualquer busca enraizada em `~/.agents/...` (skills, workflow, memórias): o glob casa com o caminho da própria raiz. Medido por A/B em 2026-11-23; o mesmo glob numa raiz fora do `.agents` funciona. Para excluir uma subpasta, use glob relativo à raiz (ex.: `!**/TRACKER/**`) e confira a lista com um controle positivo.
- (W19) `sanitizar-scan.py --file` resolve o caminho pelo diretório corrente, não pelo `--root`: caminho relativo vira `erro-leitura`. Passar caminho absoluto.
- (W20) No Windows, `bash` chamado de dentro do Python cai no lançador do WSL (`System32\bash.exe`), que sai com 1 sem rodar nada. Um "esperado 1" passa sozinho. Chamar pelo caminho do Git (`$EXEPATH/bin/bash.exe`) e ler a saída antes de acreditar.
- (W20) O valor de controle de um gate de push precisa estar nos commits que o remoto ainda não tem. Valor de commit já publicado não acende o hook.
- (W21) Pasta ignorada inteira com arquivos versionados (`.agents` + `.agents/*` do upstream): todo arquivo novo some em silêncio e o `git add` de arquivo versionado sai com exit 1. Cura: remover a regra nua do diretório (ela bloqueia re-inclusão), manter `dir/*` como padrão e negar só o que é estado vivo. Conferir com `git check-ignore -v` nas duas direções.
- (W21) `fechar-git.ps1 -Caminhos` com barra invertida no Git Bash vira caminho inválido. Usar `a/b.md` (barra normal).
- (W21) Primeira tag de um fork sem tags: `release.yaml` monta o changelog de todo o histórico e a release cai com HTTP 422 (`body is too long`). Cura usada: tag de base no commit do upstream + re-executar os jobs que falharam.
- (W21) Job `darwin-arm64` (runner `macos-15`) fica 15 minutos na fila e é cancelado sem executar passo, neste fork. `macos-15-intel` funciona.
- (W27) `meta-zcode.mjs` devolve `CLI version probe failed` sem `ZCODE_CLI_PATH`. Exportar `ZCODE_CLI_PATH="$LOCALAPPDATA/Programs/ZCode/resources/glm/zcode.cjs"` antes. Ele lista os modelos que o ZCode expõe aos agents, sem inferência.
- (W27) `list-zcode-models.mjs --help` não mostra ajuda: executa e grava `artifacts/models.json` dentro do pacote da skill. Ler o cabeçalho do arquivo em vez de chamar `--help`.
- (W27) Pedido pendente do dono que não vira item no `PENDENTES.md` some na próxima compactação e é reaprendido do zero. Virar item na hora, com dono e quando.
- (W33) `opencode.cmd` sem o subcomando `run` trata `--format/--agent/--model` como flags globais e sai com "Unrecognized flag" (exit 1) — não é falha de auth. O executor monta `run` por padrão quando `command.args` está vazio.
- (W33) `opencode` no `%APPDATA%\npm` é script `#!/bin/sh` (298 bytes); `CreateProcess` não o executa. Funciona `opencode.cmd` via `cmd.exe /c`. `exec.LookPath` acha, mas o wrap `cmd.exe /c` é obrigatório para `.cmd`/`.bat`.
- (W33) `opencode run --format json` executa ferramentas locais quando o CLI esta autenticado (criou `PWNED.txt` no teste) — comportamento esperado do agente de codigo. Requisito de PRODUTO ao expor via proxy: limitar o escopo com agent deny-all (`.opencode/agents/<nome>.md`, `mode: primary`, `permissions: [{action: "*", resource: "*", effect: deny}]`), que bloqueia e nao cria o arquivo.
- (W33) Em modo não-TTY o CLI nem sempre emite `step_finish`: a saída pode terminar em `text`. `usage` fica condicional; `tokens` não traz `total` (derive `input + output`).
- (W33) `SanitizeOpenAICompatibility` descarta entradas com `base-url` vazio; um provider CLI (sem URL) precisa da exceção `e.Command != nil`.
- (W33) `expandV8Groups` faz `deepCopyNode(group)` para `openai-compatibility`, então campo novo no grupo sobrevive ao layout v8; `keys` é obrigatório e aceita `[]`.
- (W33) `gofmt -l` acusa o arquivo INTEIRO quando o working tree está CRLF; validar formatação numa cópia LF (`tr -d '\r'`) antes de concluir que há drift.
