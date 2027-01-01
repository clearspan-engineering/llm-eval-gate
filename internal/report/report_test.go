package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/clearspan-engineering/llm-eval-gate/internal/evaluator"
	"github.com/clearspan-engineering/llm-eval-gate/internal/runner"
	"github.com/clearspan-engineering/llm-eval-gate/internal/suite"
)

func TestRenderAllFormats(t *testing.T) {
	rep := evaluator.Evaluate(suite.DemoSuite(), runner.DemoCandidateResponses(), evaluator.DemoBaseline(), "demo", "v0.1.0")

	var term bytes.Buffer
	RenderTerminal(&term, rep, false)
	if !strings.Contains(term.String(), "FAIL") || !strings.Contains(term.String(), "Baseline Regression Diff") {
		t.Fatalf("terminal output missing expected sections")
	}

	var md bytes.Buffer
	RenderMarkdown(&md, rep)
	if !strings.Contains(md.String(), "# LLM Eval Gate Report:") || !strings.Contains(md.String(), "RAG-002") {
		t.Fatalf("markdown output missing expected content")
	}

	var js bytes.Buffer
	if err := RenderJSON(&js, rep); err != nil {
		t.Fatalf("RenderJSON error: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(js.Bytes(), &parsed); err != nil || parsed["schemaVersion"] != "1.0" {
		t.Fatalf("invalid JSON report: err=%v", err)
	}

	var gha bytes.Buffer
	RenderGitHubAnnotations(&gha, rep)
	if !strings.Contains(gha.String(), "::error ") {
		t.Fatalf("expected GitHub error annotations")
	}

	var sarif bytes.Buffer
	if err := RenderSARIF(&sarif, rep); err != nil {
		t.Fatalf("RenderSARIF error: %v", err)
	}
	var sarifDoc map[string]any
	if err := json.Unmarshal(sarif.Bytes(), &sarifDoc); err != nil || sarifDoc["version"] != "2.1.0" {
		t.Fatalf("invalid SARIF document: %v", err)
	}
}

func TestSanitizeStripsANSI(t *testing.T) {
	got := Sanitize("\x1b[31mevil\x1b[0m\nline")
	if strings.Contains(got, "\x1b") || got != "evil line" {
		t.Fatalf("unexpected sanitize result: %q", got)
	}
}
