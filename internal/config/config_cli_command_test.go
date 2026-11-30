package config

import "testing"

func TestParseCLICommandProvider(t *testing.T) {
	raw := []byte(`
openai-compatibility:
  - name: opencode-free
    base-url: ""
    command:
      path: opencode.cmd
      agent: proxy-deny
      model-prefix: "opencode/"
      prompt-via: stdin
      work-dir: C:/temp/opencode-cli
      max-concurrent: 2
      timeout-seconds: 0
    models:
      - name: deepseek-v4.1-flash-free
        alias: free-oc-deepseek-v4.1-flash-free
`)
	cfg, errParse := ParseConfigBytes(raw)
	if errParse != nil {
		t.Fatalf("parse: %v", errParse)
	}
	if len(cfg.OpenAICompatibility) != 1 {
		t.Fatalf("entries = %d, want 1", len(cfg.OpenAICompatibility))
	}
	entry := cfg.OpenAICompatibility[0]
	if entry.Command == nil {
		t.Fatal("command block was dropped")
	}
	if entry.Command.Path != "opencode.cmd" {
		t.Fatalf("path = %q", entry.Command.Path)
	}
	if entry.Command.Agent != "proxy-deny" {
		t.Fatalf("agent = %q", entry.Command.Agent)
	}
	if entry.Command.ModelPrefix != "opencode/" {
		t.Fatalf("model-prefix = %q", entry.Command.ModelPrefix)
	}
	if entry.Command.WorkDir != "C:/temp/opencode-cli" {
		t.Fatalf("work-dir = %q", entry.Command.WorkDir)
	}
	if entry.Command.MaxConcurrent != 2 {
		t.Fatalf("max-concurrent = %d", entry.Command.MaxConcurrent)
	}
	if len(entry.Models) != 1 || entry.Models[0].Alias != "free-oc-deepseek-v4.1-flash-free" {
		t.Fatalf("models = %#v", entry.Models)
	}
}

func TestParseCLICommandAbsentKeepsHTTPSemantics(t *testing.T) {
	raw := []byte(`
openai-compatibility:
  - name: plain
    base-url: https://example.invalid/v1
    api-key-entries:
      - api-key: secret
    models:
      - name: m
        alias: m
`)
	cfg, errParse := ParseConfigBytes(raw)
	if errParse != nil {
		t.Fatalf("parse: %v", errParse)
	}
	if len(cfg.OpenAICompatibility) != 1 {
		t.Fatalf("entries = %d, want 1", len(cfg.OpenAICompatibility))
	}
	if cfg.OpenAICompatibility[0].Command != nil {
		t.Fatal("command must stay nil for HTTP providers")
	}
}
