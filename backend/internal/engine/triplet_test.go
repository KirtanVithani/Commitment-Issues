package engine

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"CommitIssues/internal/ai"
	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/semantic"
)

func stubTripletSeams(
	t *testing.T,
	checkFn func(context.Context, ai.Config, *http.Client) error,
	resolveFn func(context.Context, ai.Config, ai.Resolver, semantic.DiffItem, promptcontext.PromptContextIR) (*ai.AIResolutionResponse, error),
) {
	t.Helper()
	origCheck := checkTripletProvider
	origResolve := resolveTripletCollision
	t.Cleanup(func() {
		checkTripletProvider = origCheck
		resolveTripletCollision = origResolve
	})
	if checkFn != nil {
		checkTripletProvider = checkFn
	}
	if resolveFn != nil {
		resolveTripletCollision = resolveFn
	}
}

func TestResolveFileTriplet_PropagatesParseError(t *testing.T) {
	cfg := DefaultConfig()
	_, err := ResolveFileTriplet(
		context.Background(),
		"notes.bin",
		"base",
		"ours content",
		"theirs content",
		cfg,
	)
	if err == nil {
		t.Fatal("expected parse error for unsupported binary extension, got nil (silently dropped theirs)")
	}
}

func TestResolveFileTriplet_ZeroCollisionsWithDifferencesRefusesToDropTheirs(t *testing.T) {
	cfg := DefaultConfig()
	base := "package demo\nfunc A() int { return 1 }\n"
	ours := "package demo\n// comment ours\nfunc A() int { return 1 }\n"
	theirs := "package demo\n// comment theirs\nfunc A() int { return 1 }\n"

	_, err := ResolveFileTriplet(context.Background(), "demo.go", base, ours, theirs, cfg)
	if err == nil {
		t.Fatal("expected error when ours != theirs and no AST collisions were found")
	}
}

func TestResolveFileTriplet_ZeroCollisionsIdenticalSidesSucceeds(t *testing.T) {
	cfg := DefaultConfig()
	same := "package demo\nfunc A() int { return 1 }\n"

	res, err := ResolveFileTriplet(context.Background(), "demo.go", same, same, same, cfg)
	if err != nil {
		t.Fatalf("unexpected error for identical sides: %v", err)
	}
	if res.Resolution != same {
		t.Fatalf("expected identical resolution %q, got %q", same, res.Resolution)
	}
}

func TestResolveFileTriplet_ChecksProviderBeforeCallingResolver(t *testing.T) {
	cfg := DefaultConfig()
	base := "package demo\n\nfunc Foo() int {\n\treturn 1\n}\n"
	ours := "package demo\n\nfunc Foo() int {\n\treturn 2\n}\n"
	theirs := "package demo\n\nfunc Foo() int {\n\treturn 3\n}\n"

	calledResolver := false
	stubTripletSeams(
		t,
		func(context.Context, ai.Config, *http.Client) error {
			return errors.New("provider unavailable")
		},
		func(context.Context, ai.Config, ai.Resolver, semantic.DiffItem, promptcontext.PromptContextIR) (*ai.AIResolutionResponse, error) {
			calledResolver = true
			return &ai.AIResolutionResponse{SuggestedCode: "func Foo() int { return 4 }"}, nil
		},
	)

	_, err := ResolveFileTriplet(context.Background(), "demo.go", base, ours, theirs, cfg)
	if err == nil {
		t.Fatal("expected provider check error, got nil")
	}
	if calledResolver {
		t.Fatal("expected resolveTripletCollision not to run when provider check fails")
	}
}

func TestResolveFileTriplet_MultiCollisionHappyPath(t *testing.T) {
	cfg := DefaultConfig()
	base := "package demo\n\nfunc First() int {\n\treturn 1\n}\n\nfunc Second() int {\n\treturn 10\n}\n"
	ours := "package demo\n\nfunc First() int {\n\treturn 2\n}\n\nfunc Second() int {\n\treturn 20\n}\n"
	theirs := "package demo\n\nfunc First() int {\n\treturn 3\n}\n\nfunc Second() int {\n\treturn 30\n}\n"

	stubTripletSeams(
		t,
		func(context.Context, ai.Config, *http.Client) error { return nil },
		func(_ context.Context, _ ai.Config, _ ai.Resolver, collision semantic.DiffItem, _ promptcontext.PromptContextIR) (*ai.AIResolutionResponse, error) {
			switch collision.Name {
			case "First":
				return &ai.AIResolutionResponse{SuggestedCode: "func First() int {\n\treturn 23\n}"}, nil
			case "Second":
				return &ai.AIResolutionResponse{SuggestedCode: "func Second() int {\n\treturn 230\n}"}, nil
			default:
				return nil, errors.New("unexpected collision: " + collision.Name)
			}
		},
	)

	res, err := ResolveFileTriplet(context.Background(), "demo.go", base, ours, theirs, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Collisions != 2 || res.Resolved != 2 {
		t.Fatalf("expected 2 resolved collisions, got collisions=%d resolved=%d", res.Collisions, res.Resolved)
	}
	if !strings.Contains(res.Resolution, "return 23") || !strings.Contains(res.Resolution, "return 230") {
		t.Fatalf("expected spliced multi-collision resolution, got:\n%s", res.Resolution)
	}
}
