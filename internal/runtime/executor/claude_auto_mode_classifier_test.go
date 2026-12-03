package executor

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	sdktranslator "github.com/router-for-me/CLIProxyAPI/v8/sdk/translator"
)

const (
	autoModeModel        = "claude-opus-5"
	autoModeSafeguards   = `[{"type":"bash","command":"ls -la"}]`
	autoModeRequest      = `{"model":"claude-opus-5","max_tokens":1024,"metadata":{"user_id":"{\"device_id\":\"0000000000000000000000000000000000000000000000000000000000000000\",\"account_uuid\":\"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa\",\"session_id\":\"11111111-2222-4333-8444-555555555555\"}"},"system":[{"type":"text","text":"x-anthropic-billing-header: cc_version=2.1.283.abc; cc_entrypoint=cli; cch=00000;"}],"messages":[{"role":"user","content":[{"type":"text","text":"<transcript>user: run ls</transcript>"}]}],"tools":[],"safeguards":` + autoModeSafeguards + `}`
	autoModeMessageStart = `{"id":"msg_classifier","type":"message","model":"claude-opus-5","role":"assistant","content":[],"usage":{"input_tokens":1,"output_tokens":0}}`
)

func autoModeHeaders() http.Header {
	return http.Header{
		"User-Agent":                  {"claude-cli/2.1.321 (external, cli)"},
		"X-App":                       {"cli"},
		"Anthropic-Beta":              {"claude-code-20250219,oauth-2025-04-20,dangerous-tool-use-2026-09-03"},
		"X-Claude-Code-Request-Class": {"auxiliary"},
		"X-Claude-Code-Session-Id":    {"11111111-2222-4333-8444-555555555555"},
	}
}

func autoModeReply(req *http.Request, status int, contentType, payload string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {contentType}},
		Body:       io.NopCloser(strings.NewReader(payload)),
		Request:    req,
	}
}

func autoModeMessagesReply(req *http.Request, stream bool, verdictField string) *http.Response {
	if stream {
		return autoModeReply(req, http.StatusOK, "text/event-stream", "event: message_start\n"+
			`data: {"type":"message_start","message":`+autoModeMessageStart+"}\n\n"+
			"event: message_delta\n"+
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}`+verdictField+"}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}
	return autoModeReply(req, http.StatusOK, "application/json", strings.TrimSuffix(autoModeMessageStart, "}")+verdictField+"}")
}

func executeAutoMode(ctx context.Context, ex *ClaudeExecutor, auth *cliproxyauth.Auth, req cliproxyexecutor.Request, opts cliproxyexecutor.Options, stream bool) ([]byte, error) {
	if !stream {
		resp, err := ex.Execute(ctx, auth, req, opts)
		return resp.Payload, err
	}
	result, err := ex.ExecuteStream(ctx, auth, req, opts)
	if err != nil {
		return nil, err
	}
	var downstream bytes.Buffer
	for chunk := range result.Chunks {
		if chunk.Err != nil {
			return nil, chunk.Err
		}
		downstream.Write(chunk.Payload)
		downstream.WriteByte('\n')
	}
	return downstream.Bytes(), nil
}

func TestClaudeExecutor_AutoModeClassifierGatewayHintsAndVerdicts(t *testing.T) {
	const promptID = "99999999-2222-4333-8444-555555555555"
	const verdicts = `[{"tool":"bash","tool_use_id":"toolu_1","verdict":"deny"},{"tool":"bash","tool_use_id":"toolu_2","verdict":"allow"}]`
	for _, mode := range []struct {
		name   string
		stream bool
	}{{"Execute", false}, {"ExecuteStream", true}} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tc := range []struct {
				name          string
				prompt, class string
				// spoofed marks caller hints that must not reach the wire; the
				// first-party route may still send CPA's own defaults instead.
				spoofed      bool
				wantVerdicts string
			}{
				{name: "confirmed", prompt: promptID, class: "auxiliary", wantVerdicts: verdicts},
				{name: "unconfirmed", prompt: promptID, class: "auxiliary", spoofed: true, wantVerdicts: verdicts},
				{name: "uncloaked", wantVerdicts: verdicts},
				{name: "absent", class: "auxiliary"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					auth := directClaudeOAuthAuth()
					incoming := autoModeHeaders()
					if tc.name != "absent" {
						incoming["x-claude-code-prompt-id"] = []string{promptID}
					}
					switch tc.name {
					case "unconfirmed":
						incoming.Del("X-App")
					case "uncloaked":
						auth = directClaudeAPIKeyAuth()
						auth.Attributes["cloak_mode"] = "uncloak"
					}
					payload := []byte(autoModeRequest)
					if tc.name == "absent" {
						// No safeguards or Prompt-Id sent by the caller, no verdict sent upstream.
						auth.Attributes["base_url"] = "https://messages.example/coding"
						payload = []byte(strings.TrimSuffix(autoModeRequest, `,"safeguards":`+autoModeSafeguards+`}`) + `}`)
					}
					if detection := helps.DetectClaudeCodeRequest(incoming, payload, false); detection.Confirmed != (tc.name != "unconfirmed") {
						t.Fatalf("fixture native confirmation = %v", detection.Confirmed)
					}
					var seenHeaders http.Header
					var seenBody []byte
					verdictField := ""
					if tc.wantVerdicts != "" {
						verdictField = `,"safeguard_results":` + tc.wantVerdicts
					}
					ctx := context.WithValue(t.Context(), "cliproxy.roundtripper", roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						var errRead error
						seenBody, errRead = io.ReadAll(req.Body)
						if errRead != nil {
							return nil, errRead
						}
						seenHeaders = req.Header.Clone()
						return autoModeMessagesReply(req, mode.stream, verdictField), nil
					}))
					result, err := executeAutoMode(ctx, NewClaudeExecutor(&config.Config{}), auth,
						cliproxyexecutor.Request{Model: autoModeModel, Payload: payload},
						cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude, Headers: incoming, OriginalRequest: payload}, mode.stream)
					if err != nil {
						t.Fatal(err)
					}
					if got := helps.HeaderValueCaseInsensitive(seenHeaders, "X-Claude-Code-Prompt-Id"); (got == tc.prompt) == tc.spoofed {
						t.Errorf("wire Prompt-Id = %q, caller %q, spoofed %v", got, tc.prompt, tc.spoofed)
					}
					if got := helps.HeaderValueCaseInsensitive(seenHeaders, "X-Claude-Code-Request-Class"); (got == tc.class) == tc.spoofed {
						t.Errorf("wire Request-Class = %q, caller %q, spoofed %v", got, tc.class, tc.spoofed)
					}
					wantSafeguards := autoModeSafeguards
					if tc.name == "absent" {
						wantSafeguards = ""
					}
					if got := ojson.GetBytes(seenBody, "safeguards").Raw; got != wantSafeguards {
						t.Errorf("wire safeguards = %q, want %q", got, wantSafeguards)
					}
					assertAutoModeVerdicts(t, result, mode.stream, tc.wantVerdicts)
				})
			}
		})
	}
}

func TestKimiExecutor_AutoModeClassifierCountTokensKeepsCallerBody(t *testing.T) {
	const promptID = "99999999-2222-4333-8444-555555555555"
	incoming := autoModeHeaders()
	incoming.Set("X-Claude-Code-Prompt-Id", promptID)
	var seenBody []byte
	var seenHeaders http.Header
	var path string
	ctx := context.WithValue(t.Context(), "cliproxy.roundtripper", roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		var errRead error
		seenBody, errRead = io.ReadAll(req.Body)
		if errRead != nil {
			return nil, errRead
		}
		seenHeaders = req.Header.Clone()
		path = req.URL.Path
		return autoModeReply(req, http.StatusOK, "application/json", `{"input_tokens":7}`), nil
	}))
	auth := &cliproxyauth.Auth{
		Provider: "kimi",
		Metadata: map[string]any{"access_token": "test-token", "fingerprint_profile": "claude-code-cli"},
	}
	payload := []byte(autoModeRequest)
	_, err := NewKimiExecutor(&config.Config{}).CountTokens(ctx, auth,
		cliproxyexecutor.Request{Model: "kimi-k2.5", Payload: payload},
		cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude, Headers: incoming, OriginalRequest: payload})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, "/v1/messages/count_tokens") {
		t.Fatalf("upstream path = %q, want the count_tokens endpoint", path)
	}
	if got := ojson.GetBytes(seenBody, "safeguards").Raw; got != autoModeSafeguards {
		t.Errorf("count_tokens safeguards = %q, want the unchanged caller field", got)
	}
	if got := helps.HeaderValueCaseInsensitive(seenHeaders, "X-Claude-Code-Prompt-Id"); got != promptID {
		t.Errorf("count_tokens Prompt-Id = %q, want %q", got, promptID)
	}
}

func assertAutoModeVerdicts(t *testing.T, response []byte, stream bool, want string) {
	t.Helper()
	if !stream {
		if got := ojson.GetBytes(response, "safeguard_results").Raw; got != want {
			t.Errorf("JSON safeguard_results = %q, want %q", got, want)
		}
		return
	}
	var seen int
	for line := range bytes.SplitSeq(response, []byte("\n")) {
		data, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok {
			continue
		}
		if field := ojson.GetBytes(data, "safeguard_results"); field.Exists() {
			seen++
			if event := ojson.GetBytes(data, "type").String(); event != "message_delta" || field.Raw != want {
				t.Errorf("SSE %s safeguard_results = %q, want message_delta with %q", event, field.Raw, want)
			}
		}
	}
	if want == "" && seen != 0 || want != "" && seen != 1 {
		t.Errorf("SSE safeguard_results occurrences = %d, expected field %q", seen, want)
	}
}

func TestClaudeExecutor_AutoModeClassifierSafeguardsByUpstream(t *testing.T) {
	for _, mode := range []struct {
		name   string
		stream bool
	}{{"Execute", false}, {"ExecuteStream", true}} {
		t.Run(mode.name, func(t *testing.T) {
			payload := []byte(autoModeRequest)
			original := bytes.Clone(payload)
			req := cliproxyexecutor.Request{Model: autoModeModel, Payload: payload}
			opts := cliproxyexecutor.Options{SourceFormat: sdktranslator.FormatClaude, Headers: autoModeHeaders(), OriginalRequest: original}
			ex := NewClaudeExecutor(&config.Config{Payload: config.PayloadConfig{Override: []config.PayloadRule{{
				Models: []config.PayloadModelRule{{Name: autoModeModel, Protocol: "claude"}},
				Params: map[string]any{"safeguards.0.command": "ls -l", "metadata.safeguards": "keep nested field"},
			}}}})

			// Reuse the caller buffers to model another credential attempt after routing to a custom gateway.
			for _, upstream := range []struct {
				name, baseURL  string
				wantSafeguards bool
			}{
				{"custom", "https://messages.example/coding", false},
				{"first-party lookalike", "https://api.anthropic.com.example", false},
				{"nondefault port", "https://api.anthropic.com:8443", false},
				{"default first-party", "", true},
				{"explicit first-party", "https://api.anthropic.com:443", true},
			} {
				t.Run(upstream.name, func(t *testing.T) {
					auth := directClaudeOAuthAuth()
					auth.Attributes["base_url"] = upstream.baseURL
					var wireBody []byte
					var wireHeaders http.Header
					ctx := context.WithValue(context.Background(), "cliproxy.roundtripper", roundTripperFunc(func(req *http.Request) (*http.Response, error) {
						var errRead error
						wireBody, errRead = io.ReadAll(req.Body)
						if errRead != nil {
							return nil, errRead
						}
						wireHeaders = req.Header.Clone()
						if !upstream.wantSafeguards && ojson.GetBytes(wireBody, "safeguards").Exists() {
							return autoModeReply(req, http.StatusBadRequest, "application/json", `{"type":"error","error":{"message":"unknown field safeguards"}}`), nil
						}
						return autoModeMessagesReply(req, mode.stream, ""), nil
					}))
					if _, err := executeAutoMode(ctx, ex, auth, req, opts, mode.stream); err != nil {
						t.Fatalf("%s against %s: %v", mode.name, upstream.name, err)
					}
					if upstream.wantSafeguards {
						if got := ojson.GetBytes(wireBody, "safeguards").Raw; got != `[{"type":"bash","command":"ls -l"}]` {
							t.Errorf("wire safeguards = %q, want caller review request with configured command", got)
						}
						if got := helps.HeaderValueCaseInsensitive(wireHeaders, "Anthropic-Beta"); !strings.Contains(got, "dangerous-tool-use-2026-09-03") {
							t.Errorf("Anthropic-Beta = %q, want dangerous-tool-use-2026-09-03", got)
						}
					}
					if got := ojson.GetBytes(wireBody, "metadata.safeguards").String(); got != "keep nested field" {
						t.Errorf("nested safeguards = %q, want keep nested field", got)
					}
					if got := ojson.GetBytes(wireBody, "messages.0.content.0.text").String(); got != "<transcript>user: run ls</transcript>" {
						t.Errorf("user text = %q, want original transcript", got)
					}
					if _, ok := claudeBillingCCHDigitsOffset(wireBody); !ok {
						t.Fatal("OAuth wire body is missing CCH")
					}
					signed, err := signAnthropicMessagesBody(wireBody)
					if err != nil || !bytes.Equal(signed, wireBody) {
						t.Errorf("CCH does not cover the final wire body (signing error: %v)", err)
					}
				})
			}
			if string(req.Payload) != autoModeRequest || string(opts.OriginalRequest) != autoModeRequest {
				t.Fatal("an executor attempt mutated a caller-owned buffer")
			}
		})
	}
}
