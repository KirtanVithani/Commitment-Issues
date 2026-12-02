package eval

import (
	"context"
	"testing"
)

func TestNormalizeSource(t *testing.T) {
	input := "func Hello() string {\n\treturn \"hi\"  \r\n\n\n}\n"
	normalized := NormalizeSource(input)
	expected := "func Hello() string {\n\treturn \"hi\"\n\n}"
	if normalized != expected {
		t.Fatalf("NormalizeSource mismatch:\ngot:\n%q\nwant:\n%q", normalized, expected)
	}
}

func TestCountDiffLines(t *testing.T) {
	a := "func A() {}\nfunc B() {}"
	b := "func A() {}\nfunc C() {}"
	diff := CountDiffLines(a, b)
	if diff != 1 {
		t.Fatalf("CountDiffLines expected 1 diff line, got %d", diff)
	}
}

func TestRunReplayBenchmark(t *testing.T) {
	cases := []ReplayCase{
		{
			Repo:        "golang/go",
			CommitSHA:   "abc1234",
			File:        "src/net/http/server.go",
			Language:    "go",
			BaseContent: "func Serve() {}",
			OursContent: "func Serve() { start() }",
			TheirsContent: "func Serve() { log() }",
			HumanResult: "func Serve() { start(); log() }",
		},
	}

	results := RunReplayBenchmark(context.Background(), cases)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Case.File != "src/net/http/server.go" {
		t.Errorf("expected case file src/net/http/server.go, got %s", results[0].Case.File)
	}
	if !results[0].MarkerFree {
		t.Errorf("expected MarkerFree to be true")
	}
}
