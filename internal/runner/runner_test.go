package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/clearspan-engineering/llm-eval-gate/internal/suite"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResponse(status int, payload any) *http.Response {
	raw, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(raw)),
	}
}

func TestParseReplayJSONLAndArray(t *testing.T) {
	jsonl := `
# comment line
{"caseId":"C1","output":"ok","inputTokens":10,"outputTokens":5,"latencyMs":120}
{"caseId":"C2","output":"done","inputTokens":20,"outputTokens":10,"latencyMs":200}
`
	m, err := ParseReplayData([]byte(jsonl))
	if err != nil {
		t.Fatalf("ParseReplayData JSONL failed: %v", err)
	}
	if len(m) != 2 || m["C1"].Output != "ok" || m["C2"].LatencyMs != 200 {
		t.Fatalf("unexpected replay map: %+v", m)
	}

	arr := `[{"caseId":"C3","output":"arr","inputTokens":5,"outputTokens":5,"latencyMs":50}]`
	m2, err := ParseReplayData([]byte(arr))
	if err != nil || len(m2) != 1 || m2["C3"].Output != "arr" {
		t.Fatalf("ParseReplayData array failed: err=%v map=%+v", err, m2)
	}
}

func TestRunLiveOpenAIAndAnthropicAndRejectsHTTP(t *testing.T) {
	s := &suite.EvalSuite{
		Name:  "live-test",
		Model: "test-model",
		Cases: []suite.TestCase{
			{ID: "C1", Prompt: "ping"},
		},
	}

	// Refuse plain HTTP on non-localhost
	if _, err := RunLive(context.Background(), s, Options{
		Provider: "openai",
		Endpoint: "http://evil.example.com/v1/chat/completions",
	}); err == nil {
		t.Fatalf("expected non-HTTPS remote endpoint to be rejected")
	}

	// OpenAI mock transport
	openaiRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(200, map[string]any{
			"model": "gpt-test",
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": "pong",
						"tool_calls": []map[string]any{
							{"function": map[string]any{"name": "k8s.get_pods", "arguments": `{"namespace":"prod"}`}},
						},
					},
				},
			},
			"usage": map[string]int{"prompt_tokens": 25, "completion_tokens": 12},
		}), nil
	})

	res, err := RunLive(context.Background(), s, Options{
		Provider:  "openai",
		Endpoint:  "https://api.openai.com/v1/chat/completions",
		Transport: openaiRT,
	})
	if err != nil {
		t.Fatalf("RunLive openai failed: %v", err)
	}
	got := res["C1"]
	if got.Error != "" || got.Output != "pong" || len(got.ToolCalls) != 1 || got.InputTokens != 25 {
		t.Fatalf("unexpected openai result: %+v", got)
	}

	// Anthropic mock transport
	anthropicRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("anthropic-version") == "" {
			t.Errorf("missing anthropic-version header")
		}
		return jsonResponse(200, map[string]any{
			"model": "claude-test",
			"content": []map[string]any{
				{"type": "text", "text": "hello from claude"},
				{"type": "tool_use", "name": "otel.query", "input": map[string]any{"service": "api"}},
			},
			"usage": map[string]int{"input_tokens": 30, "output_tokens": 15},
		}), nil
	})

	aRes, err := RunLive(context.Background(), s, Options{
		Provider:  "anthropic",
		Endpoint:  "https://api.anthropic.com/v1/messages",
		Transport: anthropicRT,
	})
	if err != nil {
		t.Fatalf("RunLive anthropic failed: %v", err)
	}
	if aRes["C1"].Output != "hello from claude" || len(aRes["C1"].ToolCalls) != 1 {
		t.Fatalf("unexpected anthropic result: %+v", aRes["C1"])
	}

	// Custom HTTP agent endpoint mock transport
	httpRT := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return jsonResponse(200, map[string]any{
			"output":       "custom ok",
			"inputTokens":  11,
			"outputTokens": 7,
		}), nil
	})
	hRes, err := RunLive(context.Background(), s, Options{
		Provider:  "http",
		Endpoint:  "https://agent.internal/eval",
		Transport: httpRT,
	})
	if err != nil || hRes["C1"].Output != "custom ok" {
		t.Fatalf("unexpected custom http result: err=%v res=%+v", err, hRes["C1"])
	}
}
