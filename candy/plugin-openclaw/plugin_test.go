package openclaw

import (
	"strings"
	"testing"
)

// TestResolveHTTPProbe pins the HTTP probe method → endpoint mapping.
func TestResolveHTTPProbe(t *testing.T) {
	cases := []struct {
		method string
		path   string
	}{
		{"health", "/healthz"},
		{"ready", "/readyz"},
		{"startup", "/startupz"},
	}
	for _, c := range cases {
		probe, err := resolveHTTPProbe(c.method)
		if err != nil {
			t.Fatalf("resolveHTTPProbe(%q): %v", c.method, err)
		}
		if probe.Path != c.path {
			t.Errorf("resolveHTTPProbe(%q).Path = %q, want %q", c.method, probe.Path, c.path)
		}
	}
	if _, err := resolveHTTPProbe("bogus"); err == nil {
		t.Error("resolveHTTPProbe(bogus) = nil error, want error")
	}
}

// TestResolveCLICall pins the CLI method → argv mapping.
func TestResolveCLICall(t *testing.T) {
	cases := []struct {
		method string
		args   []string
	}{
		{"status", []string{"status", "--all"}},
		{"models", []string{"models", "status"}},
		{"channels", []string{"channels", "status"}},
		{"version", []string{"--version"}},
		{"providers", []string{"config", "get", "models.providers", "--json"}},
	}
	for _, c := range cases {
		call, err := resolveCLICall(c.method)
		if err != nil {
			t.Fatalf("resolveCLICall(%q): %v", c.method, err)
		}
		if len(call.Args) != len(c.args) {
			t.Errorf("resolveCLICall(%q).Args = %v, want %v", c.method, call.Args, c.args)
			continue
		}
		for i := range c.args {
			if call.Args[i] != c.args[i] {
				t.Errorf("resolveCLICall(%q).Args[%d] = %q, want %q", c.method, i, call.Args[i], c.args[i])
			}
		}
	}
	if _, err := resolveCLICall("bogus"); err == nil {
		t.Error("resolveCLICall(bogus) = nil error, want error")
	}
}

// TestIsCLIMethod pins the HTTP-vs-CLI split.
func TestIsCLIMethod(t *testing.T) {
	for _, m := range []string{"status", "models", "channels", "version", "providers"} {
		if !isCLIMethod(m) {
			t.Errorf("isCLIMethod(%q) = false, want true", m)
		}
	}
	for _, m := range []string{"health", "ready", "startup"} {
		if isCLIMethod(m) {
			t.Errorf("isCLIMethod(%q) = true, want false", m)
		}
	}
}

// The fixtures below are the verbatim outputs of `openclaw config get models.providers --json`
// measured on openclaw@2026.12.1 (6a27c35): a config that wires ollama + strata, and a config
// whose models.providers is unset (which the CLI reports with exit 1).
const (
	wiredProvidersJSON = `{
  "ollama": {
    "baseUrl": "http://127.0.0.1:11434",
    "api": "ollama",
    "models": []
  },
  "strata": {
    "baseUrl": "http://127.0.0.1:8000/v1",
    "api": "openai-completions",
    "models": [{"id": "qwen", "name": "qwen"}]
  }
}`
	unsetProvidersJSON = `{
  "ok": false,
  "error": {
    "type": "cli_error",
    "message": "Config path is valid but unset: models.providers. The runtime default applies until you set an authored value with openclaw config set models.providers <value>."
  }
}`
)

// TestProvidersVerdict pins the `providers` method: the wired set is the configured
// models.providers keys, an unset path is the empty set, a missing expected id fails and is
// named, and any other CLI failure fails.
func TestProvidersVerdict(t *testing.T) {
	cases := []struct {
		name     string
		stdout   string
		exit     int
		expected []string
		wantOut  string
		wantErr  string // substring; "" = no error
	}{
		{"wired, nothing expected", wiredProvidersJSON, 0, nil, "ollama\nstrata", ""},
		{"wired, all expected", wiredProvidersJSON, 0, []string{"strata", "ollama"}, "ollama\nstrata", ""},
		{"wired, one missing", wiredProvidersJSON, 0, []string{"ollama", "comfy"}, "ollama\nstrata", "not wired: comfy (wired: ollama, strata)"},
		{"unset, nothing expected", unsetProvidersJSON, 1, nil, "", ""},
		{"unset, one expected", unsetProvidersJSON, 1, []string{"ollama"}, "", "not wired: ollama"},
		{"other CLI failure", `{"ok": false, "error": {"message": "gateway config unreadable"}}`, 1, nil, "", "exited 1"},
		{"not JSON on failure", "boom", 2, nil, "", "exited 2"},
		{"not an object on success", `["ollama"]`, 0, nil, "", "not a JSON object"},
	}
	for _, c := range cases {
		out, err := providersVerdict(c.stdout, "", c.exit, c.expected)
		if c.wantErr == "" {
			if err != nil {
				t.Errorf("%s: unexpected error %v", c.name, err)
				continue
			}
			if out != c.wantOut {
				t.Errorf("%s: out = %q, want %q", c.name, out, c.wantOut)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: err = %v, want it to contain %q", c.name, err, c.wantErr)
		}
	}
}

// TestExtractJSONPath pins the json_path extraction.
func TestExtractJSONPath(t *testing.T) {
	doc := `{"status":"ok","gateway":{"version":"2026.8.2"}}`
	if got := extractJSONPath(doc, "status"); got != `"ok"` {
		t.Errorf("extractJSONPath(status) = %s, want \"ok\"", got)
	}
	if got := extractJSONPath(doc, "gateway.version"); got != `"2026.8.2"` {
		t.Errorf("extractJSONPath(gateway.version) = %s, want \"2026.8.2\"", got)
	}
	// Missing path falls back to the raw document.
	if got := extractJSONPath(doc, "nope"); got != doc {
		t.Errorf("extractJSONPath(nope) = %s, want raw doc", got)
	}
	// Non-JSON falls back to the raw document.
	if got := extractJSONPath("not json", "status"); got != "not json" {
		t.Errorf("extractJSONPath(non-json) = %s, want raw", got)
	}
	// Empty path returns the document unchanged.
	if got := extractJSONPath(doc, ""); got != doc {
		t.Errorf("extractJSONPath(empty) = %s, want raw doc", got)
	}
}

// TestShellJoin pins the argv quoting.
func TestShellJoin(t *testing.T) {
	got := shellJoin([]string{"openclaw", "status", "--all"})
	want := "'openclaw' 'status' '--all'"
	if got != want {
		t.Errorf("shellJoin = %s, want %s", got, want)
	}
}
