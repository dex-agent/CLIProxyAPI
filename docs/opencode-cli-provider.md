# CLI-backed provider (OpenCode free tier)

Some upstream tiers are **client-bound**: their HTTP API rejects requests while
the official CLI works. OpenCode's free Console models (`deepseek-v4.1-flash-free`
and friends) are the measured case: the HTTP endpoint returns
`429 FreeUsageLimitError` even with a valid credential, while
`opencode run` answers.

A CLI-backed `openai-compatibility` entry serves those models through the proxy
by executing the CLI once per request and translating its JSON event stream into
`chat.completion`.

## Configuration

```yaml
api-keys:
  openai-compatibility:
    - name: "opencode-cli"
      request-retry: 0
      disable-cooling: true
      command:
        path: "opencode.cmd"          # Windows npm shim; "opencode" alone is a POSIX script
        agent: "proxy-deny"           # deny-all agent (default)
        model-prefix: "opencode/"     # upstream model name sent to the CLI
        prompt-via: "stdin"           # stdin (default) or arg
        work-dir: "C:/Users/<you>/.agents/opencode-cli-workdir"
        max-concurrent: 2             # simultaneous CLI processes
        timeout-seconds: 0            # 0 = rely on the request context
      keys: []
      models:
        - name: "deepseek-v4.1-flash-free"
          alias: "free-oc-deepseek-v4.1-cli"
```

No credential lives in `config.yaml`: the CLI owns its own session, created by
`opencode auth login`. `command` is optional and additive; an entry without it
keeps the ordinary HTTP behaviour unchanged.

## What the executor does

1. Translates the inbound request to the OpenAI chat schema and applies the
   configured payload rules to that document (the payload stays the final
   semantic barrier).
2. Flattens `messages` into one text prompt (`ROLE: content` per message; text
   parts only).
3. Spawns `path [args...] run --format json --agent <agent> --model <prefix><model>`
   and writes the prompt to stdin.
4. Parses the NDJSON events (`step_start`, `text`, `tool_use`, `step_finish`,
   `error`) and builds a `chat.completion` with concatenated `text`, the last
   `step_finish` finish reason, and `usage` when `tokens` is present.
5. Returns the payload to the normal translation pipeline, so Claude/Gemini
   clients receive their own schema.

## Tool scope (product requirement)

An authenticated coding CLI is expected to run tools: measured on 2026-11-30,
`opencode run` executed a local write with no approval and created a file on
disk. That is the agent doing its job. The requirement here is **scope of use**:
once the authenticated agent is exposed to proxy clients, the provider must
declare and bound what it may do.

The executor therefore:

- requires a `work-dir` and keeps the CLI away from the proxy repository;
- writes a managed, text-only agent (`proxy-deny`) with
  `permissions: [{action: "*", resource: "*", effect: deny}]`;
- fails closed when a custom `agent` is configured but its file does not exist;
- aborts the request (502) if any `tool_use` event reports a `completed`
  execution, so a request never silently returns output produced by tools
  outside the configured scope;
- caps concurrent processes per provider (`max-concurrent`, bounded to 64).

`manage-agent-file: false` disables the managed file when an operator supplies
their own deny-all agent; it does not relax the tool-use gate.

## Declared limits

| Limit | Behaviour |
|---|---|
| Streaming | The CLI is one-shot. A streaming request receives one translated frame plus `[DONE]`; there is no token-by-token progress. |
| Tool calls | Never generated. The deny-all agent blocks them; a completed tool execution aborts the request. |
| Multi-turn | Each request starts a new CLI session; conversation state is not reused. |
| Usage | `usage` is reported only when the CLI emits `step_finish.tokens`; in non-TTY mode it sometimes ends after `text` without that event. `total_tokens` is derived as `input + output` because the CLI omits it. |
| Free quota | The upstream free tier enforces its own usage window; when exhausted the CLI returns `provider.free-limit` and the proxy answers `429`. |
| Token count | `/v1/messages/count_tokens` returns a local estimate (bytes/4); there is no CLI tokenizer. |

## Verification

```bash
curl -s -H "Authorization: Bearer <key>" http://127.0.0.1:8317/v1/models
curl -s -H "Authorization: Bearer <key>" -H "Content-Type: application/json" \
  -d '{"model":"free-oc-deepseek-v4.1-cli","messages":[{"role":"user","content":"Say OK"}]}' \
  http://127.0.0.1:8317/v1/chat/completions
```

Unit tests: `go test ./internal/runtime/executor/ -run OpenAICompatCLI -v` and
`go test ./internal/config/ -run CLICommand -v`.
