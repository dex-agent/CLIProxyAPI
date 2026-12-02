package executor

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/util"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

var openCodeSessionPattern = regexp.MustCompile(`^ses_[0-9a-z]{26}$`)

func TestOpenAICompatSessionIDFormatStableAndDistinct(t *testing.T) {
	optsA := cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.CanonicalSessionIDMetadataKey: "conv-1"}}
	optsB := cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.CanonicalSessionIDMetadataKey: "conv-2"}}
	a := openAICompatSessionID(optsA)
	if !openCodeSessionPattern.MatchString(a) {
		t.Fatalf("session %q does not match ses_ + 26 base36", a)
	}
	if a != openAICompatSessionID(optsA) {
		t.Fatalf("derivation is not deterministic: %q", a)
	}
	if a == openAICompatSessionID(optsB) {
		t.Fatal("different conversations must derive different sessions")
	}
	if got := openAICompatSessionID(cliproxyexecutor.Options{}); !openCodeSessionPattern.MatchString(got) {
		t.Fatalf("fallback session %q invalid", got)
	}
}

// attrsHeaderSnapshot applies the attrs through the real header pipeline
// (ApplyCustomHeadersFromAttrs), the same path used by every call site.
func attrsHeaderSnapshot(t *testing.T, attrs map[string]string) http.Header {
	t.Helper()
	req, _ := http.NewRequest("POST", "https://example.invalid/v1", nil)
	util.ApplyCustomHeadersFromAttrs(req, attrs)
	return req.Header
}

func TestResolveDynamicOpenCodeHeaders(t *testing.T) {
	attrs := map[string]string{
		"header:User-Agent":         "opencode/latest/2.4.3/desktop",
		"header:X-Opencode-Client":  "desktop",
		"header:X-Opencode-Session": "auto",
		"base_url":                  "https://opencode.ai/inference/go/openai/v1",
	}
	opts := cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.CanonicalSessionIDMetadataKey: "conv-1"}}
	out := resolveDynamicOpenCodeHeaders(attrs, opts)
	header := attrsHeaderSnapshot(t, out)
	if got := header.Get("X-Opencode-Session"); !openCodeSessionPattern.MatchString(got) {
		t.Fatalf("resolved session %q invalid", got)
	}
	if header.Get("X-Opencode-Session") == "auto" || header.Get("X-Opencode-Session") == "ses_cliproxyapi_gratis" {
		t.Fatalf("placeholder or static leaked: %q", header.Get("X-Opencode-Session"))
	}
	if header.Get("User-Agent") != "opencode/latest/2.4.3/desktop" {
		t.Fatalf("other headers must pass through: %q", header.Get("User-Agent"))
	}
	if header.Get("X-Opencode-Client") != "desktop" {
		t.Fatalf("client must pass through: %q", header.Get("X-Opencode-Client"))
	}
	// Original map must not be mutated (auth.Attributes is shared).
	if attrs["header:X-Opencode-Session"] != "auto" {
		t.Fatal("input attrs were mutated")
	}
	// A session resolved for one conversation must differ from another.
	out2 := resolveDynamicOpenCodeHeaders(attrs, cliproxyexecutor.Options{Metadata: map[string]any{cliproxyexecutor.CanonicalSessionIDMetadataKey: "conv-2"}})
	if out["header:X-Opencode-Session"] == out2["header:X-Opencode-Session"] {
		t.Fatal("different conversations must derive different sessions")
	}
	// Static session values pass untouched (explicit operator choice).
	static := map[string]string{"header:X-Opencode-Session": "ses_abcdefghijklmnopqrstuvwxyz"}
	if got := resolveDynamicOpenCodeHeaders(static, opts); got["header:X-Opencode-Session"] != "ses_abcdefghijklmnopqrstuvwxyz" {
		t.Fatalf("static session must pass through: %q", got["header:X-Opencode-Session"])
	}
	// Empty attrs stay as-is.
	if got := resolveDynamicOpenCodeHeaders(nil, opts); got != nil {
		t.Fatalf("nil attrs must stay nil, got %v", got)
	}
}

func TestDropUnresolvedOpenCodeSession(t *testing.T) {
	attrs := map[string]string{
		"header:X-Opencode-Session": "auto",
		"header:X-Opencode-Client":  "desktop",
	}
	out := dropUnresolvedOpenCodeSession(attrs)
	if _, ok := out["header:X-Opencode-Session"]; ok {
		t.Fatal("auto placeholder must be dropped without opts")
	}
	if out["header:X-Opencode-Client"] != "desktop" {
		t.Fatal("other headers must survive")
	}
	header := attrsHeaderSnapshot(t, out)
	if header.Get("X-Opencode-Session") != "" {
		t.Fatal("placeholder must not reach the wire")
	}
	if header.Get("X-Opencode-Client") != "desktop" {
		t.Fatal("client must survive the passthrough path")
	}
	static := map[string]string{"header:X-Opencode-Session": "ses_abcdefghijklmnopqrstuvwxyz"}
	headerStatic := attrsHeaderSnapshot(t, dropUnresolvedOpenCodeSession(static))
	if headerStatic.Get("X-Opencode-Session") != "ses_abcdefghijklmnopqrstuvwxyz" {
		t.Fatal("static session must survive the passthrough path")
	}
}

func TestPrepareRequestDropsAutoPlaceholder(t *testing.T) {
	e := NewOpenAICompatExecutor("opencode-go", &config.Config{})
	auth := &cliproxyauth.Auth{Attributes: map[string]string{
		"header:X-Opencode-Session": "auto",
		"header:X-Opencode-Client":  "desktop",
	}}
	req, _ := http.NewRequest("POST", "https://example.invalid/v1", nil)
	if err := e.PrepareRequest(req, auth); err != nil {
		t.Fatalf("PrepareRequest: %v", err)
	}
	if _, ok := req.Header["X-Opencode-Session"]; ok {
		t.Fatal("unresolved auto placeholder must not be sent")
	}
	if req.Header.Get("X-Opencode-Client") != "desktop" {
		t.Fatal("client header must survive")
	}
}
