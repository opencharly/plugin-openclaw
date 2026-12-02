package openclaw

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/opencharly/plugin-openclaw/candy/plugin-openclaw/params"
	"github.com/opencharly/sdk"
	"github.com/opencharly/sdk/kit"
	pb "github.com/opencharly/spec/proto"
	"github.com/opencharly/spec/spec"
)

// methods.go is the single table mapping an `openclaw:` method to one probe. Keeping
// it declarative (rather than a switch that also builds requests) means the mapping
// is unit-testable without a live gateway, and adding a method is one entry.

// httpProbe is a resolved gateway HTTP probe: the path under the gateway root.
type httpProbe struct {
	Path string
}

// cliCall is a resolved in-venue CLI invocation.
type cliCall struct {
	Args []string
}

// isCLIMethod reports whether a method runs the `openclaw` CLI inside the venue
// rather than an HTTP probe from the host.
func isCLIMethod(m string) bool {
	switch m {
	case "status", "models", "channels", "version", "providers":
		return true
	}
	return false
}

// resolveHTTPProbe builds the gateway HTTP probe for a method.
func resolveHTTPProbe(m string) (httpProbe, error) {
	switch m {
	case "health":
		// Liveness — the OpenClaw 2.0 container-probe endpoint. Unauthenticated.
		return httpProbe{Path: "/healthz"}, nil
	case "ready":
		// Readiness — configured channels healthy.
		return httpProbe{Path: "/readyz"}, nil
	case "startup":
		// Startup status — the gateway owns its listener.
		return httpProbe{Path: "/startupz"}, nil
	}
	return httpProbe{}, fmt.Errorf("openclaw: unknown HTTP probe method %q", m)
}

// resolveCLICall builds the in-venue CLI invocation for a method.
func resolveCLICall(m string) (cliCall, error) {
	switch m {
	case "status":
		return cliCall{Args: []string{"status", "--all"}}, nil
	case "models":
		return cliCall{Args: []string{"models", "status"}}, nil
	case "channels":
		return cliCall{Args: []string{"channels", "status"}}, nil
	case "version":
		return cliCall{Args: []string{"--version"}}, nil
	case "providers":
		// The CONFIGURED provider set. Measured on openclaw@2026.12.1: `models status`
		// names only providers that carry a credential, and `models list` needs the
		// provider reachable to discover its models, so neither says what is wired.
		return cliCall{Args: []string{"config", "get", "models.providers", "--json"}}, nil
	}
	return cliCall{}, fmt.Errorf("openclaw: unknown CLI method %q", m)
}

// dispatchHTTP runs one HTTP probe method from the host against the resolved gateway
// endpoint and returns the body (or the json_path-extracted value) for the shared
// matcher pipeline. A non-2xx status is NOT an error here — the caller's stdout
// matcher asserts the body, and the shared pipeline compares the exit status.
func dispatchHTTP(ctx context.Context, cc kit.CheckContext, addr string, op *spec.Op, in *params.OpenclawInput) (string, error) {
	probe, err := resolveHTTPProbe(in.Method)
	if err != nil {
		return "", err
	}
	timeout := in.Timeout
	if timeout == "" {
		timeout = "10s"
	}
	req := spec.CheckHTTPRequest{
		Method:  "GET",
		URL:     "http://" + addr + probe.Path,
		Timeout: timeout,
	}
	resp, err := cc.HTTPDo(ctx, req)
	if err != nil {
		return "", fmt.Errorf("openclaw: %s: %v", in.Method, err)
	}
	body := string(resp.Body)
	if in.JSONPath != "" {
		body = extractJSONPath(body, in.JSONPath)
	}
	return body, nil
}

// invokeCLI runs one CLI method inside the venue over the reverse channel and
// returns the shared verdict.
func invokeCLI(ctx context.Context, cc kit.CheckContext, op *spec.Op, in *params.OpenclawInput) (*pb.InvokeReply, error) {
	call, err := resolveCLICall(in.Method)
	if err != nil {
		return sdk.ResultJSON("fail", err.Error())
	}
	args := append([]string{"openclaw"}, call.Args...)
	script := shellJoin(args)
	stdout, stderr, exit, err := cc.Exec().RunCapture(ctx, script)
	if err != nil {
		return sdk.ResultJSON("fail", fmt.Sprintf("openclaw: %s: %v", in.Method, err))
	}
	if in.Method == "providers" {
		out, runErr := providersVerdict(stdout, stderr, exit, in.Providers)
		return sdk.VerbVerdict("openclaw", in.Method, out, runErr, op, false)
	}
	out := stdout
	if in.JSONPath != "" {
		out = extractJSONPath(stdout, in.JSONPath)
	}
	// The CLI's exit code is the verdict signal; a non-zero exit is reported as a
	// runErr so the shared pipeline maps it to exit=1.
	var runErr error
	if exit != 0 {
		runErr = fmt.Errorf("openclaw %s exited %d: %s", in.Method, exit, strings.TrimSpace(stderr))
	}
	return sdk.VerbVerdict("openclaw", in.Method, out, runErr, op, false)
}

// unsetProvidersMessage is how openclaw (measured on 2026.12.1) reports a config path that
// has no authored value: `config get models.providers --json` exits 1 with
// {"ok": false, "error": {"message": "Config path is valid but unset: models.providers. …"}}.
// That one case means "no provider is wired", not a failure of the probe.
const unsetProvidersMessage = "Config path is valid but unset"

// providersVerdict turns the output of `openclaw config get models.providers --json` into
// the `providers` method's result: stdout is the wired provider ids, sorted, one per
// line; the error names every expected id that is not wired. An unset models.providers
// is an empty set; any other failure of the CLI is an error.
func providersVerdict(stdout, stderr string, exit int, expected []string) (string, error) {
	wired := map[string]bool{}
	if exit != 0 {
		var reply struct {
			OK    bool `json:"ok"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(stdout), &reply) != nil || reply.OK || !strings.Contains(reply.Error.Message, unsetProvidersMessage) {
			return stdout, fmt.Errorf("openclaw providers exited %d: %s", exit, strings.TrimSpace(stdout+" "+stderr))
		}
	} else {
		var providers map[string]json.RawMessage
		if err := json.Unmarshal([]byte(stdout), &providers); err != nil {
			return stdout, fmt.Errorf("openclaw providers: models.providers is not a JSON object: %v", err)
		}
		for id := range providers {
			wired[id] = true
		}
	}
	ids := make([]string, 0, len(wired))
	for id := range wired {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := strings.Join(ids, "\n")
	var missing []string
	for _, id := range expected {
		if !wired[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return out, fmt.Errorf("openclaw providers: not wired: %s (wired: %s)", strings.Join(missing, ", "), strings.Join(ids, ", "))
	}
	return out, nil
}

// extractJSONPath pulls a dotted path out of a JSON document (e.g. "status" from
// {"status":"ok"}). Returns the raw document when the path is absent or unparsable.
func extractJSONPath(doc, path string) string {
	if path == "" {
		return doc
	}
	var v any
	if err := json.Unmarshal([]byte(doc), &v); err != nil {
		return doc
	}
	cur := v
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return doc
		}
		cur, ok = m[part]
		if !ok {
			return doc
		}
	}
	b, err := json.Marshal(cur)
	if err != nil {
		return doc
	}
	return string(b)
}

// shellJoin quotes each argument for a single shell invocation.
func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", "'\\''") + "'"
	}
	return strings.Join(quoted, " ")
}
