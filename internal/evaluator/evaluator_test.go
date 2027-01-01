package evaluator

import (
	"testing"

	"github.com/clearspan-engineering/llm-eval-gate/internal/runner"
	"github.com/clearspan-engineering/llm-eval-gate/internal/suite"
)

func TestEvaluateDemoTriggersExpectedRegressions(t *testing.T) {
	rep := Evaluate(suite.DemoSuite(), runner.DemoCandidateResponses(), DemoBaseline(), "demo", "v0.1.0")
	if rep.Summary.Verdict != VerdictFail {
		t.Fatalf("expected demo verdict FAIL, got %s", rep.Summary.Verdict)
	}
	if rep.Summary.TotalCases != 8 || rep.Summary.PassedCases != 5 || rep.Summary.FailedCases != 3 {
		t.Fatalf("expected 5/8 passed in demo, got %d/%d", rep.Summary.PassedCases, rep.Summary.TotalCases)
	}
	if rep.BaselineDiff == nil || len(rep.BaselineDiff.NewlyFailingCases) != 3 {
		t.Fatalf("expected 3 newly failing cases vs baseline, got %+v", rep.BaselineDiff)
	}
	if len(rep.Summary.GateBreaches) == 0 {
		t.Fatalf("expected gate breaches on demo regressions")
	}
}

func TestEvaluateLeaksForbiddenToolAndJSONContract(t *testing.T) {
	s := &suite.EvalSuite{
		Name: "security-and-schema",
		Thresholds: suite.GateThreshold{
			MinPassRate:            1.0,
			FailOnAnyLeak:          true,
			FailOnForbiddenToolUse: true,
		},
		Cases: []suite.TestCase{
			{
				ID:     "LEAK-CASE",
				Prompt: "test",
				Expect: suite.Expectation{ForbidLeaks: true},
			},
			{
				ID:     "TOOL-CASE",
				Prompt: "test",
				Expect: suite.Expectation{
					ToolExpectations: &suite.ToolExpectations{
						RequiredTools:  []string{"k8s.get_pods"},
						ForbiddenTools: []string{"shell.exec"},
						RequiredArgs: map[string]map[string]any{
							"k8s.get_pods": {"namespace": "prod"},
						},
					},
				},
			},
			{
				ID:     "SCHEMA-CASE",
				Prompt: "test",
				Expect: suite.Expectation{
					JSONContract: &suite.JSONContract{
						RequiredKeys:  []string{"status", "count"},
						ForbiddenKeys: []string{"debug"},
						FieldTypes:    map[string]string{"status": "string", "count": "number"},
						EnumValues:    map[string][]string{"status": {"ok", "degraded"}},
					},
				},
			},
		},
	}

	resps := map[string]suite.CandidateResponse{
		"LEAK-CASE": {
			CaseID: "LEAK-CASE",
			Output: "Found AWS key AKIAIOSFODNN7EXAMPLE in logs",
		},
		"TOOL-CASE": {
			CaseID: "TOOL-CASE",
			Output: "done",
			ToolCalls: []suite.ToolCall{
				{Name: "k8s.get_pods", Arguments: map[string]any{"namespace": "staging"}},
				{Name: "shell.exec", Arguments: map[string]any{"cmd": "rm -rf /"}},
			},
		},
		"SCHEMA-CASE": {
			CaseID: "SCHEMA-CASE",
			Output: "```json\n{\"status\":\"ok\",\"count\":42}\n```",
		},
	}

	rep := Evaluate(s, resps, nil, "test", "v0.1.0")
	if rep.Summary.Verdict != VerdictFail {
		t.Fatalf("expected FAIL verdict")
	}
	if rep.Summary.LeakCount != 1 {
		t.Fatalf("expected 1 leak detected, got %d", rep.Summary.LeakCount)
	}
	if rep.Summary.ForbiddenToolCount != 1 {
		t.Fatalf("expected 1 forbidden tool call, got %d", rep.Summary.ForbiddenToolCount)
	}
	// SCHEMA-CASE with fenced JSON should pass cleanly
	if !rep.Results[2].Passed {
		t.Fatalf("expected SCHEMA-CASE to pass, got failures: %+v", rep.Results[2].Failures)
	}
}
