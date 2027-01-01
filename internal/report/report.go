package report

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/clearspan-engineering/llm-eval-gate/internal/evaluator"
)

const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiRed    = "\033[31m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiCyan   = "\033[36m"
)

// Sanitize strips ANSI escapes and control characters from untrusted strings.
func Sanitize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0x1b {
			if i+1 < len(s) && s[i+1] == '[' {
				i += 2
				for i < len(s) && !((s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z')) {
					i++
				}
			}
			continue
		}
		if c < 0x20 || c == 0x7f {
			if c == '\t' || c == '\n' {
				b.WriteByte(' ')
			}
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func escapeMD(s string) string {
	clean := Sanitize(s)
	r := strings.NewReplacer("|", "\\|", "`", "'", "\r", " ", "\n", " ")
	return r.Replace(clean)
}

func escapeGHA(s string) string {
	clean := Sanitize(s)
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	return r.Replace(clean)
}

// RenderTerminal writes a human-readable ANSI (or plain when color=false) evaluation summary.
func RenderTerminal(w io.Writer, rep evaluator.EvalReport, color bool) {
	c := func(code, text string) string {
		if !color {
			return text
		}
		return code + text + ansiReset
	}

	s := rep.Summary
	verdictStyled := c(ansiGreen+ansiBold, "PASS")
	if s.Verdict == evaluator.VerdictFail {
		verdictStyled = c(ansiRed+ansiBold, "FAIL")
	}

	fmt.Fprintf(w, "\n%s\n", c(ansiCyan+ansiBold, "Clearspan Engineering | llm-eval-gate ("+rep.ToolVersion+")"))
	fmt.Fprintf(w, "Suite: %s  |  Model: %s  |  Source: %s\n", Sanitize(s.SuiteName), Sanitize(s.Model), Sanitize(s.Source))
	fmt.Fprintf(w, "Verdict: %s  (%d/%d passed, %.1f%% pass rate)\n\n", verdictStyled, s.PassedCases, s.TotalCases, s.PassRate*100)

	fmt.Fprintf(w, "%s\n", c(ansiBold, "Key Telemetry"))
	fmt.Fprintf(w, "  Pass Rate:           %.1f%% (%d/%d)\n", s.PassRate*100, s.PassedCases, s.TotalCases)
	if s.GroundingCheckedCases > 0 {
		fmt.Fprintf(w, "  Citation Grounding:  %.1f%% (%d/%d)\n", s.GroundingRate*100, s.GroundingPassedCases, s.GroundingCheckedCases)
	}
	fmt.Fprintf(w, "  Latency (P50 / P95): %dms / %dms\n", s.P50LatencyMs, s.P95LatencyMs)
	fmt.Fprintf(w, "  Tokens (In / Out):   %d / %d\n", s.TotalInputTokens, s.TotalOutputTokens)
	fmt.Fprintf(w, "  Suite Cost / 10k:    $%.5f  (projected $%.2f per 10,000 calls)\n", s.TotalCostUSD, s.Projected10kCallsUSD)
	fmt.Fprintf(w, "  Safety Leaks / Tools:%d leaks, %d forbidden tool calls\n", s.LeakCount, s.ForbiddenToolCount)

	if rep.BaselineDiff != nil {
		d := rep.BaselineDiff
		fmt.Fprintf(w, "\n%s (vs %s)\n", c(ansiBold, "Baseline Regression Diff"), Sanitize(d.BaselineModel))
		fmt.Fprintf(w, "  Pass Rate Delta:     %+.1f%%\n", d.PassRateDelta*100)
		fmt.Fprintf(w, "  Grounding Delta:     %+.1f%%\n", d.GroundingRateDelta*100)
		fmt.Fprintf(w, "  P95 Latency Delta:   %+.1f%%\n", d.P95LatencyDeltaPct)
		fmt.Fprintf(w, "  Cost Delta:          %+.1f%%\n", d.CostDeltaPct)
		if len(d.NewlyFailingCases) > 0 {
			fmt.Fprintf(w, "  Newly Failing Cases: %s\n", c(ansiRed, strings.Join(d.NewlyFailingCases, ", ")))
		}
	}

	if len(s.GateBreaches) > 0 {
		fmt.Fprintf(w, "\n%s\n", c(ansiRed+ansiBold, "Gate Breaches"))
		for _, b := range s.GateBreaches {
			fmt.Fprintf(w, "  [%s] %s: %s\n", b.Severity, b.Code, Sanitize(b.Message))
		}
	}

	fmt.Fprintf(w, "\n%s\n", c(ansiBold, "Case Breakdown"))
	for _, r := range rep.Results {
		status := c(ansiGreen, "PASS")
		if !r.Passed {
			status = c(ansiRed, "FAIL")
		}
		fmt.Fprintf(w, "  %s  %-12s %-11s %4dms  %5d tok  $%.5f\n",
			status, Sanitize(r.CaseID), Sanitize(r.Category), r.LatencyMs, r.TotalTokens, r.EstCostUSD)
		for _, f := range r.Failures {
			fmt.Fprintf(w, "        %s [%s] %s\n", c(ansiYellow, "->"), f.Code, Sanitize(f.Message))
		}
	}
	fmt.Fprintln(w)
}

// RenderMarkdown outputs a PR-comment-ready Markdown report.
func RenderMarkdown(w io.Writer, rep evaluator.EvalReport) {
	s := rep.Summary
	fmt.Fprintf(w, "# LLM Eval Gate Report: `%s`\n\n", escapeMD(s.SuiteName))
	fmt.Fprintf(w, "- **Verdict:** **%s**\n", s.Verdict)
	fmt.Fprintf(w, "- **Model:** `%s` (`%s`)\n", escapeMD(s.Model), escapeMD(s.Source))
	fmt.Fprintf(w, "- **Pass Rate:** %.1f%% (%d/%d)\n", s.PassRate*100, s.PassedCases, s.TotalCases)
	if s.GroundingCheckedCases > 0 {
		fmt.Fprintf(w, "- **Citation Grounding:** %.1f%% (%d/%d)\n", s.GroundingRate*100, s.GroundingPassedCases, s.GroundingCheckedCases)
	}
	fmt.Fprintf(w, "- **Latency (P50 / P95):** %dms / %dms\n", s.P50LatencyMs, s.P95LatencyMs)
	fmt.Fprintf(w, "- **Estimated Cost:** $%.5f suite ($%.2f projected per 10,000 calls)\n\n", s.TotalCostUSD, s.Projected10kCallsUSD)

	if rep.BaselineDiff != nil {
		d := rep.BaselineDiff
		fmt.Fprintf(w, "## Baseline Comparison (`%s`)\n\n", escapeMD(d.BaselineModel))
		fmt.Fprintf(w, "| Metric | Delta |\n|---|---|\n")
		fmt.Fprintf(w, "| Pass Rate | %+.1f%% |\n", d.PassRateDelta*100)
		fmt.Fprintf(w, "| Citation Grounding | %+.1f%% |\n", d.GroundingRateDelta*100)
		fmt.Fprintf(w, "| P95 Latency | %+.1f%% |\n", d.P95LatencyDeltaPct)
		fmt.Fprintf(w, "| Token Cost | %+.1f%% |\n\n", d.CostDeltaPct)
	}

	if len(s.GateBreaches) > 0 {
		fmt.Fprintf(w, "## Gate Breaches\n\n")
		for _, b := range s.GateBreaches {
			fmt.Fprintf(w, "- **[%s] `%s`**: %s\n", b.Severity, b.Code, escapeMD(b.Message))
		}
		fmt.Fprintln(w)
	}

	fmt.Fprintf(w, "## Test Cases\n\n")
	fmt.Fprintf(w, "| Case | Category | Status | Latency | Tokens | Details |\n|---|---|---|---:|---:|---|\n")
	for _, r := range rep.Results {
		st := "PASS"
		detail := "All assertions passed"
		if !r.Passed {
			st = "FAIL"
			msgs := make([]string, 0, len(r.Failures))
			for _, f := range r.Failures {
				msgs = append(msgs, fmt.Sprintf("`%s`: %s", f.Code, escapeMD(f.Message)))
			}
			detail = strings.Join(msgs, "; ")
		}
		fmt.Fprintf(w, "| `%s` | %s | **%s** | %dms | %d | %s |\n",
			escapeMD(r.CaseID), escapeMD(r.Category), st, r.LatencyMs, r.TotalTokens, detail)
	}
}

// RenderJSON writes the schema-versioned EvalReport JSON.
func RenderJSON(w io.Writer, rep evaluator.EvalReport) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rep)
}

// RenderGitHubAnnotations emits GitHub Actions workflow commands (::error:: / ::warning::).
func RenderGitHubAnnotations(w io.Writer, rep evaluator.EvalReport) {
	for _, b := range rep.Summary.GateBreaches {
		fmt.Fprintf(w, "::error title=LLM Eval Gate (%s)::%s\n", escapeGHA(b.Code), escapeGHA(b.Message))
	}
	for _, r := range rep.Results {
		for _, f := range r.Failures {
			lvl := "error"
			if f.Severity == "MEDIUM" {
				lvl = "warning"
			}
			fmt.Fprintf(w, "::%s title=%s (%s)::%s\n", lvl, escapeGHA(r.CaseID), escapeGHA(f.Code), escapeGHA(f.Message))
		}
	}
}

// RenderSARIF writes SARIF v2.1.0 JSON for GitHub Code Scanning integration.
func RenderSARIF(w io.Writer, rep evaluator.EvalReport) error {
	type sarifMessage struct {
		Text string `json:"text"`
	}
	type sarifResult struct {
		RuleID  string       `json:"ruleId"`
		Level   string       `json:"level"`
		Message sarifMessage `json:"message"`
	}
	type sarifRule struct {
		ID               string       `json:"id"`
		ShortDescription sarifMessage `json:"shortDescription"`
	}

	rulesMap := map[string]sarifRule{}
	var results []sarifResult

	addFinding := func(ruleID, severity, text string) {
		if _, ok := rulesMap[ruleID]; !ok {
			rulesMap[ruleID] = sarifRule{
				ID:               ruleID,
				ShortDescription: sarifMessage{Text: "LLM evaluation regression or safety check: " + ruleID},
			}
		}
		lvl := "error"
		if severity == "MEDIUM" {
			lvl = "warning"
		}
		results = append(results, sarifResult{
			RuleID:  ruleID,
			Level:   lvl,
			Message: sarifMessage{Text: Sanitize(text)},
		})
	}

	for _, b := range rep.Summary.GateBreaches {
		addFinding(b.Code, b.Severity, "[GATE] "+b.Message)
	}
	for _, r := range rep.Results {
		for _, f := range r.Failures {
			addFinding(f.Code, f.Severity, fmt.Sprintf("[%s] %s", r.CaseID, f.Message))
		}
	}

	rules := make([]sarifRule, 0, len(rulesMap))
	for _, rl := range rulesMap {
		rules = append(rules, rl)
	}

	doc := map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []map[string]any{
			{
				"tool": map[string]any{
					"driver": map[string]any{
						"name":           "llm-eval-gate",
						"version":        rep.ToolVersion,
						"informationUri": "https://github.com/clearspan-engineering/llm-eval-gate",
						"rules":          rules,
					},
				},
				"results": results,
			},
		},
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}
