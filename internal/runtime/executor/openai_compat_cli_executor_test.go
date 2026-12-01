package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

// Fixtures copied from real `opencode run --format json` output measured on
// 2026-11-30. They keep the exact event names and payload shape.
const (
	openAICompatCLIFixtureText = `{"type":"step_start","timestamp":1,"sessionID":"ses_test","part":{"id":"p1","type":"step-start"}}
{"type":"text","timestamp":2,"sessionID":"ses_test","part":{"id":"p2","type":"text","text":"OK"}}
{"type":"step_finish","timestamp":3,"sessionID":"ses_test","part":{"id":"p3","type":"step-finish","reason":"stop","cost":0,"tokens":{"input":10,"output":2,"reasoning":0,"cache":{"read":0,"write":0}}}}
`
	openAICompatCLIFixtureError = `{"type":"error","timestamp":1796064871496,"sessionID":"ses_test","error":{"type":"provider.free-limit","message":"Free usage limit reached.","status":429}}`
	openAICompatCLIFixtureTool  = `{"type":"tool_use","timestamp":1796064826102,"sessionID":"ses_test","part":{"partID":"x","sessionID":"ses_test","messageID":"m","type":"tool","id":"c1","tool":"write","state":{"status":"completed","input":{"path":"PWNED.txt"},"output":"Created file successfully: PWNED.txt"}}}`
)

func TestOpenAICompatCLIParseStream(t *testing.T) {
	result, errParse := parseOpenAICompatCLIStream(strings.NewReader(openAICompatCLIFixtureText))
	if errParse != nil {
		t.Fatalf("parse returned error: %v", errParse)
	}
	if result.Text != "OK" {
		t.Fatalf("text = %q, want OK", result.Text)
	}
	if result.SessionID != "ses_test" {
		t.Fatalf("session = %q, want ses_test", result.SessionID)
	}
	if result.FinishReason != "stop" {
		t.Fatalf("finish reason = %q, want stop", result.FinishReason)
	}
	if result.PromptTokens != 10 || result.CompletionTokens != 2 || result.TotalTokens != 12 {
		t.Fatalf("tokens = %d/%d/%d, want 10/2/12", result.PromptTokens, result.CompletionTokens, result.TotalTokens)
	}
}

func TestOpenAICompatCLIParseStreamRejectsCompletedTool(t *testing.T) {
	_, errParse := parseOpenAICompatCLIStream(strings.NewReader(openAICompatCLIFixtureTool))
	if errParse == nil {
		t.Fatal("expected failure: a completed tool execution must not pass")
	}
	status, ok := errParse.(statusErr)
	if !ok || status.code != 502 {
		t.Fatalf("error = %#v, want statusErr 502", errParse)
	}
	if !strings.Contains(status.msg, "write") {
		t.Fatalf("message = %q, want the tool name", status.msg)
	}
}

func TestOpenAICompatCLIParseStreamErrorEvent(t *testing.T) {
	_, errParse := parseOpenAICompatCLIStream(strings.NewReader(openAICompatCLIFixtureError))
	if errParse == nil {
		t.Fatal("expected failure from error event")
	}
	status, ok := errParse.(statusErr)
	if !ok || status.code != 429 {
		t.Fatalf("error = %#v, want statusErr 429", errParse)
	}
	if !strings.Contains(status.msg, "Free usage limit") {
		t.Fatalf("message = %q, want the upstream message", status.msg)
	}
}

func TestOpenAICompatCLIParseStreamEmptyIsError(t *testing.T) {
	_, errParse := parseOpenAICompatCLIStream(strings.NewReader(""))
	if errParse == nil {
		t.Fatal("expected failure for empty output")
	}
}

func TestOpenAICompatCLIBuildPrompt(t *testing.T) {
	payload := []byte(`{"messages":[
		{"role":"system","content":"You are brief."},
		{"role":"user","content":"Say OK"},
		{"role":"assistant","content":[{"type":"text","text":"OK"},{"type":"image_url","image_url":{"url":"x"}}]},
		{"role":"user","content":[{"type":"text","text":"Again"}]}
	]}`)
	prompt := buildOpenAICompatCLIPrompt(payload)
	want := "SYSTEM: You are brief.\nUSER: Say OK\nASSISTANT: OK\nUSER: Again"
	if prompt != want {
		t.Fatalf("prompt = %q, want %q", prompt, want)
	}
}

func TestOpenAICompatCLICompletion(t *testing.T) {
	body := buildOpenAICompatCLICompletion("deepseek-v4.1-flash-free", openAICompatCLIResult{
		Text:             "OK",
		SessionID:        "ses_test",
		FinishReason:     "stop",
		PromptTokens:     10,
		CompletionTokens: 2,
		TotalTokens:      12,
	})
	if !ojson.Valid(string(body)) {
		t.Fatalf("payload is not valid JSON: %s", body)
	}
	doc := ojson.NewDoc(body)
	if got := doc.Get("object").String(); got != "chat.completion" {
		t.Fatalf("object = %q", got)
	}
	if got := doc.Get("choices.0.message.content").String(); got != "OK" {
		t.Fatalf("content = %q", got)
	}
	if got := doc.Get("choices.0.finish_reason").String(); got != "stop" {
		t.Fatalf("finish_reason = %q", got)
	}
	if got := doc.Get("usage.total_tokens").Int(); got != 12 {
		t.Fatalf("total_tokens = %d", got)
	}
	if got := doc.Get("model").String(); got != "deepseek-v4.1-flash-free" {
		t.Fatalf("model = %q", got)
	}
}

func TestEnsureOpenAICompatCLIAgentFileWritesDenyAll(t *testing.T) {
	workDir := t.TempDir()
	command := &config.OpenAICompatibilityCommand{Path: "opencode", WorkDir: workDir}
	if err := ensureOpenAICompatCLIAgentFile(command); err != nil {
		t.Fatalf("ensure agent: %v", err)
	}
	path := filepath.Join(workDir, ".opencode", "agents", "proxy-deny.md")
	data, errRead := os.ReadFile(path)
	if errRead != nil {
		t.Fatalf("read agent: %v", errRead)
	}
	if !strings.Contains(string(data), `effect: deny`) || !strings.Contains(string(data), `mode: primary`) {
		t.Fatalf("managed agent is not deny-all: %s", data)
	}
	// A wildcard deny makes free models answer 429 at the upstream CLI
	// (measured 2026-12-01); the managed agent must use named actions.
	if strings.Contains(string(data), `action: "*"`) {
		t.Fatalf("managed agent must not use a wildcard deny: %s", data)
	}
	for _, action := range []string{
		"shell", "bash", "edit", "write", "patch", "read", "glob", "grep", "list",
		"webfetch", "websearch", "skill", "subagent", "task", "todowrite",
		"ask_user", "question", "models", "session_move", "session_rename",
		"worktree_create", "worktree_list", "opencode_list_mcp_resources",
		"opencode_read_mcp_resource", "external_directory",
	} {
		if !strings.Contains(string(data), "action: "+action) {
			t.Fatalf("managed agent is missing the %s deny: %s", action, data)
		}
	}
	// Denying execute in the agent makes free models answer 429 (measured
	// 2026-12-01); it stays out of the managed deny list on purpose.
	if strings.Contains(string(data), "action: execute") {
		t.Fatalf("managed agent must not deny execute in-agent: %s", data)
	}
}

func TestEnsureOpenAICompatCLIAgentFileRequiresWorkDir(t *testing.T) {
	err := ensureOpenAICompatCLIAgentFile(&config.OpenAICompatibilityCommand{Path: "opencode"})
	if err == nil {
		t.Fatal("expected work-dir requirement")
	}
}

func TestEnsureOpenAICompatCLIAgentFileFailsClosedForCustomAgent(t *testing.T) {
	workDir := t.TempDir()
	command := &config.OpenAICompatibilityCommand{Path: "opencode", WorkDir: workDir, Agent: "custom"}
	if err := ensureOpenAICompatCLIAgentFile(command); err == nil {
		t.Fatal("expected failure for a custom agent that does not exist")
	}
	custom := filepath.Join(workDir, ".opencode", "agents", "custom.md")
	if errMkdir := os.MkdirAll(filepath.Dir(custom), 0o755); errMkdir != nil {
		t.Fatal(errMkdir)
	}
	if errWrite := os.WriteFile(custom, []byte("---\npermissions:\n  - action: \"*\"\n    resource: \"*\"\n    effect: deny\n---\n"), 0o644); errWrite != nil {
		t.Fatal(errWrite)
	}
	if err := ensureOpenAICompatCLIAgentFile(command); err != nil {
		t.Fatalf("existing custom agent should pass: %v", err)
	}
}

func TestResolveOpenAICompatCLICommandKeepsExplicitPath(t *testing.T) {
	exe, prefix, err := resolveOpenAICompatCLICommand("/usr/bin/opencode")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if exe != "/usr/bin/opencode" {
		t.Fatalf("exe = %q", exe)
	}
	if len(prefix) != 0 {
		t.Fatalf("prefix = %v, want none", prefix)
	}
}

func TestBuildOpenAICompatCLIArgs(t *testing.T) {
	command := &config.OpenAICompatibilityCommand{Path: "opencode", ModelPrefix: "opencode/"}
	args := buildOpenAICompatCLIArgs(command, nil, "deepseek-v4.1-flash-free", "hi")
	want := []string{"run", "--standalone", "--format", "json", "--agent", "proxy-deny", "--model", "opencode/deepseek-v4.1-flash-free"}
	if strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("args = %v, want %v", args, want)
	}

	custom := &config.OpenAICompatibilityCommand{Path: "opencode", Args: []string{"exec"}, PromptVia: "arg"}
	customArgs := buildOpenAICompatCLIArgs(custom, []string{"/c", "opencode.cmd"}, "m", "hello")
	wantCustom := []string{"/c", "opencode.cmd", "exec", "--standalone", "--format", "json", "--agent", "proxy-deny", "--model", "m", "hello"}
	if strings.Join(customArgs, " ") != strings.Join(wantCustom, " ") {
		t.Fatalf("custom args = %v, want %v", customArgs, wantCustom)
	}
}

func TestOpenAICompatCLITranslationErrorNamesOperationAndFormat(t *testing.T) {
	nonStream := openAICompatCLITranslationError(false, sdktranslator.FormatOpenAIResponse)
	if nonStream.code != 502 {
		t.Fatalf("code = %d, want 502", nonStream.code)
	}
	for _, want := range []string{"non-stream", "openai-response", "no payload"} {
		if !strings.Contains(nonStream.msg, want) {
			t.Fatalf("message = %q, missing %q", nonStream.msg, want)
		}
	}
	stream := openAICompatCLITranslationError(true, sdktranslator.FormatOpenAI)
	for _, want := range []string{"stream", "openai", "no payload"} {
		if !strings.Contains(stream.msg, want) {
			t.Fatalf("message = %q, missing %q", stream.msg, want)
		}
	}
	if stream.msg == nonStream.msg {
		t.Fatal("stream and non-stream messages must differ")
	}
}

func TestCommandProviderNilSafe(t *testing.T) {
	if commandProvider(nil) != nil {
		t.Fatal("nil compat must return nil")
	}
	if commandProvider(&config.OpenAICompatibility{}) != nil {
		t.Fatal("entry without command must return nil")
	}
	command := &config.OpenAICompatibilityCommand{Path: "opencode"}
	if got := commandProvider(&config.OpenAICompatibility{Command: command}); got != command {
		t.Fatal("command not returned")
	}
}
