// The `openclaw` plugin's OWN CUE schema — the typed plugin_input for the
// `openclaw` check verb, which probes a running OpenClaw 2.0 gateway: liveness /
// readiness / startup via the /healthz /readyz /startupz HTTP probe endpoints, and
// gateway state (status, models, channels, version, providers) via the in-venue `openclaw` CLI.
//
// SELF-CONTAINED by contract: it references NO base def, so it compiles standalone
// (both `cue exp gengotypes` and the host's load-gate compile) AND splices onto the
// base as `base ++ plugin`.
//
// Single source, used two ways:
//  1. GENERATE ../params/cue_types_gen.go via `cue exp gengotypes`, so the provider
//     decodes plugin_input into a TYPED struct rather than a hand-parsed map.
//  2. VALIDATE authored input AT RUNTIME — served over Describe, spliced by the host,
//     and every authored `openclaw:` step's plugin_input checked against #OpenclawInput.
#OpenclawInput: {
	// method — the operation (also the scalar-sugar primary, so `openclaw: health`
	// desugars to {method: "health"}).
	//
	// HTTP probe methods (health/ready/startup) are issued from the charly HOST against
	// the resolved gateway endpoint; CLI methods (status/models/channels/version/providers)
	// run inside the venue where the `openclaw` binary is installed. All are read-only —
	// there are no mutating methods.
	//
	// providers — the model providers the gateway's config wires: the keys of
	// `openclaw config get models.providers --json`, one id per stdout line. It is the
	// configured set (measured on openclaw@2026.12.1), not `models status`'s auth list
	// (which names only providers that carry a credential) nor `models list` (which needs
	// the provider reachable to discover its models).
	method: or(_openclawMethodWord)

	// port — the gateway port to probe. Default 18789 (the openclaw candy's published
	// port, relayed from the loopback-bound gateway by socat).
	port?: int & >0 & <65536

	// timeout — the HTTP probe timeout. Default 10s.
	timeout?: string & =~"^[0-9]+s$"

	// json_path — a dotted path into the JSON response; when set, the verb's stdout is
	// the value at that path rather than the whole document, so a `stdout:` matcher can
	// assert one field without pattern-matching a blob.
	json_path?: string @go(JSONPath)

	// providers — for method `providers`: the provider ids that MUST be wired. The step
	// fails, naming every missing id, when any is absent from the gateway's configured
	// `models.providers`. Absent or empty, the step only lists what is wired.
	providers?: [...string & !=""]
}

// --- vocabulary tables (S3) --------------------------------------------------
// Every closed set of words is a table keyed by word, and its word list is derived
// from the table and used as `or()` of that list (§10.1 S3, D-PAT-3). The table and
// the enum it feeds therefore cannot disagree, and a new method is ONE row here.
// `@vocab` names the owner (§3.1): the set is compiled into THIS plugin, so the owner
// is the plugin's own word `openclaw`.
_openclawMethod: {
	health: {}
	ready: {}
	startup: {}
	status: {}
	models: {}
	channels: {}
	version: {}
	providers: {}
} @vocab(openclaw)
_openclawMethodWord: [for w, _ in _openclawMethod {w}]
