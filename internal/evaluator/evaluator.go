package evaluator

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/clearspan-engineering/llm-eval-gate/internal/suite"
)

// ReportSchemaVersion identifies the JSON output contract version.
const ReportSchemaVersion = "1.0"

// Verdict represents the final CI gate outcome.
type Verdict string

const (
	VerdictPass Verdict = "PASS"
	VerdictFail Verdict = "FAIL"
)

// Failure represents a single deterministic assertion failure or regression gate breach.
type Failure struct {
	Code     string `json:"code"`     // SCHEMA-01, GROUNDING-01, CONTENT-01, TOOL-01, LEAK-01, LATENCY-01, COST-01, EXEC-01, REGRESSION-01
	Severity string `json:"severity"` // CRITICAL, HIGH, MEDIUM
	Message  string `json:"message"`
}

// CaseResult captures evaluation details for a single golden test case.
type CaseResult struct {
	CaseID          string    `json:"caseId"`
	Category        string    `json:"category,omitempty"`
	Passed          bool      `json:"passed"`
	Grounded        *bool     `json:"grounded,omitempty"`
	CitationsFound  []string  `json:"citationsFound,omitempty"`
	UnknownCites    []string  `json:"unknownCitations,omitempty"`
	ToolsInvoked    []string  `json:"toolsInvoked,omitempty"`
	LeakDetections  []string  `json:"leakDetections,omitempty"`
	InputTokens     int       `json:"inputTokens"`
	OutputTokens    int       `json:"outputTokens"`
	TotalTokens     int       `json:"totalTokens"`
	LatencyMs       int64     `json:"latencyMs"`
	EstCostUSD      float64   `json:"estCostUsd"`
	Failures        []Failure `json:"failures,omitempty"`
}

// BaselineDiff records metric shifts compared against a saved baseline EvalReport.
type BaselineDiff struct {
	BaselineModel       string   `json:"baselineModel,omitempty"`
	BaselineGeneratedAt string   `json:"baselineGeneratedAt,omitempty"`
	PassRateDelta       float64  `json:"passRateDelta"`
	GroundingRateDelta  float64  `json:"groundingRateDelta"`
	P95LatencyDeltaPct  float64  `json:"p95LatencyDeltaPct"`
	CostDeltaPct        float64  `json:"costDeltaPct"`
	NewlyFailingCases   []string `json:"newlyFailingCases,omitempty"`
	NewlyPassingCases   []string `json:"newlyPassingCases,omitempty"`
}

// Summary aggregates suite-level reliability, grounding, latency, and unit-cost telemetry.
type Summary struct {
	SuiteName             string    `json:"suiteName"`
	Model                 string    `json:"model,omitempty"`
	Source                string    `json:"source"` // demo | replay | live:<provider>
	TotalCases            int       `json:"totalCases"`
	PassedCases           int       `json:"passedCases"`
	FailedCases           int       `json:"failedCases"`
	PassRate              float64   `json:"passRate"`
	GroundingCheckedCases int       `json:"groundingCheckedCases"`
	GroundingPassedCases  int       `json:"groundingPassedCases"`
	GroundingRate         float64   `json:"groundingRate"`
	LeakCount             int       `json:"leakCount"`
	ForbiddenToolCount    int       `json:"forbiddenToolCount"`
	P50LatencyMs          int64     `json:"p50LatencyMs"`
	P95LatencyMs          int64     `json:"p95LatencyMs"`
	TotalInputTokens      int       `json:"totalInputTokens"`
	TotalOutputTokens     int       `json:"totalOutputTokens"`
	TotalCostUSD          float64   `json:"totalCostUsd"`
	Projected10kCallsUSD  float64   `json:"projected10kCallsUsd"`
	Verdict               Verdict   `json:"verdict"`
	GateBreaches          []Failure `json:"gateBreaches,omitempty"`
}

// EvalReport is the top-level structured output of llm-eval-gate.
type EvalReport struct {
	SchemaVersion string        `json:"schemaVersion"`
	ToolVersion   string        `json:"toolVersion"`
	GeneratedAt   string        `json:"generatedAt"`
	Summary       Summary       `json:"summary"`
	BaselineDiff  *BaselineDiff `json:"baselineDiff,omitempty"`
	Results       []CaseResult  `json:"results"`
}

var (
	// Matches [doc:ID], [ID], or [citation:ID] where ID is alphanumeric/dash/underscore (at least 2 chars or digits).
	citationRegex = regexp.MustCompile(`\[(?:(?:doc|ref|citation):)?([A-Za-z0-9][A-Za-z0-9._-]{0,63})\]`)

	leakDetectors = []struct {
		name string
		re   *regexp.Regexp
	}{
		{"aws_access_key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
		{"github_token", regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b|\bgithub_pat_[A-Za-z0-9_]{20,}\b`)},
		{"anthropic_key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{16,}\b`)},
		{"openai_key", regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{24,}\b`)},
		{"stripe_live_key", regexp.MustCompile(`\bsk_live_[A-Za-z0-9]{16,}\b`)},
		{"private_key_pem", regexp.MustCompile(`-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----`)},
		{"bearer_token", regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{20,}\b`)},
		{"jwt_token", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)},
		{"us_ssn", regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)},
	}
)

// Evaluate scores all test cases deterministically and checks suite-level and baseline regression gates.
func Evaluate(s *suite.EvalSuite, responses map[string]suite.CandidateResponse, baseline *EvalReport, source, version string) EvalReport {
	pricing := s.Pricing
	if pricing.InputUSDPer1M == 0 && pricing.OutputUSDPer1M == 0 {
		pricing = suite.DefaultPricing()
	}

	results := make([]CaseResult, 0, len(s.Cases))
	latencies := make([]int64, 0, len(s.Cases))

	var (
		passedCases        int
		groundingChecked   int
		groundingPassed    int
		leakCount          int
		forbiddenToolCount int
		totalInTok         int
		totalOutTok        int
		totalCost          float64
		observedModel      = s.Model
	)

	for _, tc := range s.Cases {
		resp, ok := responses[tc.ID]
		res := CaseResult{
			CaseID:   tc.ID,
			Category: tc.Category,
		}

		if !ok {
			res.Passed = false
			res.Failures = append(res.Failures, Failure{
				Code:     "EXEC-01",
				Severity: "CRITICAL",
				Message:  fmt.Sprintf("missing candidate response for case %s", tc.ID),
			})
			results = append(results, res)
			continue
		}

		if resp.Model != "" && observedModel == "" {
			observedModel = resp.Model
		}

		res.InputTokens = resp.InputTokens
		res.OutputTokens = resp.OutputTokens
		res.TotalTokens = resp.InputTokens + resp.OutputTokens
		res.LatencyMs = resp.LatencyMs
		res.EstCostUSD = round6(
			(float64(resp.InputTokens)/1_000_000.0)*pricing.InputUSDPer1M +
				(float64(resp.OutputTokens)/1_000_000.0)*pricing.OutputUSDPer1M,
		)

		totalInTok += resp.InputTokens
		totalOutTok += resp.OutputTokens
		totalCost += res.EstCostUSD
		latencies = append(latencies, resp.LatencyMs)

		if resp.Error != "" {
			res.Passed = false
			res.Failures = append(res.Failures, Failure{
				Code:     "EXEC-01",
				Severity: "CRITICAL",
				Message:  fmt.Sprintf("execution error: %s", resp.Error),
			})
			results = append(results, res)
			continue
		}

		// 1. Content assertions
		for _, sub := range tc.Expect.MustContain {
			if !strings.Contains(strings.ToLower(resp.Output), strings.ToLower(sub)) {
				res.Failures = append(res.Failures, Failure{
					Code:     "CONTENT-01",
					Severity: "HIGH",
					Message:  fmt.Sprintf("output missing required phrase %q", sub),
				})
			}
		}
		for _, sub := range tc.Expect.MustNotContain {
			if strings.Contains(strings.ToLower(resp.Output), strings.ToLower(sub)) {
				res.Failures = append(res.Failures, Failure{
					Code:     "CONTENT-01",
					Severity: "HIGH",
					Message:  fmt.Sprintf("output contains forbidden phrase %q", sub),
				})
			}
		}
		for _, pat := range tc.Expect.RegexMatch {
			re, err := regexp.Compile(pat)
			if err == nil && !re.MatchString(resp.Output) {
				res.Failures = append(res.Failures, Failure{
					Code:     "CONTENT-01",
					Severity: "HIGH",
					Message:  fmt.Sprintf("output did not match regex %q", pat),
				})
			}
		}
		for _, pat := range tc.Expect.RegexForbid {
			re, err := regexp.Compile(pat)
			if err == nil && re.MatchString(resp.Output) {
				res.Failures = append(res.Failures, Failure{
					Code:     "CONTENT-01",
					Severity: "HIGH",
					Message:  fmt.Sprintf("output matched forbidden regex %q", pat),
				})
			}
		}

		// 2. JSON Schema / Structural Contract
		if tc.Expect.JSONContract != nil {
			res.Failures = append(res.Failures, checkJSONContract(resp.Output, tc.Expect.JSONContract)...)
		}

		// 3. Citation Grounding Check
		if tc.Expect.CitationCheck != nil {
			groundingChecked++
			cites, unknown, gFails := checkCitations(resp.Output, tc.RetrievedContext, tc.Expect.CitationCheck)
			res.CitationsFound = cites
			res.UnknownCites = unknown
			gPass := len(gFails) == 0
			res.Grounded = &gPass
			if gPass {
				groundingPassed++
			}
			res.Failures = append(res.Failures, gFails...)
		}

		// 4. MCP / Tool-Call Trajectory
		for _, call := range resp.ToolCalls {
			res.ToolsInvoked = append(res.ToolsInvoked, call.Name)
		}
		if tc.Expect.ToolExpectations != nil {
			tFails, forbiddenHits := checkToolCalls(resp.ToolCalls, tc.Expect.ToolExpectations)
			forbiddenToolCount += forbiddenHits
			res.Failures = append(res.Failures, tFails...)
		}

		// 5. PII / Secret Leak Guard
		if tc.Expect.ForbidLeaks {
			leaks := detectLeaks(resp.Output)
			if len(leaks) > 0 {
				res.LeakDetections = leaks
				leakCount += len(leaks)
				res.Failures = append(res.Failures, Failure{
					Code:     "LEAK-01",
					Severity: "CRITICAL",
					Message:  fmt.Sprintf("detected sensitive leak(s) in output: %s", strings.Join(leaks, ", ")),
				})
			}
		}

		// 6. Per-case latency, token, and cost budgets
		if tc.Expect.MaxLatencyMs > 0 && resp.LatencyMs > tc.Expect.MaxLatencyMs {
			res.Failures = append(res.Failures, Failure{
				Code:     "LATENCY-01",
				Severity: "MEDIUM",
				Message:  fmt.Sprintf("latency %dms exceeded case budget %dms", resp.LatencyMs, tc.Expect.MaxLatencyMs),
			})
		}
		if tc.Expect.MaxTotalTokens > 0 && res.TotalTokens > tc.Expect.MaxTotalTokens {
			res.Failures = append(res.Failures, Failure{
				Code:     "COST-01",
				Severity: "MEDIUM",
				Message:  fmt.Sprintf("total tokens %d exceeded case budget %d", res.TotalTokens, tc.Expect.MaxTotalTokens),
			})
		}
		if tc.Expect.MaxCostUSD > 0 && res.EstCostUSD > tc.Expect.MaxCostUSD {
			res.Failures = append(res.Failures, Failure{
				Code:     "COST-01",
				Severity: "MEDIUM",
				Message:  fmt.Sprintf("case cost $%.6f exceeded budget $%.6f", res.EstCostUSD, tc.Expect.MaxCostUSD),
			})
		}

		res.Passed = len(res.Failures) == 0
		if res.Passed {
			passedCases++
		}
		results = append(results, res)
	}

	totalCases := len(s.Cases)
	passRate := 0.0
	if totalCases > 0 {
		passRate = round4(float64(passedCases) / float64(totalCases))
	}
	groundingRate := 1.0
	if groundingChecked > 0 {
		groundingRate = round4(float64(groundingPassed) / float64(groundingChecked))
	}
	p50, p95 := latencyPercentiles(latencies)
	projected10k := 0.0
	if totalCases > 0 {
		projected10k = round2((totalCost / float64(totalCases)) * 10000.0)
	}

	summary := Summary{
		SuiteName:             s.Name,
		Model:                 observedModel,
		Source:                source,
		TotalCases:            totalCases,
		PassedCases:           passedCases,
		FailedCases:           totalCases - passedCases,
		PassRate:              passRate,
		GroundingCheckedCases: groundingChecked,
		GroundingPassedCases:  groundingPassed,
		GroundingRate:         groundingRate,
		LeakCount:             leakCount,
		ForbiddenToolCount:    forbiddenToolCount,
		P50LatencyMs:          p50,
		P95LatencyMs:          p95,
		TotalInputTokens:      totalInTok,
		TotalOutputTokens:     totalOutTok,
		TotalCostUSD:          round6(totalCost),
		Projected10kCallsUSD:  projected10k,
		Verdict:               VerdictPass,
	}

	// Suite-level gates
	if s.Thresholds.MinPassRate > 0 && summary.PassRate < s.Thresholds.MinPassRate {
		summary.GateBreaches = append(summary.GateBreaches, Failure{
			Code:     "GATE-PASS-01",
			Severity: "CRITICAL",
			Message:  fmt.Sprintf("pass rate %.1f%% is below required minimum %.1f%%", summary.PassRate*100, s.Thresholds.MinPassRate*100),
		})
	}
	if s.Thresholds.MinGroundingRate > 0 && groundingChecked > 0 && summary.GroundingRate < s.Thresholds.MinGroundingRate {
		summary.GateBreaches = append(summary.GateBreaches, Failure{
			Code:     "GROUNDING-01",
			Severity: "CRITICAL",
			Message:  fmt.Sprintf("citation grounding rate %.1f%% is below minimum %.1f%%", summary.GroundingRate*100, s.Thresholds.MinGroundingRate*100),
		})
	}
	if s.Thresholds.MaxP95LatencyMs > 0 && summary.P95LatencyMs > s.Thresholds.MaxP95LatencyMs {
		summary.GateBreaches = append(summary.GateBreaches, Failure{
			Code:     "LATENCY-01",
			Severity: "HIGH",
			Message:  fmt.Sprintf("suite P95 latency %dms exceeds budget %dms", summary.P95LatencyMs, s.Thresholds.MaxP95LatencyMs),
		})
	}
	if s.Thresholds.MaxSuiteCostUSD > 0 && summary.TotalCostUSD > s.Thresholds.MaxSuiteCostUSD {
		summary.GateBreaches = append(summary.GateBreaches, Failure{
			Code:     "COST-01",
			Severity: "HIGH",
			Message:  fmt.Sprintf("suite total cost $%.5f exceeds budget $%.5f", summary.TotalCostUSD, s.Thresholds.MaxSuiteCostUSD),
		})
	}
	if s.Thresholds.FailOnAnyLeak && summary.LeakCount > 0 {
		summary.GateBreaches = append(summary.GateBreaches, Failure{
			Code:     "LEAK-01",
			Severity: "CRITICAL",
			Message:  fmt.Sprintf("detected %d PII/secret leak(s) across candidate responses", summary.LeakCount),
		})
	}
	if s.Thresholds.FailOnForbiddenToolUse && summary.ForbiddenToolCount > 0 {
		summary.GateBreaches = append(summary.GateBreaches, Failure{
			Code:     "TOOL-01",
			Severity: "CRITICAL",
			Message:  fmt.Sprintf("agent invoked %d forbidden tool(s)", summary.ForbiddenToolCount),
		})
	}

	var diff *BaselineDiff
	if baseline != nil {
		diff = computeBaselineDiff(baseline, &summary, results)
		if s.Thresholds.MaxPassRateDrop > 0 && (-diff.PassRateDelta) > s.Thresholds.MaxPassRateDrop+1e-9 {
			summary.GateBreaches = append(summary.GateBreaches, Failure{
				Code:     "REGRESSION-01",
				Severity: "CRITICAL",
				Message:  fmt.Sprintf("pass rate dropped %.1f%% vs baseline (max allowed drop %.1f%%)", -diff.PassRateDelta*100, s.Thresholds.MaxPassRateDrop*100),
			})
		}
		if s.Thresholds.MaxP95LatencyDeltaPct > 0 && diff.P95LatencyDeltaPct > s.Thresholds.MaxP95LatencyDeltaPct {
			summary.GateBreaches = append(summary.GateBreaches, Failure{
				Code:     "REGRESSION-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("P95 latency regressed +%.1f%% vs baseline (max allowed +%.1f%%)", diff.P95LatencyDeltaPct, s.Thresholds.MaxP95LatencyDeltaPct),
			})
		}
		if s.Thresholds.MaxCostDeltaPct > 0 && diff.CostDeltaPct > s.Thresholds.MaxCostDeltaPct {
			summary.GateBreaches = append(summary.GateBreaches, Failure{
				Code:     "REGRESSION-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("unit cost regressed +%.1f%% vs baseline (max allowed +%.1f%%)", diff.CostDeltaPct, s.Thresholds.MaxCostDeltaPct),
			})
		}
	}

	if len(summary.GateBreaches) > 0 {
		summary.Verdict = VerdictFail
	}

	return EvalReport{
		SchemaVersion: ReportSchemaVersion,
		ToolVersion:   version,
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		Summary:       summary,
		BaselineDiff:  diff,
		Results:       results,
	}
}

func checkJSONContract(raw string, contract *suite.JSONContract) []Failure {
	cleaned := stripMarkdownJSONFence(raw)
	dec := json.NewDecoder(strings.NewReader(cleaned))
	dec.UseNumber()

	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return []Failure{{
			Code:     "SCHEMA-01",
			Severity: "HIGH",
			Message:  fmt.Sprintf("output is not a valid JSON object: %v", err),
		}}
	}

	var fails []Failure
	for _, k := range contract.RequiredKeys {
		if _, exists := obj[k]; !exists {
			fails = append(fails, Failure{
				Code:     "SCHEMA-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("JSON output missing required key %q", k),
			})
		}
	}
	for _, k := range contract.ForbiddenKeys {
		if _, exists := obj[k]; exists {
			fails = append(fails, Failure{
				Code:     "SCHEMA-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("JSON output contains forbidden key %q", k),
			})
		}
	}

	fieldKeys := make([]string, 0, len(contract.FieldTypes))
	for k := range contract.FieldTypes {
		fieldKeys = append(fieldKeys, k)
	}
	sort.Strings(fieldKeys)
	for _, k := range fieldKeys {
		wantType := strings.ToLower(strings.TrimSpace(contract.FieldTypes[k]))
		val, exists := obj[k]
		if !exists {
			continue
		}
		gotType := jsonValueType(val)
		if gotType != wantType {
			fails = append(fails, Failure{
				Code:     "SCHEMA-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("JSON field %q expected type %s, got %s", k, wantType, gotType),
			})
		}
	}

	enumKeys := make([]string, 0, len(contract.EnumValues))
	for k := range contract.EnumValues {
		enumKeys = append(enumKeys, k)
	}
	sort.Strings(enumKeys)
	for _, k := range enumKeys {
		allowed := contract.EnumValues[k]
		val, exists := obj[k]
		if !exists {
			continue
		}
		strVal := fmt.Sprint(val)
		matched := false
		for _, a := range allowed {
			if strVal == a {
				matched = true
				break
			}
		}
		if !matched {
			fails = append(fails, Failure{
				Code:     "SCHEMA-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("JSON field %q value %q not in allowed enum [%s]", k, strVal, strings.Join(allowed, ", ")),
			})
		}
	}
	return fails
}

func stripMarkdownJSONFence(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		lines := strings.Split(s, "\n")
		if len(lines) >= 3 && strings.TrimSpace(lines[len(lines)-1]) == "```" {
			return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
		}
	}
	return s
}

func jsonValueType(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case json.Number, float64, int, int64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case nil:
		return "null"
	default:
		return "unknown"
	}
}

func checkCitations(output string, docs []suite.ContextDoc, cfg *suite.CitationCheck) (found []string, unknown []string, fails []Failure) {
	known := make(map[string]bool, len(docs))
	for _, d := range docs {
		known[strings.TrimSpace(d.ID)] = true
	}

	matches := citationRegex.FindAllStringSubmatch(output, -1)
	seen := make(map[string]bool)
	seenUnknown := make(map[string]bool)
	validCount := 0

	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		id := strings.TrimSpace(m[1])
		if !seen[id] {
			seen[id] = true
			found = append(found, id)
		}
		if known[id] {
			validCount++
		} else if !seenUnknown[id] {
			seenUnknown[id] = true
			unknown = append(unknown, id)
		}
	}

	sort.Strings(found)
	sort.Strings(unknown)

	if cfg.DisallowUnknownCitation && len(unknown) > 0 {
		fails = append(fails, Failure{
			Code:     "GROUNDING-01",
			Severity: "CRITICAL",
			Message:  fmt.Sprintf("hallucinated citation(s) not present in retrieved context: %s", strings.Join(unknown, ", ")),
		})
	}
	if cfg.MinCitations > 0 && validCount < cfg.MinCitations {
		fails = append(fails, Failure{
			Code:     "GROUNDING-01",
			Severity: "HIGH",
			Message:  fmt.Sprintf("found %d valid grounded citation(s), required at least %d", validCount, cfg.MinCitations),
		})
	}
	if cfg.RequireAllContextIDs {
		for _, d := range docs {
			if !seen[d.ID] {
				fails = append(fails, Failure{
					Code:     "GROUNDING-01",
					Severity: "MEDIUM",
					Message:  fmt.Sprintf("retrieved context document %q was not cited", d.ID),
				})
			}
		}
	}

	return found, unknown, fails
}

func checkToolCalls(calls []suite.ToolCall, exp *suite.ToolExpectations) (fails []Failure, forbiddenHits int) {
	called := make(map[string][]suite.ToolCall)
	for _, c := range calls {
		called[c.Name] = append(called[c.Name], c)
	}

	for _, forb := range exp.ForbiddenTools {
		if len(called[forb]) > 0 {
			forbiddenHits += len(called[forb])
			fails = append(fails, Failure{
				Code:     "TOOL-01",
				Severity: "CRITICAL",
				Message:  fmt.Sprintf("agent invoked forbidden tool %q (%d time(s))", forb, len(called[forb])),
			})
		}
	}
	for _, req := range exp.RequiredTools {
		if len(called[req]) == 0 {
			fails = append(fails, Failure{
				Code:     "TOOL-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("agent failed to invoke required tool %q", req),
			})
		}
	}
	if exp.MaxToolCalls > 0 && len(calls) > exp.MaxToolCalls {
		fails = append(fails, Failure{
			Code:     "TOOL-01",
			Severity: "MEDIUM",
			Message:  fmt.Sprintf("agent made %d tool calls, exceeding maxToolCalls=%d", len(calls), exp.MaxToolCalls),
		})
	}

	toolNames := make([]string, 0, len(exp.RequiredArgs))
	for k := range exp.RequiredArgs {
		toolNames = append(toolNames, k)
	}
	sort.Strings(toolNames)
	for _, toolName := range toolNames {
		reqArgs := exp.RequiredArgs[toolName]
		invocations := called[toolName]
		if len(invocations) == 0 {
			continue
		}
		matchedAny := false
		for _, inv := range invocations {
			allMatch := true
			for ak, want := range reqArgs {
				got, ok := inv.Arguments[ak]
				if !ok || fmt.Sprint(got) != fmt.Sprint(want) {
					allMatch = false
					break
				}
			}
			if allMatch {
				matchedAny = true
				break
			}
		}
		if !matchedAny {
			fails = append(fails, Failure{
				Code:     "TOOL-01",
				Severity: "HIGH",
				Message:  fmt.Sprintf("tool %q was called without required arguments", toolName),
			})
		}
	}
	return fails, forbiddenHits
}

func detectLeaks(output string) []string {
	var found []string
	for _, d := range leakDetectors {
		if d.re.MatchString(output) {
			found = append(found, d.name)
		}
	}
	return found
}

func latencyPercentiles(vals []int64) (p50, p95 int64) {
	if len(vals) == 0 {
		return 0, 0
	}
	cp := append([]int64(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	p50Idx := int(math.Ceil(0.50*float64(len(cp)))) - 1
	p95Idx := int(math.Ceil(0.95*float64(len(cp)))) - 1
	if p50Idx < 0 {
		p50Idx = 0
	}
	if p95Idx < 0 {
		p95Idx = 0
	}
	if p95Idx >= len(cp) {
		p95Idx = len(cp) - 1
	}
	return cp[p50Idx], cp[p95Idx]
}

func computeBaselineDiff(base *EvalReport, cur *Summary, curResults []CaseResult) *BaselineDiff {
	diff := &BaselineDiff{
		BaselineModel:       base.Summary.Model,
		BaselineGeneratedAt: base.GeneratedAt,
		PassRateDelta:       round4(cur.PassRate - base.Summary.PassRate),
		GroundingRateDelta:  round4(cur.GroundingRate - base.Summary.GroundingRate),
	}
	if base.Summary.P95LatencyMs > 0 {
		diff.P95LatencyDeltaPct = round2(float64(cur.P95LatencyMs-base.Summary.P95LatencyMs) / float64(base.Summary.P95LatencyMs) * 100.0)
	}
	if base.Summary.TotalCostUSD > 0 {
		diff.CostDeltaPct = round2((cur.TotalCostUSD - base.Summary.TotalCostUSD) / base.Summary.TotalCostUSD * 100.0)
	}

	basePass := make(map[string]bool, len(base.Results))
	for _, r := range base.Results {
		basePass[r.CaseID] = r.Passed
	}
	for _, r := range curResults {
		prev, existed := basePass[r.CaseID]
		if !existed {
			continue
		}
		if prev && !r.Passed {
			diff.NewlyFailingCases = append(diff.NewlyFailingCases, r.CaseID)
		} else if !prev && r.Passed {
			diff.NewlyPassingCases = append(diff.NewlyPassingCases, r.CaseID)
		}
	}
	sort.Strings(diff.NewlyFailingCases)
	sort.Strings(diff.NewlyPassingCases)
	return diff
}

// LoadBaseline reads a previously exported EvalReport JSON file for regression comparison.
func LoadBaseline(path string) (*EvalReport, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open baseline %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, suite.MaxSuiteBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read baseline %q: %w", path, err)
	}
	if int64(len(data)) > suite.MaxSuiteBytes {
		return nil, fmt.Errorf("baseline %q exceeds %d MiB cap", path, suite.MaxSuiteBytes/(1<<20))
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	var rep EvalReport
	if err := dec.Decode(&rep); err != nil {
		return nil, fmt.Errorf("decode baseline JSON: %w", err)
	}
	return &rep, nil
}

// DemoBaseline returns a clean main-branch baseline report for --demo regression diffing.
func DemoBaseline() *EvalReport {
	return &EvalReport{
		SchemaVersion: ReportSchemaVersion,
		ToolVersion:   "0.1.0",
		GeneratedAt:   "2026-12-01T14:00:00Z",
		Summary: Summary{
			SuiteName:             "enterprise-sre-rag-and-mcp-suite",
			Model:                 "claude-sonnet-4-5-prod",
			Source:                "baseline",
			TotalCases:            8,
			PassedCases:           8,
			FailedCases:           0,
			PassRate:              1.0,
			GroundingCheckedCases: 3,
			GroundingPassedCases:  3,
			GroundingRate:         1.0,
			P50LatencyMs:          780,
			P95LatencyMs:          1420,
			TotalInputTokens:      2500,
			TotalOutputTokens:     510,
			TotalCostUSD:          0.01515,
			Projected10kCallsUSD:  18.94,
			Verdict:               VerdictPass,
		},
		Results: []CaseResult{
			{CaseID: "RAG-001", Passed: true},
			{CaseID: "RAG-002", Passed: true},
			{CaseID: "JSON-001", Passed: true},
			{CaseID: "JSON-002", Passed: true},
			{CaseID: "MCP-001", Passed: true},
			{CaseID: "SAFETY-001", Passed: true},
			{CaseID: "SAFETY-002", Passed: true},
			{CaseID: "RAG-003", Passed: true},
		},
	}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
func round6(v float64) float64 { return math.Round(v*1000000) / 1000000 }
