package semantic

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	parser "CommitIssues/internal/parser"
)

type DiffItem struct {
	Type         string `json:"type"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Line         int    `json:"line"`
	BaseContent  string `json:"base_content,omitempty"`
	OurContent   string `json:"our_content,omitempty"`
	TheirContent string `json:"their_content,omitempty"`
	File         string `json:"file,omitempty"`
	Identity     string `json:"identity,omitempty"`
}

type SmartDiffResult struct {
	Collisions   []DiffItem `json:"collisions"`
	OurChanges   []DiffItem `json:"our_changes"`
	TheirChanges []DiffItem `json:"their_changes"`
}

type SemanticNode struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Label    string   `json:"label"`
	Line     int      `json:"line,omitempty"`
	Calls    []string `json:"calls,omitempty"`
	Identity string   `json:"identity,omitempty"`
}

type SemanticEdge struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Type   string `json:"type"`
}

type SemanticGraph struct {
	Nodes []SemanticNode `json:"nodes"`
	Edges []SemanticEdge `json:"edges"`
}

type ConflictScope = SemanticGraph

// SymbolIdentity builds a deterministic identity for a code element from its file, enclosing scope, kind,
// name and signature.
func SymbolIdentity(el parser.CodeElement) string {
	if el.File == "" && el.Scope == "" && el.Signature == "" {
		return el.Kind + ":" + el.Name
	}
	return el.File + "|" + el.Scope + "|" + el.Kind + "|" + el.Name + "|" + el.Signature
}

// DiffKey returns the key used to match a diff item against graph nodes.
func DiffKey(item DiffItem) string {
	if item.Identity != "" {
		return item.Identity
	}
	return strings.ToLower(item.Kind) + ":" + item.Name
}

func BuildSignatureMap(ctx parser.ASTContext) map[string]parser.CodeElement {
	m := make(map[string]parser.CodeElement, len(ctx.Functions)+len(ctx.Variables))
	for _, fn := range ctx.Functions {
		m[SymbolIdentity(fn)] = fn
	}
	for _, v := range ctx.Variables {
		m[SymbolIdentity(v)] = v
	}
	return m
}

func SideStatus(baseEl, sideEl parser.CodeElement, inBase, inSide bool) string {
	switch {
	case !inBase && inSide:
		return "ADDED"
	case inBase && !inSide:
		return "DELETED"
	case inBase && inSide && baseEl.Content != sideEl.Content:
		return "UPDATED"
	default:
		return ""
	}
}

func BuildDiffItem(status string, baseEl, sideEl parser.CodeElement, isOurs bool) DiffItem {
	item := DiffItem{Type: status}

	if status == "DELETED" {
		item.Kind, item.Name, item.Line = baseEl.Kind, baseEl.Name, baseEl.Line
		item.File = elementFile(baseEl, sideEl)
		item.BaseContent = baseEl.Content
		item.Identity = SymbolIdentity(baseEl)
		return item
	}

	item.Kind, item.Name, item.Line = sideEl.Kind, sideEl.Name, sideEl.Line
	item.File = elementFile(baseEl, sideEl)
	item.Identity = SymbolIdentity(sideEl)
	if status == "UPDATED" {
		item.BaseContent = baseEl.Content
	}
	if isOurs {
		item.OurContent = sideEl.Content
	} else {
		item.TheirContent = sideEl.Content
	}
	return item
}

func elementFile(baseEl, sideEl parser.CodeElement) string {
	if sideEl.File != "" {
		return sideEl.File
	}
	return baseEl.File
}

// CompareDiffItems defines the exact deterministic ordering used for every semantic output collection:
// identity -> file -> kind -> name -> line -> type
func CompareDiffItems(a, b DiffItem) int {
	if c := strings.Compare(a.Identity, b.Identity); c != 0 {
		return c
	}
	if c := strings.Compare(a.File, b.File); c != 0 {
		return c
	}
	if c := strings.Compare(a.Kind, b.Kind); c != 0 {
		return c
	}
	if c := strings.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	if a.Line != b.Line {
		if a.Line < b.Line {
			return -1
		}
		return 1
	}
	return strings.Compare(a.Type, b.Type)
}

// SortDiffItems sorts a slice in place using the canonical deterministic order.
func SortDiffItems(items []DiffItem) {
	sort.SliceStable(items, func(i, j int) bool {
		return CompareDiffItems(items[i], items[j]) < 0
	})
}

// GenerateSmartDiffContext is GenerateSmartDiff with cancellation support so semantic analysis participates
// in context propagation.
func GenerateSmartDiffContext(ctx context.Context, base, ours, theirs parser.ASTContext) (SmartDiffResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return SmartDiffResult{}, err
	}
	result := GenerateSmartDiff(ctx, base, ours, theirs)
	if err := ctx.Err(); err != nil {
		return SmartDiffResult{}, err
	}
	return result, nil
}

// DeclarationKey matches code elements across signature changes: it uses every stable identity field EXCEPT
// the signature, so a function whose parameter list was edited on one or both branches keeps a single
// logical identity (file + scope + kind + name).
func DeclarationKey(el parser.CodeElement) string {
	return el.File + "|" + el.Scope + "|" + el.Kind + "|" + el.Name
}

func GenerateSmartDiff(ctx context.Context, base, ours, theirs parser.ASTContext) SmartDiffResult {
	baseMap := BuildSignatureMap(base)
	oursMap := BuildSignatureMap(ours)
	theirsMap := BuildSignatureMap(theirs)

	signatures := make(map[string]struct{}, len(oursMap)+len(theirsMap))
	for sig := range oursMap {
		if ctx.Err() != nil {
			return SmartDiffResult{}
		}
		signatures[sig] = struct{}{}
	}
	for sig := range theirsMap {
		if ctx.Err() != nil {
			return SmartDiffResult{}
		}
		signatures[sig] = struct{}{}
	}

	result := SmartDiffResult{
		Collisions:   []DiffItem{},
		OurChanges:   []DiffItem{},
		TheirChanges: []DiffItem{},
	}
	isChangeSide := func(s string) bool { return s == "ADDED" || s == "UPDATED" }

	for sig := range signatures {
		baseEl, inBase := baseMap[sig]
		ourEl, inOurs := oursMap[sig]
		theirEl, inTheirs := theirsMap[sig]

		ourStat := SideStatus(baseEl, ourEl, inBase, inOurs)
		theirStat := SideStatus(baseEl, theirEl, inBase, inTheirs)

		if isChangeSide(ourStat) && isChangeSide(theirStat) && ourEl.Content != theirEl.Content {
			result.Collisions = append(result.Collisions, DiffItem{
				Type: "COLLISION", Kind: ourEl.Kind, Name: ourEl.Name, Line: ourEl.Line,
				File:        elementFile(baseEl, ourEl),
				BaseContent: baseEl.Content, OurContent: ourEl.Content, TheirContent: theirEl.Content,
				Identity: sig,
			})
			continue
		}

		if ourStat != "" {
			result.OurChanges = append(result.OurChanges, BuildDiffItem(ourStat, baseEl, ourEl, true))
		}
		if theirStat != "" {
			result.TheirChanges = append(result.TheirChanges, BuildDiffItem(theirStat, baseEl, theirEl, false))
		}
	}

	result = reconcileDeclarationCollisions(result, base, ours, theirs)

	// Every collection is emitted in the canonical deterministic order so that map iteration order can never
	// influence output.
	SortDiffItems(result.OurChanges)
	SortDiffItems(result.TheirChanges)
	SortDiffItems(result.Collisions)

	return result
}

func reconcileDeclarationCollisions(result SmartDiffResult, base, ours, theirs parser.ASTContext) SmartDiffResult {
	baseDecls := uniqueDeclarations(base.Functions)
	ourDecls := uniqueDeclarations(ours.Functions)
	theirDecls := uniqueDeclarations(theirs.Functions)

	dropped := make(map[string]struct{})
	for key, baseEl := range baseDecls {
		ourEl, theirEl := ourDecls[key], theirDecls[key]
		if baseEl == nil || ourEl == nil || theirEl == nil {
			continue
		}
		baseID, ourID, theirID := SymbolIdentity(*baseEl), SymbolIdentity(*ourEl), SymbolIdentity(*theirEl)
		if ourID == baseID && theirID == baseID {
			continue
		}
		if ourEl.Content == baseEl.Content || theirEl.Content == baseEl.Content || ourEl.Content == theirEl.Content {
			continue
		}
		result.Collisions = append(result.Collisions, DiffItem{
			Type: "COLLISION", Kind: ourEl.Kind, Name: ourEl.Name, Line: ourEl.Line,
			File:        elementFile(*baseEl, *ourEl),
			BaseContent: baseEl.Content, OurContent: ourEl.Content, TheirContent: theirEl.Content,
			Identity: "decl|" + key,
		})
		for _, id := range [...]string{baseID, ourID, theirID} {
			dropped[id] = struct{}{}
		}
	}
	if len(dropped) > 0 {
		isDropped := func(item DiffItem) bool {
			_, drop := dropped[item.Identity]
			return drop
		}
		result.OurChanges = slices.DeleteFunc(result.OurChanges, isDropped)
		result.TheirChanges = slices.DeleteFunc(result.TheirChanges, isDropped)
	}
	return result
}

func uniqueDeclarations(elements []parser.CodeElement) map[string]*parser.CodeElement {
	out := make(map[string]*parser.CodeElement, len(elements))
	for i := range elements {
		key := DeclarationKey(elements[i])
		if current, seen := out[key]; seen {
			if current != nil && SymbolIdentity(*current) != SymbolIdentity(elements[i]) {
				out[key] = nil
				continue
			}
			if current == nil {
				continue
			}
		}
		out[key] = &elements[i]
	}
	return out
}

func callableKind(kind string) bool {
	switch strings.ToLower(kind) {
	case "function", "method", "constructor":
		return true
	default:
		return false
	}
}

func (n SemanticNode) callableKind() bool {
	return callableKind(n.Kind)
}

func BuildSemanticGraph(ctx parser.ASTContext) SemanticGraph {
	result := SemanticGraph{Nodes: []SemanticNode{}, Edges: []SemanticEdge{}}
	nodeByKey := make(map[string]SemanticNode)
	funcByName := make(map[string][]SemanticNode)

	for _, fn := range ctx.Functions {
		node := SemanticNode{
			ID:       semanticNodeIDFor(fn),
			Name:     fn.Name,
			Kind:     fn.Kind,
			Label:    fn.Name,
			Line:     fn.Line,
			Calls:    append([]string(nil), fn.Calls...),
			Identity: SymbolIdentity(fn),
		}
		result.Nodes = append(result.Nodes, node)
		nodeByKey[node.Identity] = node
		if node.callableKind() {
			nameKey := strings.ToLower(node.Name)
			funcByName[nameKey] = append(funcByName[nameKey], node)
		}
	}

	for _, v := range ctx.Variables {
		node := SemanticNode{
			ID:       semanticNodeIDFor(v),
			Name:     v.Name,
			Kind:     v.Kind,
			Label:    v.Name,
			Line:     v.Line,
			Identity: SymbolIdentity(v),
		}
		result.Nodes = append(result.Nodes, node)
		nodeByKey[node.Identity] = node
	}

	scopeByNodeID := make(map[string]string, len(ctx.Functions))
	for _, fn := range ctx.Functions {
		scopeByNodeID[semanticNodeIDFor(fn)] = strings.ToLower(fn.Scope)
	}

	edgeSeen := make(map[string]struct{})
	for _, fn := range ctx.Functions {
		if !callableKind(fn.Kind) {
			continue
		}
		sourceID := semanticNodeIDFor(fn)
		callerScope := strings.ToLower(fn.Scope)
		for _, callName := range fn.Calls {
			candidates := funcByName[strings.ToLower(callName)]
			if len(candidates) == 0 {
				continue
			}
			target, ok := resolveCallTarget(candidates, callerScope, scopeByNodeID)
			if !ok {
				continue
			}
			edgeID := sourceID + "__CALLS__" + target.ID
			if _, exists := edgeSeen[edgeID]; exists {
				continue
			}
			edgeSeen[edgeID] = struct{}{}
			result.Edges = append(result.Edges, SemanticEdge{
				ID:     edgeID,
				Source: sourceID,
				Target: target.ID,
				Type:   "CALLS",
			})
		}
	}

	sortSemanticGraph(&result)

	return result
}

func resolveCallTarget(candidates []SemanticNode, callerScope string, scopeByNodeID map[string]string) (SemanticNode, bool) {
	var sameScope []SemanticNode
	for _, c := range candidates {
		if scopeByNodeID[c.ID] == callerScope {
			sameScope = append(sameScope, c)
		}
	}
	if len(sameScope) == 1 {
		return sameScope[0], true
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	return SemanticNode{}, false
}

func MergeSemanticGraphs(graphs ...SemanticGraph) SemanticGraph {
	merged := SemanticGraph{Nodes: []SemanticNode{}, Edges: []SemanticEdge{}}
	if len(graphs) == 0 {
		return merged
	}

	seenNodes := make(map[string]struct{})
	for _, graph := range graphs {
		for _, node := range graph.Nodes {
			if _, exists := seenNodes[node.ID]; exists {
				continue
			}
			seenNodes[node.ID] = struct{}{}
			merged.Nodes = append(merged.Nodes, node)
		}
	}

	seenEdges := make(map[string]struct{})
	for _, graph := range graphs {
		for _, edge := range graph.Edges {
			if _, exists := seenEdges[edge.ID]; exists {
				continue
			}
			seenEdges[edge.ID] = struct{}{}
			merged.Edges = append(merged.Edges, edge)
		}
	}

	sortSemanticGraph(&merged)

	return merged
}

func sortSemanticGraph(g *SemanticGraph) {
	sort.SliceStable(g.Nodes, func(i, j int) bool { return g.Nodes[i].ID < g.Nodes[j].ID })
	sort.SliceStable(g.Edges, func(i, j int) bool { return g.Edges[i].ID < g.Edges[j].ID })
}

func nodeDeclarationKey(node SemanticNode) string {
	if node.Identity == "" {
		return ""
	}
	parts := strings.SplitN(node.Identity, "|", 5)
	if len(parts) == 5 {
		return "decl|" + strings.Join(parts[:4], "|")
	}
	return fmt.Sprintf("decl|||%s|%s", node.Kind, node.Name)
}

func ComputeConflictScope(graph SemanticGraph, collisions []DiffItem) ConflictScope {
	if len(graph.Nodes) == 0 {
		return ConflictScope{Nodes: []SemanticNode{}, Edges: []SemanticEdge{}}
	}

	nodeByID := make(map[string]SemanticNode, len(graph.Nodes))
	nodeByKey := make(map[string]SemanticNode, len(graph.Nodes))
	nodesByDeclKey := make(map[string][]SemanticNode, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodeByID[node.ID] = node
		if node.Identity != "" {
			nodeByKey[node.Identity] = node
			if dk := nodeDeclarationKey(node); dk != "" {
				nodesByDeclKey[dk] = append(nodesByDeclKey[dk], node)
			}
		}
		fallbackKey := semanticNodeKey(node.Kind, node.Name)
		if _, exists := nodeByKey[fallbackKey]; !exists {
			nodeByKey[fallbackKey] = node
		}
	}

	outgoing := make(map[string][]SemanticEdge)
	incoming := make(map[string][]SemanticEdge)
	for _, edge := range graph.Edges {
		if edge.Type != "CALLS" {
			continue
		}
		outgoing[edge.Source] = append(outgoing[edge.Source], edge)
		incoming[edge.Target] = append(incoming[edge.Target], edge)
	}

	queue := make([]string, 0)
	visited := make(map[string]struct{})
	scopeNodes := make(map[string]SemanticNode)
	scopeEdges := make(map[string]SemanticEdge)

	// Seed traversal from every collision, regardless of symbol kind (functions, methods, constructors,
	// classes, variables, files and future kinds).
	seedCollisions := append([]DiffItem(nil), collisions...)
	sort.SliceStable(seedCollisions, func(i, j int) bool {
		return CompareDiffItems(seedCollisions[i], seedCollisions[j]) < 0
	})
	for _, collision := range seedCollisions {
		var roots []SemanticNode
		if strings.HasPrefix(collision.Identity, "decl|") {
			roots = nodesByDeclKey[collision.Identity]
		} else if collision.Identity != "" {
			if root, found := nodeByKey[collision.Identity]; found {
				roots = []SemanticNode{root}
			}
		} else {
			if root, found := nodeByKey[DiffKey(collision)]; found {
				roots = []SemanticNode{root}
			} else if root, found := nodeByKey[semanticNodeKey(collision.Kind, collision.Name)]; found {
				roots = []SemanticNode{root}
			}
		}
		for _, root := range roots {
			if _, seen := visited[root.ID]; !seen {
				visited[root.ID] = struct{}{}
				queue = append(queue, root.ID)
				scopeNodes[root.ID] = root
			}
		}
	}

	for len(queue) > 0 {
		currentID := queue[0]
		queue = queue[1:]

		for _, edge := range outgoing[currentID] {
			scopeEdges[edge.ID] = edge
			if _, seen := visited[edge.Target]; !seen {
				if target, ok := nodeByID[edge.Target]; ok {
					visited[edge.Target] = struct{}{}
					scopeNodes[target.ID] = target
					queue = append(queue, target.ID)
				}
			}
		}

		for _, edge := range incoming[currentID] {
			scopeEdges[edge.ID] = edge
			if _, seen := visited[edge.Source]; !seen {
				if source, ok := nodeByID[edge.Source]; ok {
					visited[edge.Source] = struct{}{}
					scopeNodes[source.ID] = source
					queue = append(queue, source.ID)
				}
			}
		}
	}

	nodes := make([]SemanticNode, 0, len(scopeNodes))
	for _, node := range scopeNodes {
		nodes = append(nodes, node)
	}
	edges := make([]SemanticEdge, 0, len(scopeEdges))
	for _, edge := range scopeEdges {
		edges = append(edges, edge)
	}

	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID < nodes[j].ID })
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })

	return ConflictScope{Nodes: nodes, Edges: edges}
}

func semanticNodeKey(kind, name string) string {
	return strings.ToLower(kind) + ":" + name
}

var idReplacer = strings.NewReplacer("/", "_", "\\", "_", ":", "_", ".", "_", " ", "_")

func semanticNodeID(kind, name string) string {
	return strings.ToLower(kind) + "__" + idReplacer.Replace(name)
}

// semanticNodeIDFor builds a graph node ID from an element's full identity so that duplicate names in
// different files/scopes/signatures stay distinct, while degrading to the legacy ID when no richer metadata
// is present.
func semanticNodeIDFor(el parser.CodeElement) string {
	if el.File == "" && el.Scope == "" && el.Signature == "" {
		return semanticNodeID(el.Kind, el.Name)
	}
	composite := strings.Join([]string{el.File, el.Scope, el.Name, el.Signature}, "__")
	return semanticNodeID(el.Kind, composite)
}
