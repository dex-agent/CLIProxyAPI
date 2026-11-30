---
id: ISSUE-LOCAL-0002
titulo: 'Preparacao da requisicao openai-compat duplicada entre o caminho HTTP e o CLI'
status: aberto
prioridade: P2
tipo: melhoria
tags:
  - '#tracker/issue'
  - '#tracker/executor'
  - '#tracker/clean-code'
aberto_por: sessao-provider-cli
origem: sessao
criado_em: '2026-11-30'
atualizado_em: '2026-11-30'
vinculos:
  - 'ISSUE-LOCAL-0001 (provider CLI do OpenCode)'
---

# ISSUE-LOCAL-0002 — Preparacao da requisicao openai-compat duplicada entre o caminho HTTP e o CLI

## Problema/objetivo

O caminho HTTP (`executeWithCredentials`) e o caminho CLI
(`prepareOpenAICompatCLIRequest`) repetem a mesma sequencia: traducao do payload,
`SetStringIfDifferent("model")`, `ApplyRequestThinkingDoc`,
`ApplyPayloadConfigWithRequestDoc` e serializacao final. Sao duas copias da
mesma politica; uma correcao futura em uma delas nao chega a outra.

Objetivo: extrair uma unica funcao de preparacao (payload traduzido + contexto de
resposta) usada pelos dois caminhos, sem mudar comportamento.

## Evidencias

- `internal/runtime/executor/openai_compat_executor.go`: sequencia de traducao e
  payload dentro de `executeWithCredentials`.
- `internal/runtime/executor/openai_compat_cli_executor.go`:
  `prepareOpenAICompatCLIRequest` repete a sequencia.
- Fonte clean-code reaberta: `temas/clean-code/source/extractions/2026-06-22-docling-ranges-full/range_0301_0360.md`
  — `## G30: Functions Should Do One Thing` (linha 785) e `## G34: Functions
  Should Descend Only One Level of Abstraction` (linha 849).
- CRG: `code-review-graph impact --files internal/runtime/executor/openai_compat_executor.go`
  devolveu 145 arquivos impactados (blast radius alto), por isso a unificacao
  ficou fora do bloco do provider CLI.

## Criterios de aceite

1. Uma unica funcao de preparacao usada por HTTP e CLI, com a mesma ordem de
   passos e as mesmas regras de payload.
2. Testes do executor e do caminho CLI verdes, sem mudanca de comportamento no
   fluxo HTTP.
3. Sem duplicacao da sequencia em `rg -n "ApplyPayloadConfigWithRequestDoc" internal/runtime/executor/`.

## Impacto e contexto

Duplicacao de politica em caminho de payload e o tipo de defeito que diverge em
silencio (barreira semantica aplicada de formas diferentes). O blast radius alto
exige Trilho proprio, nao um adendo.

## Lacunas

- Nao medido: diferenca de comportamento entre os dois caminhos para payloads
  nao-chat (responses/compact, imagens).
- Nao medido: custo de extracao sobre os 145 arquivos impactados.

## Dono da cura

Sessao do repo, com Trilho proprio; review pelo `oraculo-clean-code` e suite do
executor como prova.
