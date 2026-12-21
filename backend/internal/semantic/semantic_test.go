package semantic

import (
	"context"
	"testing"

	parser "CommitIssues/internal/parser"

	sitter "github.com/smacker/go-tree-sitter"
	py "github.com/smacker/go-tree-sitter/python"
)

// ─── Helpers ──────────────────────────────────────────────────────────────────

func nodeIDs(scope ConflictScope) map[string]bool {
	ids := make(map[string]bool, len(scope.Nodes))
	for _, n := range scope.Nodes {
		ids[n.ID] = true
	}
	return ids
}

func edgeIDs(scope ConflictScope) map[string]bool {
	ids := make(map[string]bool, len(scope.Edges))
	for _, e := range scope.Edges {
		ids[e.ID] = true
	}
	return ids
}

func fn(name string, line int, content string, calls ...string) parser.CodeElement {
	return parser.CodeElement{Kind: "Function", Name: name, Line: line, Content: content, Calls: calls}
}

func variable(name string, line int, content string) parser.CodeElement {
	return parser.CodeElement{Kind: "Variable", Name: name, Line: line, Content: content}
}

func collision(name string) DiffItem {
	return DiffItem{Type: "COLLISION", Kind: "Function", Name: name}
}

// ─── SideStatus ───────────────────────────────────────────────────────────────

func TestSideStatus_Added(t *testing.T) {
	base := parser.CodeElement{}
	side := fn("login", 1, "function login(){}")
	if got := SideStatus(base, side, false, true); got != "ADDED" {
		t.Errorf("expected ADDED, got %q", got)
	}
}

func TestSideStatus_Deleted(t *testing.T) {
	base := fn("login", 1, "function login(){}")
	side := parser.CodeElement{}
	if got := SideStatus(base, side, true, false); got != "DELETED" {
		t.Errorf("expected DELETED, got %q", got)
	}
}

// ─── Signature-change collisions ─────────────────────────────────────────────

func TestGenerateSmartDiff_SignatureChangedOnBothSides(t *testing.T) {
	// Base: func Process(x int). Ours changes the signature one way; theirs
	// another. This must produce ONE structural collision — not a false
	// "base deleted + two independent adds" pair.
	baseFn := parser.CodeElement{Kind: "Function", Name: "Process", Line: 1, Content: "func Process(x int) int { return x }", Signature: "(x int)"}
	ourFn := parser.CodeElement{Kind: "Function", Name: "Process", Line: 1, Content: "func Process(x int, y int) int { return x + y }", Signature: "(x int, y int)"}
	theirFn := parser.CodeElement{Kind: "Function", Name: "Process", Line: 1, Content: "func Process(x int, timeout time.Duration) int { return x }", Signature: "(x int, timeout time.Duration)"}

	base := parser.ASTContext{Functions: []parser.CodeElement{baseFn}}
	ours := parser.ASTContext{Functions: []parser.CodeElement{ourFn}}
	theirs := parser.ASTContext{Functions: []parser.CodeElement{theirFn}}

	result := GenerateSmartDiff(context.Background(), base, ours, theirs)

	if len(result.Collisions) != 1 {
		t.Fatalf("expected 1 collision for divergent signature edits, got %d (our=%d their=%d)", len(result.Collisions), len(result.OurChanges), len(result.TheirChanges))
	}
	c := result.Collisions[0]
	if c.Name != "Process" || c.Kind != "Function" {
		t.Errorf("unexpected collision identity: %+v", c)
	}
	if c.OurContent != ourFn.Content || c.TheirContent != theirFn.Content {
		t.Errorf("collision should carry both divergent bodies: %+v", c)
	}
	if len(result.OurChanges) != 0 || len(result.TheirChanges) != 0 {
		t.Errorf("signatures changed on both sides must not ALSO be reported as independent add/delete pairs: ours=%d theirs=%d", len(result.OurChanges), len(result.TheirChanges))
	}
}

func TestGenerateSmartDiff_SignatureChangedOnOneSideOnly(t *testing.T) {
	// Only ours changed the signature; theirs is identical to base.
	// Declaration-level reconciliation requires BOTH sides to diverge, so a
	// one-sided signature edit still renders through the identity pass as a
	// delete (base identity) + add (new identity) pair on ours.
	baseFn := parser.CodeElement{Kind: "Function", Name: "Calc", Line: 1, Content: "func Calc() int", Signature: "()"}
	ourFn := parser.CodeElement{Kind: "Function", Name: "Calc", Line: 1, Content: "func Calc(mult int) int", Signature: "(mult int)"}

	result := GenerateSmartDiff(context.Background(),
		parser.ASTContext{Functions: []parser.CodeElement{baseFn}},
		parser.ASTContext{Functions: []parser.CodeElement{ourFn}},
		parser.ASTContext{Functions: []parser.CodeElement{baseFn}})

	if len(result.Collisions) != 0 {
		t.Fatalf("one-sided signature edit must not collide; got %d", len(result.Collisions))
	}
	if len(result.OurChanges) != 2 {
		t.Fatalf("expected delete+add pair for one-sided signature edit, got %+v", result.OurChanges)
	}
	if result.OurChanges[0].Type != "DELETED" || result.OurChanges[1].Type != "ADDED" {
		t.Errorf("expected DELETED then ADDED, got %+v", result.OurChanges)
	}
}

func TestSideStatus_Updated(t *testing.T) {
	base := fn("login", 1, "function login(){ return 1 }")
	side := fn("login", 1, "function login(){ return 2 }")
	if got := SideStatus(base, side, true, true); got != "UPDATED" {
		t.Errorf("expected UPDATED, got %q", got)
	}
}

func TestSideStatus_Unchanged(t *testing.T) {
	base := fn("login", 1, "function login(){}")
	side := fn("login", 1, "function login(){}")
	if got := SideStatus(base, side, true, true); got != "" {
		t.Errorf("expected empty (unchanged), got %q", got)
	}
}

func TestSideStatus_NotInBaseNotInSide(t *testing.T) {
	// Neither side has it — should produce no status.
	if got := SideStatus(parser.CodeElement{}, parser.CodeElement{}, false, false); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}

// ─── BuildDiffItem ────────────────────────────────────────────────────────────

func TestBuildDiffItem_Deleted(t *testing.T) {
	base := fn("logout", 5, "function logout(){}")
	item := BuildDiffItem("DELETED", base, parser.CodeElement{}, true)
	if item.Type != "DELETED" {
		t.Errorf("expected type DELETED, got %q", item.Type)
	}
	if item.Name != "logout" {
		t.Errorf("expected name logout, got %q", item.Name)
	}
	if item.BaseContent != base.Content {
		t.Errorf("expected BaseContent to be set for DELETED")
	}
	if item.OurContent != "" || item.TheirContent != "" {
		t.Errorf("DELETED item should not have Our/TheirContent")
	}
}

func TestBuildDiffItem_AddedOurs(t *testing.T) {
	side := fn("register", 10, "function register(){}")
	item := BuildDiffItem("ADDED", parser.CodeElement{}, side, true)
	if item.OurContent != side.Content {
		t.Errorf("expected OurContent to be set for ADDED ours")
	}
	if item.TheirContent != "" {
		t.Errorf("TheirContent should be empty for ours=true")
	}
}

func TestBuildDiffItem_AddedTheirs(t *testing.T) {
	side := fn("register", 10, "function register(){}")
	item := BuildDiffItem("ADDED", parser.CodeElement{}, side, false)
	if item.TheirContent != side.Content {
		t.Errorf("expected TheirContent to be set for ADDED theirs")
	}
	if item.OurContent != "" {
		t.Errorf("OurContent should be empty for ours=false")
	}
}

func TestBuildDiffItem_Updated(t *testing.T) {
	base := fn("validate", 3, "old")
	side := fn("validate", 3, "new")
	item := BuildDiffItem("UPDATED", base, side, true)
	if item.BaseContent != "old" {
		t.Errorf("expected BaseContent for UPDATED, got %q", item.BaseContent)
	}
	if item.OurContent != "new" {
		t.Errorf("expected OurContent for UPDATED ours, got %q", item.OurContent)
	}
}

// ─── GenerateSmartDiff ────────────────────────────────────────────────────────

func TestGenerateSmartDiff_Collision(t *testing.T) {
	base := parser.ASTContext{Functions: []parser.CodeElement{fn("auth", 1, "base")}}
	ours := parser.ASTContext{Functions: []parser.CodeElement{fn("auth", 1, "ours")}}
	theirs := parser.ASTContext{Functions: []parser.CodeElement{fn("auth", 1, "theirs")}}

	result := GenerateSmartDiff(context.Background(), base, ours, theirs)

	if len(result.Collisions) != 1 {
		t.Fatalf("expected 1 collision, got %d", len(result.Collisions))
	}
	if result.Collisions[0].Name != "auth" {
		t.Errorf("expected collision on 'auth', got %q", result.Collisions[0].Name)
	}
	if result.Collisions[0].BaseContent != "base" {
		t.Errorf("expected BaseContent='base'")
	}
	if result.Collisions[0].OurContent != "ours" {
		t.Errorf("expected OurContent='ours'")
	}
	if result.Collisions[0].TheirContent != "theirs" {
		t.Errorf("expected TheirContent='theirs'")
	}
	if len(result.OurChanges) != 0 || len(result.TheirChanges) != 0 {
		t.Errorf("collision should not also appear in OurChanges/TheirChanges")
	}
}

func TestGenerateSmartDiff_NoCollision_SameContent(t *testing.T) {
	// Both sides made the same change — not a collision.
	base := parser.ASTContext{Functions: []parser.CodeElement{fn("auth", 1, "old")}}
	ours := parser.ASTContext{Functions: []parser.CodeElement{fn("auth", 1, "new")}}
	theirs := parser.ASTContext{Functions: []parser.CodeElement{fn("auth", 1, "new")}}

	result := GenerateSmartDiff(context.Background(), base, ours, theirs)

	if len(result.Collisions) != 0 {
		t.Errorf("identical changes on both sides should not produce a collision")
	}
}

func TestGenerateSmartDiff_OurAdded(t *testing.T) {
	base := parser.ASTContext{}
	ours := parser.ASTContext{Functions: []parser.CodeElement{fn("newFunc", 5, "code")}}
	theirs := parser.ASTContext{}

	result := GenerateSmartDiff(context.Background(), base, ours, theirs)

	if len(result.OurChanges) != 1 {
		t.Fatalf("expected 1 OurChange, got %d", len(result.OurChanges))
	}
	if result.OurChanges[0].Type != "ADDED" {
		t.Errorf("expected ADDED, got %q", result.OurChanges[0].Type)
	}
	if len(result.Collisions) != 0 || len(result.TheirChanges) != 0 {
		t.Errorf("unexpected collisions or their changes")
	}
}

func TestGenerateSmartDiff_TheirDeleted(t *testing.T) {
	base := parser.ASTContext{Functions: []parser.CodeElement{fn("oldFunc", 2, "code")}}
	ours := parser.ASTContext{Functions: []parser.CodeElement{fn("oldFunc", 2, "code")}}
	theirs := parser.ASTContext{}

	result := GenerateSmartDiff(context.Background(), base, ours, theirs)

	if len(result.TheirChanges) != 1 {
		t.Fatalf("expected 1 TheirChange, got %d", len(result.TheirChanges))
	}
	if result.TheirChanges[0].Type != "DELETED" {
		t.Errorf("expected DELETED, got %q", result.TheirChanges[0].Type)
	}
}

func TestGenerateSmartDiff_EmptyEverything(t *testing.T) {
	result := GenerateSmartDiff(context.Background(), parser.ASTContext{}, parser.ASTContext{}, parser.ASTContext{})
	if len(result.Collisions) != 0 || len(result.OurChanges) != 0 || len(result.TheirChanges) != 0 {
		t.Errorf("all-empty diff should produce no results")
	}
}

func TestGenerateSmartDiff_CollisionsSortedByName(t *testing.T) {
	base := parser.ASTContext{Functions: []parser.CodeElement{
		fn("zebra", 1, "b"), fn("alpha", 2, "b"),
	}}
	ours := parser.ASTContext{Functions: []parser.CodeElement{
		fn("zebra", 1, "o"), fn("alpha", 2, "o"),
	}}
	theirs := parser.ASTContext{Functions: []parser.CodeElement{
		fn("zebra", 1, "t"), fn("alpha", 2, "t"),
	}}

	result := GenerateSmartDiff(context.Background(), base, ours, theirs)

	if len(result.Collisions) != 2 {
		t.Fatalf("expected 2 collisions, got %d", len(result.Collisions))
	}
	if result.Collisions[0].Name != "alpha" || result.Collisions[1].Name != "zebra" {
		t.Errorf("collisions not sorted by name: got %q, %q",
			result.Collisions[0].Name, result.Collisions[1].Name)
	}
}

func TestGenerateSmartDiff_OurChangesSortedByIdentity(t *testing.T) {
	base := parser.ASTContext{Functions: []parser.CodeElement{fn("existing", 10, "old")}}
	ours := parser.ASTContext{Functions: []parser.CodeElement{
		fn("newFunc", 1, "new"),
		fn("existing", 10, "upd"),
	}}
	theirs := parser.ASTContext{Functions: []parser.CodeElement{fn("existing", 10, "old")}}

	result := GenerateSmartDiff(context.Background(), base, ours, theirs)

	if len(result.OurChanges) != 2 {
		t.Fatalf("expected 2 OurChanges, got %d", len(result.OurChanges))
	}
	// Canonical order is identity -> file -> kind -> name -> line -> type, so
	// "Function:existing" sorts before "Function:newFunc".
	if result.OurChanges[0].Name != "existing" || result.OurChanges[0].Type != "UPDATED" {
		t.Errorf("expected existing/UPDATED first, got %s/%s", result.OurChanges[0].Name, result.OurChanges[0].Type)
	}
	if result.OurChanges[1].Name != "newFunc" || result.OurChanges[1].Type != "ADDED" {
		t.Errorf("expected newFunc/ADDED second, got %s/%s", result.OurChanges[1].Name, result.OurChanges[1].Type)
	}
}

func TestGetLanguageForFile_UsesCorrectGrammarByExtension(t *testing.T) {
	tests := []string{"sample.py", "main.go", "component.tsx", "app.ts", "index.js", "server.java", "service.cs", "route.php", "model.rb", "main.rs"}
	for _, name := range tests {
		if parser.GetLanguageForFile(name) == nil {
			t.Fatalf("expected language for %s to resolve to a tree-sitter grammar", name)
		}
	}
}

func TestExtractData_PythonFunctionDefinitions(t *testing.T) {
	code := []byte(`def apply_promotional_discounts(order, coupon_code=None):
    if not coupon_code:
        return 0

    return order.total_discount

class OrderProcessingEngine:
    def trigger_payment_capture(self, token):
        return token
`)

	p := sitter.NewParser()
	p.SetLanguage(py.GetLanguage())
	tree, err := p.ParseCtx(context.Background(), nil, code)
	if err != nil {
		t.Fatalf("python parse failed: %v", err)
	}
	if tree == nil {
		t.Fatal("python parse returned nil tree")
	}

	ctx := parser.ASTContext{}
	parser.ExtractData(tree.RootNode(), code, &ctx)

	if len(ctx.Functions) < 2 {
		t.Fatalf("expected Python function definitions to be extracted, got %d functions: %#v", len(ctx.Functions), ctx.Functions)
	}
	if got := ctx.Functions[0].Name; got != "apply_promotional_discounts" && got != "trigger_payment_capture" {
		t.Fatalf("unexpected first function name %q", got)
	}
}

// ─── BuildSemanticGraph ───────────────────────────────────────────────────────

func TestBuildSemanticGraph_Empty(t *testing.T) {
	g := BuildSemanticGraph(parser.ASTContext{})
	if len(g.Nodes) != 0 || len(g.Edges) != 0 {
		t.Errorf("empty context should produce empty graph")
	}
}

func TestBuildSemanticGraph_FunctionsAndVariables(t *testing.T) {
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{fn("login", 1, "code")},
		Variables: []parser.CodeElement{variable("token", 5, "var token")},
	}
	g := BuildSemanticGraph(ctx)

	if len(g.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(g.Nodes))
	}
}

func TestBuildSemanticGraph_CallsEdge(t *testing.T) {
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("login", 1, "code", "validateUser"),
			fn("validateUser", 5, "code"),
		},
	}
	g := BuildSemanticGraph(ctx)

	if len(g.Edges) != 1 {
		t.Fatalf("expected 1 CALLS edge, got %d", len(g.Edges))
	}
	if g.Edges[0].Type != "CALLS" {
		t.Errorf("expected edge type CALLS, got %q", g.Edges[0].Type)
	}
}

func TestBuildSemanticGraph_MethodsGetCallsEdges(t *testing.T) {
	// Object-oriented code: methods and constructors must participate in the
	// call graph, not just plain functions.
	method := parser.CodeElement{Kind: "Method", Name: "charge", Scope: "Engine", Line: 1, Content: "func (e Engine) charge()", Calls: []string{"validate"}}
	ctor := parser.CodeElement{Kind: "Constructor", Name: "NewEngine", Scope: "Engine", Line: 5, Content: "func NewEngine()", Calls: []string{"charge"}}
	callee := parser.CodeElement{Kind: "Function", Name: "validate", Line: 10, Content: "func validate()"}

	g := BuildSemanticGraph(parser.ASTContext{Functions: []parser.CodeElement{method, ctor, callee}})

	if len(g.Edges) != 2 {
		t.Fatalf("expected 2 CALLS edges (method->fn, ctor->method), got %d: %+v", len(g.Edges), g.Edges)
	}
}

func TestBuildSemanticGraph_CallToUnknownFunctionIgnored(t *testing.T) {
	// login calls "externalLib" which isn't in the AST — no edge should appear.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("login", 1, "code", "externalLib"),
		},
	}
	g := BuildSemanticGraph(ctx)

	if len(g.Edges) != 0 {
		t.Errorf("call to unknown function should not create an edge")
	}
}

func TestBuildSemanticGraph_NoDuplicateEdges(t *testing.T) {
	// login lists validateUser twice in Calls — should still produce 1 edge.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("login", 1, "code", "validateUser", "validateUser"),
			fn("validateUser", 5, "code"),
		},
	}
	g := BuildSemanticGraph(ctx)

	if len(g.Edges) != 1 {
		t.Errorf("duplicate call entries should produce exactly 1 edge, got %d", len(g.Edges))
	}
}

func TestBuildSemanticGraph_NodeIDs(t *testing.T) {
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{fn("My Func", 1, "code")},
	}
	g := BuildSemanticGraph(ctx)

	// Spaces in names should be sanitized in the ID.
	id := g.Nodes[0].ID
	for _, ch := range []string{" "} {
		for _, r := range id {
			if string(r) == ch {
				t.Errorf("node ID %q contains unsanitized character %q", id, ch)
			}
		}
	}
}

// ─── MergeSemanticGraphs ──────────────────────────────────────────────────────

func TestMergeSemanticGraphs_Empty(t *testing.T) {
	merged := MergeSemanticGraphs()
	if len(merged.Nodes) != 0 || len(merged.Edges) != 0 {
		t.Errorf("merging nothing should return empty graph")
	}
}

func TestMergeSemanticGraphs_DeduplicatesNodes(t *testing.T) {
	ctx := parser.ASTContext{Functions: []parser.CodeElement{fn("shared", 1, "code")}}
	g1 := BuildSemanticGraph(ctx)
	g2 := BuildSemanticGraph(ctx)

	merged := MergeSemanticGraphs(g1, g2)
	if len(merged.Nodes) != 1 {
		t.Errorf("same node from two graphs should be deduplicated; got %d nodes", len(merged.Nodes))
	}
}

func TestMergeSemanticGraphs_DeduplicatesEdges(t *testing.T) {
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("a", 1, "code", "b"),
			fn("b", 2, "code"),
		},
	}
	g1 := BuildSemanticGraph(ctx)
	g2 := BuildSemanticGraph(ctx)

	merged := MergeSemanticGraphs(g1, g2)
	if len(merged.Edges) != 1 {
		t.Errorf("same edge from two graphs should be deduplicated; got %d edges", len(merged.Edges))
	}
}

func TestMergeSemanticGraphs_UniquesFromBothSides(t *testing.T) {
	g1 := BuildSemanticGraph(parser.ASTContext{
		Functions: []parser.CodeElement{fn("funcA", 1, "code")},
	})
	g2 := BuildSemanticGraph(parser.ASTContext{
		Functions: []parser.CodeElement{fn("funcB", 2, "code")},
	})

	merged := MergeSemanticGraphs(g1, g2)
	if len(merged.Nodes) != 2 {
		t.Errorf("expected 2 unique nodes, got %d", len(merged.Nodes))
	}
}

// ─── ComputeConflictScope ─────────────────────────────────────────────────────

func TestComputeConflictScope_EmptyGraph(t *testing.T) {
	scope := ComputeConflictScope(SemanticGraph{}, []DiffItem{collision("auth")})
	if len(scope.Nodes) != 0 || len(scope.Edges) != 0 {
		t.Errorf("empty graph should produce empty scope")
	}
}

func TestComputeConflictScope_NoCollisions(t *testing.T) {
	ctx := parser.ASTContext{Functions: []parser.CodeElement{fn("login", 1, "code")}}
	g := BuildSemanticGraph(ctx)

	scope := ComputeConflictScope(g, []DiffItem{})
	if len(scope.Nodes) != 0 {
		t.Errorf("no collisions should produce empty scope")
	}
}

func TestComputeConflictScope_CollisionRootIncluded(t *testing.T) {
	ctx := parser.ASTContext{Functions: []parser.CodeElement{fn("auth", 1, "code")}}
	g := BuildSemanticGraph(ctx)

	scope := ComputeConflictScope(g, []DiffItem{collision("auth")})

	ids := nodeIDs(scope)
	authID := semanticNodeID("Function", "auth")
	if !ids[authID] {
		t.Errorf("collision root 'auth' should be in scope")
	}
}

func TestComputeConflictScope_FollowsOutgoingEdge(t *testing.T) {
	// auth → validateUser: scope from auth should include validateUser.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("auth", 1, "code", "validateUser"),
			fn("validateUser", 5, "code"),
			fn("unrelated", 10, "code"),
		},
	}
	g := BuildSemanticGraph(ctx)
	scope := ComputeConflictScope(g, []DiffItem{collision("auth")})

	ids := nodeIDs(scope)
	if !ids[semanticNodeID("Function", "auth")] {
		t.Errorf("auth should be in scope")
	}
	if !ids[semanticNodeID("Function", "validateUser")] {
		t.Errorf("validateUser (callee of auth) should be in scope")
	}
	if ids[semanticNodeID("Function", "unrelated")] {
		t.Errorf("unrelated should NOT be in scope")
	}
}

func TestComputeConflictScope_FollowsIncomingEdge(t *testing.T) {
	// login → auth: collision on auth should pull in login (its caller).
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("login", 1, "code", "auth"),
			fn("auth", 5, "code"),
			fn("unrelated", 10, "code"),
		},
	}
	g := BuildSemanticGraph(ctx)
	scope := ComputeConflictScope(g, []DiffItem{collision("auth")})

	ids := nodeIDs(scope)
	if !ids[semanticNodeID("Function", "login")] {
		t.Errorf("login (caller of auth) should be in scope via incoming edge")
	}
	if ids[semanticNodeID("Function", "unrelated")] {
		t.Errorf("unrelated should NOT be in scope")
	}
}

func TestComputeConflictScope_TransitiveDependencies(t *testing.T) {
	// auth → validateUser → hashPassword: all three should be in scope.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("auth", 1, "code", "validateUser"),
			fn("validateUser", 5, "code", "hashPassword"),
			fn("hashPassword", 10, "code"),
			fn("unrelated", 20, "code"),
		},
	}
	g := BuildSemanticGraph(ctx)
	scope := ComputeConflictScope(g, []DiffItem{collision("auth")})

	ids := nodeIDs(scope)
	for _, name := range []string{"auth", "validateUser", "hashPassword"} {
		if !ids[semanticNodeID("Function", name)] {
			t.Errorf("%q should be in transitive scope", name)
		}
	}
	if ids[semanticNodeID("Function", "unrelated")] {
		t.Errorf("unrelated should NOT be in transitive scope")
	}
}

func TestComputeConflictScope_EdgesIncluded(t *testing.T) {
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("auth", 1, "code", "validateUser"),
			fn("validateUser", 5, "code"),
		},
	}
	g := BuildSemanticGraph(ctx)
	scope := ComputeConflictScope(g, []DiffItem{collision("auth")})

	if len(scope.Edges) != 1 {
		t.Errorf("expected 1 edge in scope, got %d", len(scope.Edges))
	}
	eids := edgeIDs(scope)
	expectedEdge := semanticNodeID("Function", "auth") + "__CALLS__" + semanticNodeID("Function", "validateUser")
	if !eids[expectedEdge] {
		t.Errorf("CALLS edge auth→validateUser should be in scope")
	}
}

func TestComputeConflictScope_MultipleCollisionRoots(t *testing.T) {
	// Two independent collision roots — scope should include both.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("authA", 1, "code", "helper"),
			fn("authB", 5, "code"),
			fn("helper", 10, "code"),
		},
	}
	g := BuildSemanticGraph(ctx)
	scope := ComputeConflictScope(g, []DiffItem{collision("authA"), collision("authB")})

	ids := nodeIDs(scope)
	for _, name := range []string{"authA", "authB", "helper"} {
		if !ids[semanticNodeID("Function", name)] {
			t.Errorf("%q should be in scope from multiple roots", name)
		}
	}
}

func TestComputeConflictScope_VariableCollisionIncluded(t *testing.T) {
	// Variable collisions must seed the BFS just like function collisions.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{fn("login", 1, "code")},
		Variables: []parser.CodeElement{variable("token", 5, "var token")},
	}
	g := BuildSemanticGraph(ctx)

	varCollision := DiffItem{Type: "COLLISION", Kind: "Variable", Name: "token"}
	scope := ComputeConflictScope(g, []DiffItem{varCollision})

	ids := nodeIDs(scope)
	if !ids[semanticNodeID("Variable", "token")] {
		t.Errorf("variable collision should seed the scope; got %d nodes", len(scope.Nodes))
	}
}

func TestComputeConflictScope_CyclicCallGraph(t *testing.T) {
	// a → b → a: BFS must terminate, not loop forever.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{
			fn("a", 1, "code", "b"),
			fn("b", 5, "code", "a"),
		},
	}
	g := BuildSemanticGraph(ctx)
	scope := ComputeConflictScope(g, []DiffItem{collision("a")})

	ids := nodeIDs(scope)
	if !ids[semanticNodeID("Function", "a")] || !ids[semanticNodeID("Function", "b")] {
		t.Errorf("both nodes of a cycle should be in scope")
	}
	if len(scope.Nodes) != 2 {
		t.Errorf("cycle should not produce duplicate nodes; got %d", len(scope.Nodes))
	}
}

func TestComputeConflictScope_CollisionOnUnknownFunction(t *testing.T) {
	// Collision names a function that doesn't exist in the graph — should not panic.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{fn("login", 1, "code")},
	}
	g := BuildSemanticGraph(ctx)
	scope := ComputeConflictScope(g, []DiffItem{collision("ghost")})

	if len(scope.Nodes) != 0 {
		t.Errorf("unknown collision root should produce empty scope; got %d nodes", len(scope.Nodes))
	}
}

func TestComputeConflictScope_CaseInsensitiveKindMatch(t *testing.T) {
	// "function" (lowercase) in DiffItem.Kind should still match.
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{fn("auth", 1, "code")},
	}
	g := BuildSemanticGraph(ctx)

	lowerKindCollision := DiffItem{Type: "COLLISION", Kind: "function", Name: "auth"}
	scope := ComputeConflictScope(g, []DiffItem{lowerKindCollision})

	ids := nodeIDs(scope)
	if !ids[semanticNodeID("Function", "auth")] {
		t.Errorf("kind matching should be case-insensitive")
	}
}

// ─── BuildSignatureMap ────────────────────────────────────────────────────────

func TestBuildSignatureMap_FunctionsAndVariables(t *testing.T) {
	ctx := parser.ASTContext{
		Functions: []parser.CodeElement{fn("login", 1, "code")},
		Variables: []parser.CodeElement{variable("token", 2, "var")},
	}
	m := BuildSignatureMap(ctx)

	if _, ok := m["Function:login"]; !ok {
		t.Errorf("expected Function:login in signature map")
	}
	if _, ok := m["Variable:token"]; !ok {
		t.Errorf("expected Variable:token in signature map")
	}
}

func TestBuildSignatureMap_Empty(t *testing.T) {
	m := BuildSignatureMap(parser.ASTContext{})
	if len(m) != 0 {
		t.Errorf("expected empty map for empty context")
	}
}

func TestGenerateSmartDiff_DeclarationCollisionMatrix(t *testing.T) {
	baseFn := parser.CodeElement{
		Name: "greet", Kind: "Function", File: "app.js", Signature: "(name)", Line: 1,
		Content: `function greet(name) { return "Hello, " + name; }`,
	}
	cases := []struct {
		name           string
		oursFn         parser.CodeElement
		theirsFn       parser.CodeElement
		wantCollisions int
		wantOurChanges int
		wantTheirChgs  int
	}{
		{
			name: "signature changed on ours, body changed on theirs",
			oursFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(person)", Line: 1,
				Content: `function greet(person) { return "Hello, " + person; }`,
			},
			theirsFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(name)", Line: 1,
				Content: "function greet(name) { return `Hello, ${name}!`; }",
			},
			wantCollisions: 1,
		},
		{
			name: "body changed on ours, signature changed on theirs",
			oursFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(name)", Line: 1,
				Content: "function greet(name) { return `Hello, ${name}!`; }",
			},
			theirsFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(person)", Line: 1,
				Content: `function greet(person) { return "Hello, " + person; }`,
			},
			wantCollisions: 1,
		},
		{
			name: "signature changed on both sides",
			oursFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(person)", Line: 1,
				Content: `function greet(person) { return "Hello, " + person; }`,
			},
			theirsFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(user)", Line: 1,
				Content: `function greet(user) { return "Hi, " + user; }`,
			},
			wantCollisions: 1,
		},
		{
			name: "body changed on both sides with same signature",
			oursFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(name)", Line: 1,
				Content: `function greet(name) { return "Hi, " + name; }`,
			},
			theirsFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(name)", Line: 1,
				Content: "function greet(name) { return `Hello, ${name}!`; }",
			},
			wantCollisions: 1,
		},
		{
			name: "signature changed on ours only while theirs untouched",
			oursFn: parser.CodeElement{
				Name: "greet", Kind: "Function", File: "app.js", Signature: "(person)", Line: 1,
				Content: `function greet(person) { return "Hello, " + person; }`,
			},
			theirsFn:       baseFn,
			wantCollisions: 0,
			wantOurChanges: 2,
			wantTheirChgs:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := GenerateSmartDiff(
				context.Background(),
				parser.ASTContext{Functions: []parser.CodeElement{baseFn}},
				parser.ASTContext{Functions: []parser.CodeElement{tc.oursFn}},
				parser.ASTContext{Functions: []parser.CodeElement{tc.theirsFn}},
			)
			if len(res.Collisions) != tc.wantCollisions {
				t.Fatalf("collisions = %d, want %d (ours=%+v theirs=%+v)", len(res.Collisions), tc.wantCollisions, res.OurChanges, res.TheirChanges)
			}
			if len(res.OurChanges) != tc.wantOurChanges {
				t.Fatalf("ourChanges = %d, want %d (%+v)", len(res.OurChanges), tc.wantOurChanges, res.OurChanges)
			}
			if len(res.TheirChanges) != tc.wantTheirChgs {
				t.Fatalf("theirChanges = %d, want %d (%+v)", len(res.TheirChanges), tc.wantTheirChgs, res.TheirChanges)
			}
		})
	}
}

func TestComputeConflictScope_DeclReconciledCollisionIncludesGraphNodes(t *testing.T) {
	baseFn := parser.CodeElement{
		Name: "greet", Kind: "Function", File: "app.js", Signature: "(name)", Line: 1,
		Content: `function greet(name) { return "Hello, " + name; }`,
	}
	oursFn := parser.CodeElement{
		Name: "greet", Kind: "Function", File: "app.js", Signature: "(person)", Line: 1,
		Content: `function greet(person) { return "Hello, " + person; }`,
	}
	theirsFn := parser.CodeElement{
		Name: "greet", Kind: "Function", File: "app.js", Signature: "(name)", Line: 1,
		Content: "function greet(name) { return `Hello, ${name}!`; }",
	}
	diff := GenerateSmartDiff(
		context.Background(),
		parser.ASTContext{Functions: []parser.CodeElement{baseFn}},
		parser.ASTContext{Functions: []parser.CodeElement{oursFn}},
		parser.ASTContext{Functions: []parser.CodeElement{theirsFn}},
	)
	if len(diff.Collisions) != 1 {
		t.Fatalf("expected 1 collision, got %d", len(diff.Collisions))
	}

	graph := BuildSemanticGraph(parser.ASTContext{Functions: []parser.CodeElement{oursFn, theirsFn}})
	scope := ComputeConflictScope(graph, diff.Collisions)
	if len(scope.Nodes) == 0 {
		t.Fatalf("expected non-empty conflict scope for reconciled collision %q", diff.Collisions[0].Identity)
	}
}
