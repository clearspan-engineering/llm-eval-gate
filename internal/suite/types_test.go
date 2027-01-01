package suite

import (
	"strings"
	"testing"
)

func TestParseSuiteValidAndUnknownFieldRejected(t *testing.T) {
	valid := `{
		"version": "1.0",
		"name": "test-suite",
		"thresholds": {"minPassRate": 0.9},
		"cases": [
			{"id": "C1", "prompt": "Hello", "expect": {"mustContain": ["hi"]}}
		]
	}`
	s, err := ParseSuite([]byte(valid))
	if err != nil {
		t.Fatalf("expected valid suite, got %v", err)
	}
	if s.Pricing.InputUSDPer1M == 0 {
		t.Fatalf("expected default pricing populated")
	}

	unknownField := `{
		"version": "1.0",
		"name": "bad-suite",
		"typoField": true,
		"thresholds": {"minPassRate": 0.9},
		"cases": [{"id": "C1", "prompt": "Hi", "expect": {}}]
	}`
	if _, err := ParseSuite([]byte(unknownField)); err == nil {
		t.Fatalf("expected error on unknown JSON field")
	}
}

func TestValidateSuiteCatchesErrors(t *testing.T) {
	dup := &EvalSuite{
		Name: "dup",
		Cases: []TestCase{
			{ID: "A1", Prompt: "x"},
			{ID: "A1", Prompt: "y"},
		},
	}
	if err := ValidateSuite(dup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate ID error, got %v", err)
	}

	badRegex := &EvalSuite{
		Name: "badre",
		Cases: []TestCase{
			{ID: "R1", Prompt: "x", Expect: Expectation{RegexMatch: []string{"[unclosed"}}},
		},
	}
	if err := ValidateSuite(badRegex); err == nil {
		t.Fatalf("expected invalid regex error")
	}

	badType := &EvalSuite{
		Name: "badtype",
		Cases: []TestCase{
			{ID: "T1", Prompt: "x", Expect: Expectation{JSONContract: &JSONContract{
				FieldTypes: map[string]string{"x": "float128"},
			}}},
		},
	}
	if err := ValidateSuite(badType); err == nil {
		t.Fatalf("expected unsupported field type error")
	}

	if err := ValidateSuite(DemoSuite()); err != nil {
		t.Fatalf("DemoSuite failed validation: %v", err)
	}
}
