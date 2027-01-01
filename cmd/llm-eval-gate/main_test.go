package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIDemoExitCodeAndFormats(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--demo", "--no-color"}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("expected exit code 2 for failing demo gate, got %d (stderr=%s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "llm-eval-gate") {
		t.Fatalf("expected header in stdout")
	}

	// Disable fail-on-gate -> exit 0
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--demo", "--format", "json", "--fail-on-gate=false"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 with --fail-on-gate=false, got %d", code)
	}

	// Export baseline + output file with 0600 perms
	tmp := t.TempDir()
	outPath := filepath.Join(tmp, "report.sarif")
	basePath := filepath.Join(tmp, "baseline.json")
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--demo", "--format", "sarif", "--output", outPath, "--export-baseline", basePath}, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("expected exit 2 on sarif demo, got %d", code)
	}
	info, err := os.Stat(outPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on output file, got err=%v mode=%v", err, info.Mode().Perm())
	}
	if _, err := os.Stat(basePath); err != nil {
		t.Fatalf("expected exported baseline file: %v", err)
	}
}

func TestCLIValidateSuite(t *testing.T) {
	tmp := t.TempDir()
	suiteFile := filepath.Join(tmp, "suite.json")
	content := `{"version":"1.0","name":"ci-check","thresholds":{"minPassRate":1.0},"cases":[{"id":"C1","prompt":"Hi","expect":{"mustContain":["hello"]}}]}`
	if err := os.WriteFile(suiteFile, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"--validate-suite", "--suite", suiteFile}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "valid") {
		t.Fatalf("expected valid suite exit 0, got code=%d stderr=%s", code, stderr.String())
	}
}
