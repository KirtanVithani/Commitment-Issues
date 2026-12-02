package patch

import (
	"strings"
	"testing"
)

func TestSpliceReplacementsAppliesEveryEdit(t *testing.T) {
	original := "def add(a, b):\n    return a\n\ndef greet():\n    return \"hi\"\n"

	out, err := SpliceReplacements(original, []ReplacementEdit{
		{Old: "def add(a, b):\n    return a", New: "def add(a, b):\n    return a + b", Line: 1},
		{Old: "def greet():\n    return \"hi\"", New: "def greet(name):\n    return \"hi \" + name", Line: 4},
	})
	if err != nil {
		t.Fatalf("SpliceReplacements() error = %v", err)
	}

	want := "def add(a, b):\n    return a + b\n\ndef greet(name):\n    return \"hi \" + name\n"
	if out != want {
		t.Fatalf("SpliceReplacements() = %q, want %q", out, want)
	}
}

func TestSpliceReplacementsDoesNotDropUneditedContent(t *testing.T) {
	original := "import os\n\ndef add(a, b):\n    return a\n\ndef greet():\n    return \"hi\"\n"
	out, err := SpliceReplacements(original, []ReplacementEdit{
		{Old: "def add(a, b):\n    return a", New: "def add(a, b):\n    return a + b", Line: 3},
	})
	if err != nil {
		t.Fatalf("SpliceReplacements() error = %v", err)
	}
	if !strings.Contains(out, "import os") || !strings.Contains(out, "def greet") {
		t.Fatalf("splice dropped unrelated content: %q", out)
	}
}

func TestSpliceReplacementsUsesLineHintForDuplicates(t *testing.T) {
	original := "def f():\n    return 1\n\ndef f():\n    return 2\n"
	out, err := SpliceReplacements(original, []ReplacementEdit{
		{Old: "def f():\n    return 2", New: "def f():\n    return 3", Line: 4},
	})
	if err != nil {
		t.Fatalf("SpliceReplacements() error = %v", err)
	}
	if strings.Contains(out, "return 2") || !strings.Contains(out, "return 3") {
		t.Fatalf("line hint ignored: %q", out)
	}
	if !strings.Contains(out, "return 1") {
		t.Fatalf("unrelated duplicate was modified: %q", out)
	}
}

func TestSpliceReplacementsDropsNestedEdit(t *testing.T) {
	original := "def outer():\n    x = 1\n    return x\n"
	out, err := SpliceReplacements(original, []ReplacementEdit{
		{Old: "def outer():\n    x = 1\n    return x", New: "def outer():\n    x = 2\n    return x", Line: 1},
		{Old: "x = 1", New: "x = 99", Line: 2},
	})
	if err != nil {
		t.Fatalf("SpliceReplacements() error = %v", err)
	}
	want := "def outer():\n    x = 2\n    return x\n"
	if out != want {
		t.Fatalf("SpliceReplacements() = %q, want %q", out, want)
	}
}

func TestSpliceReplacementsRejectsUnlocatableEdit(t *testing.T) {
	_, err := SpliceReplacements("def add(a, b):\n    return a\n", []ReplacementEdit{
		{Old: "def missing():", New: "def missing(): pass", Line: 1},
	})
	if err == nil {
		t.Fatal("expected an error for an unlocatable edit")
	}
}

func TestSpliceReplacementsHandlesCRLF(t *testing.T) {
	original := "def add(a, b):\r\n    return a\r\n"
	out, err := SpliceReplacements(original, []ReplacementEdit{
		{Old: "def add(a, b):\n    return a", New: "def add(a, b):\n    return a + b", Line: 1},
	})
	if err != nil {
		t.Fatalf("SpliceReplacements() error = %v", err)
	}
	if !strings.Contains(out, "return a + b") {
		t.Fatalf("CRLF replacement failed: %q", out)
	}
}
