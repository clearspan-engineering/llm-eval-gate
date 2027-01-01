package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/clearspan-engineering/llm-eval-gate/internal/evaluator"
	"github.com/clearspan-engineering/llm-eval-gate/internal/report"
	"github.com/clearspan-engineering/llm-eval-gate/internal/runner"
	"github.com/clearspan-engineering/llm-eval-gate/internal/suite"
)

var version = "v0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("llm-eval-gate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		demoMode         bool
		validateSuite    bool
		suitePath        string
		replayPath       string
		baselinePath     string
		exportBaseline   string
		provider         string
		endpoint         string
		model            string
		apiKeyEnv        string
		concurrency      int
		timeoutSec       int
		format           string
		outputPath       string
		noColor          bool
		failOnGate       bool
		minPassOverride  float64
		showVersion      bool
	)

	fs.BoolVar(&demoMode, "demo", false, "Run built-in enterprise RAG & MCP agent regression demo (zero network calls)")
	fs.BoolVar(&validateSuite, "validate-suite", false, "Strictly validate --suite JSON schema and regexes, then exit")
	fs.StringVar(&suitePath, "suite", "", "Path to golden evaluation suite JSON file")
	fs.StringVar(&replayPath, "replay", "", "Path to recorded candidate responses (JSONL or JSON array)")
	fs.StringVar(&baselinePath, "baseline", "", "Path to previous EvalReport JSON baseline for regression diffing")
	fs.StringVar(&exportBaseline, "export-baseline", "", "Write current EvalReport JSON as a baseline file (0600 perms)")
	fs.StringVar(&provider, "provider", "", "Live provider for execution: openai | anthropic | http")
	fs.StringVar(&endpoint, "endpoint", "", "Live provider API endpoint URL (https:// or localhost)")
	fs.StringVar(&model, "model", "", "Model identifier override for live execution")
	fs.StringVar(&apiKeyEnv, "api-key-env", "", "Environment variable name holding provider API key")
	fs.IntVar(&concurrency, "concurrency", 4, "Max concurrent requests in live provider mode (1-32)")
	fs.IntVar(&timeoutSec, "timeout", 30, "Per-request HTTP timeout in seconds")
	fs.StringVar(&format, "format", "terminal", "Output format: terminal | markdown | json | github | sarif")
	fs.StringVar(&outputPath, "output", "", "Write report to file path (0600 perms) instead of stdout")
	fs.BoolVar(&noColor, "no-color", false, "Disable ANSI color output")
	fs.BoolVar(&failOnGate, "fail-on-gate", true, "Exit with code 2 when CI evaluation gate verdict is FAIL")
	fs.Float64Var(&minPassOverride, "min-pass-rate", -1, "Override suite thresholds.minPassRate (0.0..1.0)")
	fs.BoolVar(&showVersion, "version", false, "Print version and exit")

	if err := fs.Parse(args); err != nil {
		return 1
	}

	if showVersion {
		fmt.Fprintf(stdout, "llm-eval-gate %s\n", version)
		return 0
	}

	if validateSuite {
		if strings.TrimSpace(suitePath) == "" {
			fmt.Fprintln(stderr, "error: --validate-suite requires --suite <path>")
			return 1
		}
		s, err := suite.LoadSuite(suitePath)
		if err != nil {
			fmt.Fprintf(stderr, "invalid suite: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Suite %q valid (%d cases, minPassRate=%.2f).\n", s.Name, len(s.Cases), s.Thresholds.MinPassRate)
		return 0
	}

	var (
		evalSuite *suite.EvalSuite
		responses map[string]suite.CandidateResponse
		baseline  *evaluator.EvalReport
		source    string
		err       error
	)

	switch {
	case demoMode:
		evalSuite = suite.DemoSuite()
		responses = runner.DemoCandidateResponses()
		baseline = evaluator.DemoBaseline()
		source = "demo"
	default:
		if strings.TrimSpace(suitePath) == "" {
			fmt.Fprintln(stderr, "error: specify --demo or --suite <path> (with --replay or --provider)")
			return 1
		}
		evalSuite, err = suite.LoadSuite(suitePath)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if baselinePath != "" {
			baseline, err = evaluator.LoadBaseline(baselinePath)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
		}
		if replayPath != "" {
			responses, err = runner.LoadReplayFile(replayPath)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			source = "replay"
		} else if provider != "" {
			ctx := context.Background()
			responses, err = runner.RunLive(ctx, evalSuite, runner.Options{
				Provider:    provider,
				Endpoint:    endpoint,
				Model:       model,
				APIKeyEnv:   apiKeyEnv,
				Concurrency: concurrency,
				Timeout:     time.Duration(timeoutSec) * time.Second,
			})
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			source = "live:" + strings.ToLower(strings.TrimSpace(provider))
		} else {
			fmt.Fprintln(stderr, "error: specify either --replay <file.jsonl> or --provider <openai|anthropic|http>")
			return 1
		}
	}

	if minPassOverride >= 0 {
		if minPassOverride > 1.0 {
			fmt.Fprintln(stderr, "error: --min-pass-rate must be between 0.0 and 1.0")
			return 1
		}
		evalSuite.Thresholds.MinPassRate = minPassOverride
	}

	rep := evaluator.Evaluate(evalSuite, responses, baseline, source, version)

	if exportBaseline != "" {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "error encoding baseline: %v\n", err)
			return 1
		}
		if err := os.WriteFile(exportBaseline, append(raw, '\n'), 0o600); err != nil {
			fmt.Fprintf(stderr, "error writing baseline %q: %v\n", exportBaseline, err)
			return 1
		}
	}

	out := stdout
	var outFile *os.File
	if outputPath != "" {
		outFile, err = os.OpenFile(outputPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			fmt.Fprintf(stderr, "error opening output %q: %v\n", outputPath, err)
			return 1
		}
		out = outFile
	}

	useColor := !noColor && outputPath == "" && os.Getenv("NO_COLOR") == "" && isTerminal(stdout)

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "terminal":
		report.RenderTerminal(out, rep, useColor)
	case "markdown", "md":
		report.RenderMarkdown(out, rep)
	case "json":
		if err := report.RenderJSON(out, rep); err != nil {
			fmt.Fprintf(stderr, "error rendering json: %v\n", err)
			if outFile != nil {
				_ = outFile.Close()
			}
			return 1
		}
	case "github":
		report.RenderGitHubAnnotations(out, rep)
	case "sarif":
		if err := report.RenderSARIF(out, rep); err != nil {
			fmt.Fprintf(stderr, "error rendering sarif: %v\n", err)
			if outFile != nil {
				_ = outFile.Close()
			}
			return 1
		}
	default:
		fmt.Fprintf(stderr, "error: unsupported --format %q (use terminal, markdown, json, github, or sarif)\n", format)
		if outFile != nil {
			_ = outFile.Close()
		}
		return 1
	}

	if outFile != nil {
		if err := outFile.Close(); err != nil {
			fmt.Fprintf(stderr, "error closing output %q: %v\n", outputPath, err)
			return 1
		}
	}

	if failOnGate && rep.Summary.Verdict == evaluator.VerdictFail {
		return 2
	}
	return 0
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}
