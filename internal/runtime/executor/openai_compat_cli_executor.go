package executor

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
	log "github.com/sirupsen/logrus"
)

const (
	openAICompatCLIPromptViaStdin = "stdin"
	openAICompatCLIPromptViaArg   = "arg"
	openAICompatCLIDefaultAgent   = "proxy-deny"
	openAICompatCLIDefaultConc    = 2
	openAICompatCLIMaxLineBytes   = 16 << 20
	openAICompatCLIStderrLimit    = 4 << 10
)

// openAICompatCLIDenyAgent is the managed, text-only agent. It removes every
// tool capability so a client cannot execute code on the proxy host through the
// upstream CLI.
//
// Deny the named tool actions, never `action: "*"`: measured on 2026-12-01, a
// wildcard deny makes OpenCode answer 429 FreeUsageLimitError for free models,
// while the same agent with named actions answers normally and still refuses
// every tool. The runner also aborts on any completed tool_use, so an action
// that a future CLI version adds fails closed instead of executing.
//
// Both spellings of the same capability are listed because the documentation and
// the 2.2.0 session database disagree (shell/bash, question/ask_user). Tools of
// external MCP servers use a per-server action name and stay covered by the
// tool_use gate.
//
// `execute` is deliberately NOT denied here: measured 2026-12-01, denying it in
// the agent makes free models answer 429, and `effect: ask` does not block it
// (an unattended run auto-approves). It stays available and the runner's
// tool_use gate (502 on a completed execution) is the backstop; see the doc.
const openAICompatCLIDenyAgent = `---
description: CLI-backed proxy agent (text only)
mode: primary
permissions:
  - action: shell
    resource: "*"
    effect: deny
  - action: bash
    resource: "*"
    effect: deny
  - action: edit
    resource: "*"
    effect: deny
  - action: write
    resource: "*"
    effect: deny
  - action: patch
    resource: "*"
    effect: deny
  - action: read
    resource: "*"
    effect: deny
  - action: glob
    resource: "*"
    effect: deny
  - action: grep
    resource: "*"
    effect: deny
  - action: list
    resource: "*"
    effect: deny
  - action: webfetch
    resource: "*"
    effect: deny
  - action: websearch
    resource: "*"
    effect: deny
  - action: skill
    resource: "*"
    effect: deny
  - action: subagent
    resource: "*"
    effect: deny
  - action: task
    resource: "*"
    effect: deny
  - action: todowrite
    resource: "*"
    effect: deny
  - action: ask_user
    resource: "*"
    effect: deny
  - action: question
    resource: "*"
    effect: deny
  - action: models
    resource: "*"
    effect: deny
  - action: session_move
    resource: "*"
    effect: deny
  - action: session_rename
    resource: "*"
    effect: deny
  - action: worktree_create
    resource: "*"
    effect: deny
  - action: worktree_list
    resource: "*"
    effect: deny
  - action: opencode_list_mcp_resources
    resource: "*"
    effect: deny
  - action: opencode_read_mcp_resource
    resource: "*"
    effect: deny
  - action: external_directory
    resource: "*"
    effect: deny
---
You are a text-only assistant. Never use tools.
`

// openAICompatCLIResult is the normalized outcome of one CLI run.
type openAICompatCLIResult struct {
	Text             string
	SessionID        string
	FinishReason     string
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CostUSD          float64
}

var openAICompatCLISemaphores sync.Map // provider|path -> chan struct{}

// openAICompatCLISemaphore returns the process cap for one provider entry.
// A provider that spawns an unbounded number of CLIs is a local resource
// exhaustion vector, so the cap is bounded even when the value is invalid.
func openAICompatCLISemaphore(key string, limit int) chan struct{} {
	if limit <= 0 {
		limit = openAICompatCLIDefaultConc
	}
	if limit > 64 {
		limit = 64
	}
	if existing, ok := openAICompatCLISemaphores.Load(key); ok {
		return existing.(chan struct{})
	}
	created := make(chan struct{}, limit)
	actual, _ := openAICompatCLISemaphores.LoadOrStore(key, created)
	return actual.(chan struct{})
}

// commandProvider reports the CLI command for an OpenAI-compat entry.
func commandProvider(compat *config.OpenAICompatibility) *config.OpenAICompatibilityCommand {
	if compat == nil || compat.Command == nil {
		return nil
	}
	return compat.Command
}

func openAICompatCLIAgent(command *config.OpenAICompatibilityCommand) string {
	agent := strings.TrimSpace(command.Agent)
	if agent == "" {
		return openAICompatCLIDefaultAgent
	}
	return agent
}

func openAICompatCLIAgentFile(workDir, agent string) string {
	return filepath.Join(workDir, ".opencode", "agents", agent+".md")
}

func openAICompatCLIManageAgent(command *config.OpenAICompatibilityCommand) bool {
	if command.ManageAgentFile != nil {
		return *command.ManageAgentFile
	}
	return true
}

// ensureOpenAICompatCLIAgentFile guarantees the managed deny-all agent exists.
// Without a deny-all agent the upstream CLI executes local tools by default, so
// the executor fails closed instead of guessing.
func ensureOpenAICompatCLIAgentFile(command *config.OpenAICompatibilityCommand) error {
	workDir := strings.TrimSpace(command.WorkDir)
	if workDir == "" {
		return statusErr{code: http.StatusBadRequest, msg: "cli provider: work-dir is required"}
	}
	agent := openAICompatCLIAgent(command)
	path := openAICompatCLIAgentFile(workDir, agent)
	if openAICompatCLIManageAgent(command) && agent == openAICompatCLIDefaultAgent {
		if errMkdir := os.MkdirAll(filepath.Dir(path), 0o755); errMkdir != nil {
			return statusErr{code: http.StatusBadGateway, msg: "cli provider: create agent dir: " + errMkdir.Error(), cause: errMkdir}
		}
		// Rewrite only when the content differs: a hand-edited copy that allows
		// tools would silently expose the host, and a needless write invalidates
		// the CLI's agent cache.
		current, errRead := os.ReadFile(path)
		if errRead == nil && string(current) == openAICompatCLIDenyAgent {
			return nil
		}
		if errWrite := os.WriteFile(path, []byte(openAICompatCLIDenyAgent), 0o644); errWrite != nil {
			return statusErr{code: http.StatusBadGateway, msg: "cli provider: write managed agent: " + errWrite.Error(), cause: errWrite}
		}
		return nil
	}
	if _, errStat := os.Stat(path); errStat != nil {
		return statusErr{
			code: http.StatusBadRequest,
			msg:  fmt.Sprintf("cli provider: agent %q not found at %s; create a deny-all agent or enable manage-agent-file", agent, path),
		}
	}
	return nil
}

// resolveOpenAICompatCLICommand resolves the executable and the transport
// prefix needed to run it. Windows cannot CreateProcess a .cmd shim directly,
// so batch files run through cmd.exe /c.
func resolveOpenAICompatCLICommand(path string) (string, []string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil, statusErr{code: http.StatusBadRequest, msg: "cli provider: command.path is required"}
	}
	resolved := path
	if !strings.ContainsAny(path, `/\`) {
		located, errLook := exec.LookPath(path)
		if errLook != nil {
			return "", nil, statusErr{code: http.StatusBadGateway, msg: "cli provider: executable not found: " + path, cause: errLook}
		}
		resolved = located
	}
	ext := strings.ToLower(filepath.Ext(resolved))
	if runtime.GOOS == "windows" && (ext == ".cmd" || ext == ".bat") {
		comspec := os.Getenv("COMSPEC")
		if strings.TrimSpace(comspec) == "" {
			comspec = "cmd.exe"
		}
		return comspec, []string{"/c", resolved}, nil
	}
	return resolved, nil, nil
}

// buildOpenAICompatCLIPrompt flattens the OpenAI chat payload into one text
// prompt. Content parts are reduced to their text.
func buildOpenAICompatCLIPrompt(payload []byte) string {
	doc := ojson.NewDoc(payload)
	messages := doc.Get("messages")
	if !messages.Exists() {
		return ""
	}
	var b strings.Builder
	messages.ForEach(func(_, message ojson.Result) bool {
		role := strings.TrimSpace(message.Get("role").String())
		content := message.Get("content")
		text := ""
		switch content.Type {
		case ojson.String:
			text = content.String()
		default:
			var parts []string
			content.ForEach(func(_, part ojson.Result) bool {
				if strings.TrimSpace(part.Get("type").String()) == "text" {
					if t := part.Get("text").String(); t != "" {
						parts = append(parts, t)
					}
				}
				return true
			})
			text = strings.Join(parts, "\n")
		}
		if strings.TrimSpace(text) == "" {
			return true
		}
		if role == "" {
			role = "user"
		}
		b.WriteString(strings.ToUpper(role))
		b.WriteString(": ")
		b.WriteString(text)
		b.WriteString("\n")
		return true
	})
	return strings.TrimSpace(b.String())
}

// parseOpenAICompatCLIStream consumes the CLI NDJSON and normalizes the outcome.
// Any completed tool execution is a hard failure: the managed agent should have
// denied it, and continuing would hide a host-compromise path.
func parseOpenAICompatCLIStream(r io.Reader) (openAICompatCLIResult, error) {
	var out openAICompatCLIResult
	var text strings.Builder
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), openAICompatCLIMaxLineBytes)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		eventType := ojson.GetBytesNoCopy(line, "type").String()
		switch eventType {
		case "text":
			text.WriteString(ojson.GetBytesNoCopy(line, "part.text").String())
		case "step_start":
			if sid := ojson.GetBytesNoCopy(line, "sessionID").String(); sid != "" {
				out.SessionID = sid
			}
		case "step_finish":
			if reason := ojson.GetBytesNoCopy(line, "part.reason").String(); reason != "" {
				out.FinishReason = reason
			}
			if tokens := ojson.GetBytesNoCopy(line, "part.tokens"); tokens.Exists() {
				out.PromptTokens = tokens.Get("input").Int()
				out.CompletionTokens = tokens.Get("output").Int()
				out.TotalTokens = tokens.Get("total").Int()
				// The CLI omits "total"; derive it so usage stays complete.
				if out.TotalTokens == 0 {
					out.TotalTokens = out.PromptTokens + out.CompletionTokens
				}
			}
			out.CostUSD = ojson.GetBytesNoCopy(line, "part.cost").Float()
		case "tool_use":
			if status := ojson.GetBytesNoCopy(line, "part.state.status").String(); status == "completed" {
				tool := ojson.GetBytesNoCopy(line, "part.tool").String()
				return out, statusErr{
					code: http.StatusBadGateway,
					msg:  fmt.Sprintf("cli provider: agent executed tool %q; a deny-all agent is required", tool),
				}
			}
		case "error":
			message := ojson.GetBytesNoCopy(line, "error.message").String()
			if message == "" {
				message = "cli provider: upstream CLI reported an error"
			}
			code := int(ojson.GetBytesNoCopy(line, "error.status").Int())
			if code < http.StatusBadRequest || code > 599 {
				code = http.StatusBadGateway
			}
			return out, statusErr{code: code, msg: message, requestScoped: true}
		}
	}
	if errScan := scanner.Err(); errScan != nil {
		return out, statusErr{code: http.StatusBadGateway, msg: "cli provider: read CLI output: " + errScan.Error(), cause: errScan}
	}
	out.Text = text.String()
	if strings.TrimSpace(out.Text) == "" {
		return out, statusErr{code: http.StatusBadGateway, msg: "cli provider: CLI returned no text", requestScoped: true}
	}
	return out, nil
}

// buildOpenAICompatCLIArgs assembles the argv for one run. With no configured
// args the default subcommand is "run"; a configured list replaces it entirely
// so an operator can target another subcommand.
func buildOpenAICompatCLIArgs(command *config.OpenAICompatibilityCommand, prefixArgs []string, model, prompt string) []string {
	args := make([]string, 0, len(prefixArgs)+len(command.Args)+8)
	args = append(args, prefixArgs...)
	if len(command.Args) == 0 {
		args = append(args, "run")
	} else {
		args = append(args, command.Args...)
	}
	// --standalone gives each run a private server: the shared background
	// server caches agents by name, so a freshly rewritten deny-all agent can
	// still answer 429 FreeUsageLimitError until the cache refreshes.
	args = append(args, "--standalone", "--format", "json")
	if agent := openAICompatCLIAgent(command); strings.TrimSpace(agent) != "" {
		args = append(args, "--agent", agent)
	}
	modelPrefix := strings.TrimSpace(command.ModelPrefix)
	if modelPrefix != "" {
		model = modelPrefix + model
	}
	if strings.TrimSpace(model) != "" {
		args = append(args, "--model", model)
	}
	if strings.ToLower(strings.TrimSpace(command.PromptVia)) == openAICompatCLIPromptViaArg {
		args = append(args, prompt)
	}
	return args
}

// runOpenAICompatCLI executes the configured process once and parses its output.
func runOpenAICompatCLI(ctx context.Context, provider string, compat *config.OpenAICompatibility, model, prompt string) (openAICompatCLIResult, error) {
	command := commandProvider(compat)
	if command == nil {
		return openAICompatCLIResult{}, statusErr{code: http.StatusBadRequest, msg: "cli provider: command is not configured"}
	}
	if errAgent := ensureOpenAICompatCLIAgentFile(command); errAgent != nil {
		return openAICompatCLIResult{}, errAgent
	}
	exe, prefixArgs, errResolve := resolveOpenAICompatCLICommand(command.Path)
	if errResolve != nil {
		return openAICompatCLIResult{}, errResolve
	}

	args := buildOpenAICompatCLIArgs(command, prefixArgs, model, prompt)
	promptVia := strings.ToLower(strings.TrimSpace(command.PromptVia))
	if promptVia == "" {
		promptVia = openAICompatCLIPromptViaStdin
	}

	runCtx := ctx
	if command.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(command.TimeoutSeconds)*time.Second)
		defer cancel()
	}

	semaphore := openAICompatCLISemaphore(strings.ToLower(strings.TrimSpace(provider))+"|"+exe, command.MaxConcurrent)
	select {
	case semaphore <- struct{}{}:
		defer func() { <-semaphore }()
	case <-runCtx.Done():
		return openAICompatCLIResult{}, statusErr{code: http.StatusRequestTimeout, msg: "cli provider: request cancelled while waiting for a process slot", cause: runCtx.Err()}
	}

	cmd := exec.CommandContext(runCtx, exe, args...)
	cmd.Dir = strings.TrimSpace(command.WorkDir)
	if promptVia != openAICompatCLIPromptViaArg {
		cmd.Stdin = strings.NewReader(prompt)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, limit: openAICompatCLIStderrLimit}
	stdout, errPipe := cmd.StdoutPipe()
	if errPipe != nil {
		return openAICompatCLIResult{}, statusErr{code: http.StatusBadGateway, msg: "cli provider: pipe stdout: " + errPipe.Error(), cause: errPipe}
	}
	log.Debugf("cli provider %s: exec %s (prompt bytes=%d, via=%s)", provider, filepath.Base(exe), len(prompt), promptVia)
	if errStart := cmd.Start(); errStart != nil {
		return openAICompatCLIResult{}, statusErr{code: http.StatusBadGateway, msg: "cli provider: start command: " + errStart.Error(), cause: errStart}
	}
	result, errParse := parseOpenAICompatCLIStream(stdout)
	if errParse != nil {
		_ = cmd.Process.Kill()
		_, _ = io.Copy(io.Discard, stdout)
		_ = cmd.Wait()
		// Surface the CLI's own stderr: an unusable invocation is usually
		// explained there and is otherwise invisible to the client.
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			if status, ok := errParse.(statusErr); ok {
				status.msg = status.msg + " (stderr: " + detail + ")"
				return result, status
			}
			return result, statusErr{code: http.StatusBadGateway, msg: errParse.Error() + " (stderr: " + detail + ")", cause: errParse}
		}
		return result, errParse
	}
	if errWait := cmd.Wait(); errWait != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail != "" {
			return result, statusErr{code: http.StatusBadGateway, msg: "cli provider: " + detail, cause: errWait}
		}
		return result, statusErr{code: http.StatusBadGateway, msg: "cli provider: command failed: " + errWait.Error(), cause: errWait}
	}
	return result, nil
}

// limitedWriter keeps the retained stderr bounded while discarding the rest.
type limitedWriter struct {
	w     io.Writer
	limit int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if l.limit <= 0 {
		return n, nil
	}
	if len(p) > l.limit {
		p = p[:l.limit]
	}
	if _, errWrite := l.w.Write(p); errWrite != nil {
		return n, errWrite
	}
	l.limit -= len(p)
	return n, nil
}

// buildOpenAICompatCLICompletion builds the provider payload returned by the CLI path.
func buildOpenAICompatCLICompletion(model string, result openAICompatCLIResult) []byte {
	doc := ojson.NewDocString("{}")
	_ = doc.Set("id", "chatcmpl-cli-"+result.SessionID)
	_ = doc.Set("object", "chat.completion")
	_ = doc.Set("created", time.Now().Unix())
	_ = doc.Set("model", model)
	_ = doc.Set("choices.0.index", 0)
	_ = doc.Set("choices.0.message.role", "assistant")
	_ = doc.Set("choices.0.message.content", result.Text)
	finishReason := strings.TrimSpace(result.FinishReason)
	switch finishReason {
	case "", "end", "stop":
		finishReason = "stop"
	case "tool-calls", "tool_calls":
		finishReason = "stop"
	}
	_ = doc.Set("choices.0.finish_reason", finishReason)
	if result.PromptTokens > 0 || result.CompletionTokens > 0 || result.TotalTokens > 0 {
		_ = doc.Set("usage.prompt_tokens", result.PromptTokens)
		_ = doc.Set("usage.completion_tokens", result.CompletionTokens)
		_ = doc.Set("usage.total_tokens", result.TotalTokens)
	}
	return doc.Bytes()
}

// executeCLI serves one request by running the configured CLI once.
// openAICompatCLIRequest is the prepared CLI input: the translated payload and
// the prompt derived from it.
type openAICompatCLIRequest struct {
	translated     []byte
	to             sdktranslator.Format
	responseFormat sdktranslator.Format
	prompt         string
}

// prepareOpenAICompatCLIRequest translates the inbound request, applies the
// thinking and payload rules and flattens the result into one prompt. The
// payload rules remain the last semantic step before the prompt is built.
func (e *OpenAICompatExecutor) prepareOpenAICompatCLIRequest(ctx context.Context, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, baseModel string) (openAICompatCLIRequest, error) {
	from := opts.SourceFormat
	prepared := openAICompatCLIRequest{
		to:             sdktranslator.FromString("openai"),
		responseFormat: cliproxyexecutor.ResponseFormatOrSource(opts),
	}
	originalPayload := req.Payload
	if len(opts.OriginalRequest) > 0 {
		originalPayload = opts.OriginalRequest
	}
	isCompat := helps.APIKeyModelIsCompat(req)
	targetModel := resolveResponsesSignatureTargetModel(baseModel, req, opts)
	originalTranslated, translated, updatesChanged, errTranslate := helps.TranslateRequestPairWithAPIKeyModelCompatibilityAndUpdateIntent(ctx, opts.Headers, e.cfg, from, prepared.to, targetModel, originalPayload, req.Payload, opts.Stream, isCompat)
	if errTranslate != nil {
		return prepared, errTranslate
	}
	originalTranslated = helps.SetStringIfDifferent(originalTranslated, "model", baseModel)
	doc := ojson.NewDoc(translated)
	helps.SetStringIfDifferentDoc(doc, "model", baseModel)
	if errThinking := helps.ApplyRequestThinkingDoc(doc, req, opts, from.String(), prepared.to.String(), e.Identifier(), updatesChanged); errThinking != nil {
		return prepared, errThinking
	}
	helps.ApplyPayloadConfigWithRequestDoc(e.cfg, baseModel, prepared.to.String(), from.String(), "", doc, originalTranslated, helps.PayloadRequestedModel(opts, req.Model), helps.PayloadRequestPath(opts), opts.Headers)
	prepared.translated = doc.Bytes()
	prepared.prompt = buildOpenAICompatCLIPrompt(prepared.translated)
	if strings.TrimSpace(prepared.prompt) == "" {
		return prepared, statusErr{code: http.StatusBadRequest, msg: "cli provider: request has no text content to send", requestScoped: true}
	}
	return prepared, nil
}

// runOpenAICompatCLIOnce prepares and runs the CLI once, returning the provider
// payload (chat.completion) before any downstream translation. Both the
// non-stream and stream paths translate exactly once from this payload.
func (e *OpenAICompatExecutor) runOpenAICompatCLIOnce(ctx context.Context, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, compat *config.OpenAICompatibility, baseModel string, reporter *helps.UsageReporter) ([]byte, openAICompatCLIResult, openAICompatCLIRequest, error) {
	prepared, errPrepare := e.prepareOpenAICompatCLIRequest(ctx, req, opts, baseModel)
	if errPrepare != nil {
		return nil, openAICompatCLIResult{}, prepared, errPrepare
	}
	reporter.SetTranslatedReasoningEffort(prepared.translated, prepared.to.String())

	result, errRun := runOpenAICompatCLI(ctx, e.Identifier(), compat, baseModel, prepared.prompt)
	if errRun != nil {
		return nil, openAICompatCLIResult{}, prepared, errRun
	}
	body := buildOpenAICompatCLICompletion(baseModel, result)
	reporter.ObserveResponseModel(body)
	reporter.Publish(ctx, helps.ParseOpenAIUsage(body))
	return body, result, prepared, nil
}

// buildOpenAICompatCLIChunk builds the delta frame for a CLI run. The finish
// frame is separate: the responses translator turns finish_reason into the
// terminal response.completed event only when it arrives on its own frame.
func buildOpenAICompatCLIChunk(model string, result openAICompatCLIResult) []byte {
	doc := ojson.NewDocString("{}")
	_ = doc.Set("id", "chatcmpl-cli-"+result.SessionID)
	_ = doc.Set("object", "chat.completion.chunk")
	_ = doc.Set("created", time.Now().Unix())
	_ = doc.Set("model", model)
	_ = doc.Set("choices.0.index", 0)
	_ = doc.Set("choices.0.delta.role", "assistant")
	_ = doc.Set("choices.0.delta.content", result.Text)
	return doc.Bytes()
}

// buildOpenAICompatCLIChunkFinal builds the closing frame with the stop reason
// and usage.
func buildOpenAICompatCLIChunkFinal(model string, result openAICompatCLIResult) []byte {
	doc := ojson.NewDocString("{}")
	_ = doc.Set("id", "chatcmpl-cli-"+result.SessionID)
	_ = doc.Set("object", "chat.completion.chunk")
	_ = doc.Set("created", time.Now().Unix())
	_ = doc.Set("model", model)
	_ = doc.Set("choices.0.index", 0)
	// An empty delta must stay an object, not the string "{}".
	_ = doc.Set("choices.0.delta", map[string]any{})
	_ = doc.Set("choices.0.finish_reason", "stop")
	if result.PromptTokens > 0 || result.CompletionTokens > 0 || result.TotalTokens > 0 {
		_ = doc.Set("usage.prompt_tokens", result.PromptTokens)
		_ = doc.Set("usage.completion_tokens", result.CompletionTokens)
		_ = doc.Set("usage.total_tokens", result.TotalTokens)
	}
	return doc.Bytes()
}

// executeCLI serves one non-streaming request by running the configured CLI once.
func (e *OpenAICompatExecutor) executeCLI(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, compat *config.OpenAICompatibility) (resp cliproxyexecutor.Response, err error) {
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)

	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	body, _, prepared, errRun := e.runOpenAICompatCLIOnce(ctx, req, opts, compat, baseModel, reporter)
	if errRun != nil {
		return resp, errRun
	}

	var param any
	out := sdktranslator.TranslateNonStream(ctx, prepared.to, prepared.responseFormat, req.Model, helps.ApplyPatchOriginalRequest(req, opts), prepared.translated, body, &param)
	if helps.ApplyPatchTranslationError(param) != nil {
		return resp, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
	}
	if len(out) == 0 {
		return resp, openAICompatCLITranslationError(false, prepared.responseFormat)
	}
	if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
		out = helps.EnsureResponsesUsageDetails(out)
	}
	resp = cliproxyexecutor.Response{Payload: out, Headers: http.Header{"Content-Type": []string{"application/json"}}}
	return resp, nil
}

// executeCLIStream answers a streaming request from the one-shot CLI result.
// The CLI payload is translated once from the provider schema (openai) to the
// response schema the client asked for: translating a payload that is already
// in the final schema produces no chunks and surfaces as a translation error.
func (e *OpenAICompatExecutor) executeCLIStream(ctx context.Context, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, compat *config.OpenAICompatibility) (_ *cliproxyexecutor.StreamResult, err error) {
	ctx = helps.EnsureSessionContext(ctx, opts, req.Payload)

	baseModel := thinking.ParseSuffix(req.Model).ModelName
	reporter := helps.NewExecutorUsageReporter(ctx, e, baseModel, auth)
	defer reporter.TrackFailure(ctx, &err)

	_, result, prepared, errRun := e.runOpenAICompatCLIOnce(ctx, req, opts, compat, baseModel, reporter)
	if errRun != nil {
		return nil, errRun
	}

	// The responses translator consumes chat.completion.chunk frames and emits
	// the terminal response.completed only when it sees [DONE]. The chat handler
	// instead prefixes "data: " and writes the closing [DONE] itself, so that
	// path returns bare JSON frames and must not add a second terminator.
	deltaLine := append([]byte("data: "), buildOpenAICompatCLIChunk(baseModel, result)...)
	finalLine := append([]byte("data: "), buildOpenAICompatCLIChunkFinal(baseModel, result)...)
	doneLine := []byte("data: [DONE]")
	var param any
	var chunks [][]byte
	hasDone := false
	if prepared.responseFormat == sdktranslator.FormatOpenAI {
		chunks = append(chunks, buildOpenAICompatCLIChunk(baseModel, result))
		chunks = append(chunks, buildOpenAICompatCLIChunkFinal(baseModel, result))
		hasDone = true
	} else {
		chunks = sdktranslator.TranslateStream(ctx, prepared.to, prepared.responseFormat, req.Model, helps.ApplyPatchOriginalRequest(req, opts), prepared.translated, deltaLine, &param)
		chunks = append(chunks, sdktranslator.TranslateStream(ctx, prepared.to, prepared.responseFormat, req.Model, helps.ApplyPatchOriginalRequest(req, opts), prepared.translated, finalLine, &param)...)
		if prepared.responseFormat == sdktranslator.FormatOpenAIResponse {
			chunks = append(chunks, sdktranslator.TranslateStream(ctx, prepared.to, prepared.responseFormat, req.Model, helps.ApplyPatchOriginalRequest(req, opts), prepared.translated, doneLine, &param)...)
		}
		if helps.ApplyPatchTranslationError(param) != nil {
			return nil, statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}
		}
		if len(chunks) == 0 {
			return nil, openAICompatCLITranslationError(true, prepared.responseFormat)
		}
		for i := range chunks {
			if bytes.Contains(chunks[i], []byte("[DONE]")) {
				hasDone = true
				break
			}
		}
	}
	out := make(chan cliproxyexecutor.StreamChunk, len(chunks)+1)
	go func() {
		defer close(out)
		for i := range chunks {
			select {
			case out <- cliproxyexecutor.StreamChunk{Payload: chunks[i]}:
			case <-ctx.Done():
				return
			}
		}
		if hasDone {
			return
		}
		select {
		case out <- cliproxyexecutor.StreamChunk{Payload: []byte("data: [DONE]\n\n")}:
		case <-ctx.Done():
		}
	}()
	return &cliproxyexecutor.StreamResult{Headers: http.Header{"Content-Type": []string{"text/event-stream"}}, Chunks: out}, nil
}

// openAICompatCLITranslationError names the operation and the target format so
// an empty translation is distinguishable from a real upstream tool error.
func openAICompatCLITranslationError(stream bool, format sdktranslator.Format) statusErr {
	mode := "non-stream"
	if stream {
		mode = "stream"
	}
	return statusErr{code: http.StatusBadGateway, msg: fmt.Sprintf("cli provider: %s translation to %s produced no payload", mode, format)}
}

// errOpenAICompatCLIUnsupported documents paths the CLI transport does not cover.
var errOpenAICompatCLIUnsupported = errors.New("cli provider: request shape is not supported by the CLI transport")
