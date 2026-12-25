// Package mergemap turns file analyses into the compact node-and-edge model the UI draws.
package mergemap

import (
	"crypto/sha256"
	"encoding/hex"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	promptcontext "CommitIssues/internal/context"
	"CommitIssues/internal/git"
	"CommitIssues/internal/parser"
	"CommitIssues/internal/resolutions"
	"CommitIssues/internal/semantic"
)

const (
	// TypeConflict is a region Git could not merge.
	TypeConflict = "conflict"
	// TypeResolved is a conflict that has been settled in this session.
	TypeResolved = "resolved"
	// TypeOverlap is a symbol both sides edited that Git merged without asking.
	TypeOverlap = "overlap"
	TypeOurs    = "ours"
	TypeTheirs  = "theirs"
)

// Node is one symbol or conflict. Source text is left out and fetched on demand.
type Node struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Scope      string `json:"scope,omitempty"`
	Line       int    `json:"line"`
	Change     string `json:"change,omitempty"`
	Region     string `json:"region,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	Source     string `json:"source,omitempty"`

	order int
}

// File is one lane of the map.
type File struct {
	Path      string `json:"path"`
	Repo      string `json:"repo"`
	Language  string `json:"language"`
	Kind      string `json:"kind"`
	Staged    bool   `json:"staged"`
	Lines     int    `json:"lines"`
	Conflicts int    `json:"conflicts"`
	Resolved  int    `json:"resolved"`
	Overlaps  int    `json:"overlaps"`
	Ours      int    `json:"ours"`
	Theirs    int    `json:"theirs"`
	Nodes     []Node `json:"nodes"`
}

// Link is a call between two nodes of the map.
type Link struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Map is the whole picture.
type Map struct {
	Files []File `json:"files"`
	Links []Link `json:"links"`
}

// Built is a file lane plus the call names needed to link it to other lanes.
type Built struct {
	File  File
	calls map[string][]string
	names map[string]string
}

// Build assembles lanes for every analysis. Applied resolutions stay visible as resolved nodes.
func Build(analyses []promptcontext.FileAnalysis, applied []resolutions.Resolution) Map {
	return new(Cache).Build(analyses, applied)
}

// Cache keeps built lanes so that a change to one file does not rebuild the others.
type Cache struct {
	lanes map[string]cachedLane
}

type cachedLane struct {
	analyzed time.Time
	applied  []string
	built    Built
}

// Build returns the map, rebuilding only lanes whose analysis or applied resolutions changed.
func (c *Cache) Build(analyses []promptcontext.FileAnalysis, applied []resolutions.Resolution) Map {
	byFile := make(map[string][]resolutions.Resolution)
	for _, r := range applied {
		if r.Status == resolutions.StatusApplied || r.Status == resolutions.StatusValidationFailed {
			byFile[r.Repository+"|"+r.File] = append(byFile[r.Repository+"|"+r.File], r)
		}
	}
	lanes := make(map[string]cachedLane, len(analyses))
	built := make([]Built, len(analyses))
	for i, a := range analyses {
		key := a.Repository + "|" + a.File
		ids := make([]string, len(byFile[key]))
		for j, r := range byFile[key] {
			ids[j] = r.ID
		}
		lane, ok := c.lanes[key]
		if !ok || a.AnalysisTimestamp.IsZero() || !lane.analyzed.Equal(a.AnalysisTimestamp) || !slices.Equal(lane.applied, ids) {
			lane = cachedLane{a.AnalysisTimestamp, ids, BuildFile(a, byFile[key])}
		}
		lanes[key], built[i] = lane, lane.built
	}
	c.lanes = lanes
	return Assemble(built)
}

// Assemble joins separately built lanes and resolves the calls between them.
func Assemble(built []Built) Map {
	m := Map{Files: make([]File, 0, len(built)), Links: []Link{}}
	owners := make(map[string][]string)
	for _, b := range built {
		m.Files = append(m.Files, b.File)
		for name, id := range b.names {
			owners[name] = append(owners[name], id)
		}
	}
	for _, b := range built {
		for _, node := range b.File.Nodes {
			for _, name := range b.calls[node.ID] {
				target, local := b.names[name]
				if !local {
					if len(owners[name]) != 1 {
						continue
					}
					target = owners[name][0]
				}
				if target != node.ID {
					m.Links = append(m.Links, Link{From: node.ID, To: target})
				}
			}
		}
	}
	slices.SortStableFunc(m.Files, func(a, b File) int {
		if d := (b.Conflicts + b.Resolved) - (a.Conflicts + a.Resolved); d != 0 {
			return d
		}
		return strings.Compare(a.Path, b.Path)
	})
	return m
}

// BuildFile creates one lane.
func BuildFile(a promptcontext.FileAnalysis, applied []resolutions.Resolution) Built {
	b := Built{
		File: File{
			Path: a.File, Repo: a.Repository, Language: parser.GetLanguageName(a.File),
			Kind: string(a.Kind), Staged: a.Staged, Lines: a.Lines, Nodes: []Node{},
		},
		calls: make(map[string][]string), names: make(map[string]string),
	}
	add := func(n Node) {
		if n.order == 0 {
			n.order = n.Line
		}
		b.File.Nodes = append(b.File.Nodes, n)
		if n.Scope == "" || isCallable(n.Kind) {
			if _, taken := b.names[n.Name]; !taken && n.Name != "" {
				b.names[n.Name] = n.ID
			}
		}
	}

	if len(a.ConflictRegions) == 0 && len(applied) == 0 && NeedsFileChoice(a) {
		b.File.Conflicts = 1
		add(Node{ID: nodeID(laneKey(a), "file", ""), Type: TypeConflict, Name: path.Base(a.File), Kind: "File", Line: 1, Change: string(a.Kind)})
	}

	ids := RegionIDs(a.ConflictRegions)
	inserted := 0
	for i, region := range a.ConflictRegions {
		name, kind, scope := Enclosing(a, region)
		b.File.Conflicts++
		order := region.StartLine - inserted
		inserted += region.EndLine - region.StartLine + 1 - lineCount(region.Ours)
		add(Node{
			ID: nodeID(laneKey(a), "region", ids[i]), Type: TypeConflict, Name: name, Kind: kind, Scope: scope,
			Line: region.StartLine, Region: ids[i], order: order,
		})
	}
	settled := make([]git.ConflictRegion, 0, len(applied))
	for _, r := range applied {
		region := git.ConflictRegion{Ours: r.Ours, Theirs: r.Theirs, Base: r.Base, StartLine: r.StartLine, EndLine: r.EndLine}
		settled = append(settled, region)
		name, kind, scope := Enclosing(a, region)
		b.File.Resolved++
		add(Node{
			ID: nodeID(laneKey(a), "resolution", r.ID), Type: TypeResolved, Name: name, Kind: kind, Scope: scope,
			Line: r.StartLine, Resolution: r.ID, Source: r.Source,
		})
	}

	keep := outermost(a.SmartDiff)
	named := make(map[string]bool)
	for _, n := range b.File.Nodes {
		named[n.Scope+"|"+n.Name] = true
	}
	shown := func(item semantic.DiffItem) bool {
		_, scope := splitIdentity(item.Identity)
		return named[scope+"|"+item.Name] || !keep(item)
	}
	inConflict := func(item semantic.DiffItem) bool {
		contains := func(r git.ConflictRegion) bool { return git.InsideSymbol(r, item.OurContent, item.TheirContent) }
		return slices.ContainsFunc(a.ConflictRegions, contains) || slices.ContainsFunc(settled, contains)
	}
	for _, item := range a.SmartDiff.Collisions {
		if !shown(item) && !inConflict(item) {
			b.File.Overlaps++
			add(symbolNode(laneKey(a), TypeOverlap, item))
		}
	}
	for _, item := range a.SmartDiff.OurChanges {
		if !shown(item) {
			b.File.Ours++
			add(symbolNode(laneKey(a), TypeOurs, item))
		}
	}
	for _, item := range a.SmartDiff.TheirChanges {
		if !shown(item) {
			b.File.Theirs++
			add(symbolNode(laneKey(a), TypeTheirs, item))
		}
	}
	slices.SortStableFunc(b.File.Nodes, func(x, y Node) int { return x.order - y.order })
	b.collectCalls(a)
	return b
}

func (b *Built) collectCalls(a promptcontext.FileAnalysis) {
	calls := make(map[string][]string)
	for _, functions := range [][]parser.CodeElement{a.OurAST.Functions, a.TheirAST.Functions} {
		for _, fn := range functions {
			key := fn.Scope + "|" + fn.Name
			for _, call := range fn.Calls {
				name := call[strings.LastIndexAny(call, ".:>")+1:]
				if name != "" && !slices.Contains(calls[key], name) {
					calls[key] = append(calls[key], name)
				}
			}
		}
	}
	for _, node := range b.File.Nodes {
		if found := calls[node.Scope+"|"+node.Name]; len(found) > 0 {
			b.calls[node.ID] = found
		}
	}
}

// NeedsFileChoice reports conflicts that have no markers, such as a deleted or binary file.
func NeedsFileChoice(a promptcontext.FileAnalysis) bool {
	if !a.Staged {
		return false
	}
	return a.Kind == git.KindDeletedByOurs || a.Kind == git.KindDeletedByTheirs || a.Kind == git.KindOther || a.Binary
}

// RegionIDs returns ids that survive line shifts because they depend on the text of each region.
func RegionIDs(regions []git.ConflictRegion) []string {
	ids := make([]string, len(regions))
	seen := make(map[string]int, len(regions))
	for i, r := range regions {
		sum := sha256.Sum256([]byte(r.Ours + "\x00" + r.Base + "\x00" + r.Theirs))
		id := hex.EncodeToString(sum[:6])
		seen[id]++
		if n := seen[id]; n > 1 {
			id += "-" + strconv.Itoa(n)
		}
		ids[i] = id
	}
	return ids
}

// FindRegion resolves an id from RegionIDs.
func FindRegion(regions []git.ConflictRegion, id string) (git.ConflictRegion, bool) {
	if i := slices.Index(RegionIDs(regions), id); i >= 0 {
		return regions[i], true
	}
	return git.ConflictRegion{}, false
}

// Enclosing names the smallest symbol whose two versions contain both sides of the region.
func Enclosing(a promptcontext.FileAnalysis, region git.ConflictRegion) (name, kind, scope string) {
	if item, ok := EnclosingSymbol(a, region); ok {
		_, itemScope := splitIdentity(item.Identity)
		return item.Name, item.Kind, itemScope
	}
	for _, side := range []struct {
		text    string
		imports []parser.CodeElement
	}{{region.Ours, a.OurAST.Imports}, {region.Theirs, a.TheirAST.Imports}} {
		for _, imp := range side.imports {
			if side.text != "" && strings.Contains(side.text, imp.Content) {
				return "Imports", "Import", ""
			}
		}
	}
	for _, name := range firstDeclared(a, region) {
		return name.Name, name.Kind, name.Scope
	}
	if region.StartLine == region.EndLine || region.EndLine == 0 {
		return "Line " + strconv.Itoa(region.StartLine), "Text", ""
	}
	return "Lines " + strconv.Itoa(region.StartLine) + " to " + strconv.Itoa(region.EndLine), "Text", ""
}

// EnclosingSymbol returns the collision that contains the region.
func EnclosingSymbol(a promptcontext.FileAnalysis, region git.ConflictRegion) (semantic.DiffItem, bool) {
	best := -1
	for i, item := range a.SmartDiff.Collisions {
		if best >= 0 && len(item.OurContent) >= len(a.SmartDiff.Collisions[best].OurContent) {
			continue
		}
		if git.InsideSymbol(region, item.OurContent, item.TheirContent) {
			best = i
		}
	}
	if best < 0 {
		return semantic.DiffItem{}, false
	}
	return a.SmartDiff.Collisions[best], true
}

func firstDeclared(a promptcontext.FileAnalysis, region git.ConflictRegion) []parser.CodeElement {
	for _, side := range []struct {
		text      string
		functions []parser.CodeElement
	}{{region.Ours, a.OurAST.Functions}, {region.Theirs, a.TheirAST.Functions}} {
		text := strings.TrimSpace(side.text)
		if text == "" {
			continue
		}
		smallest := -1
		for i, fn := range side.functions {
			header, _, _ := strings.Cut(fn.Content, "\n")
			if strings.Contains(fn.Content, text) || len(header) > 3 && strings.Contains(text, header) {
				if smallest < 0 || len(fn.Content) < len(side.functions[smallest].Content) {
					smallest = i
				}
			}
		}
		if smallest >= 0 {
			return side.functions[smallest : smallest+1]
		}
	}
	return nil
}

// outermost hides changes that another visible change already explains: a class whose method
// changed, or a local variable inside a changed function.
func outermost(diff semantic.SmartDiffResult) func(semantic.DiffItem) bool {
	parents := make(map[string]struct{})
	changedFunctions := make(map[string]struct{})
	for _, items := range [][]semantic.DiffItem{diff.Collisions, diff.OurChanges, diff.TheirChanges} {
		for _, item := range items {
			_, scope := splitIdentity(item.Identity)
			for s := scope; s != ""; s = parentScope(s) {
				if _, seen := parents[s]; seen {
					break
				}
				parents[s] = struct{}{}
			}
			if isCallable(item.Kind) {
				changedFunctions[qualified(scope, item.Name)] = struct{}{}
			}
		}
	}
	return func(item semantic.DiffItem) bool {
		_, scope := splitIdentity(item.Identity)
		for s := scope; s != ""; s = parentScope(s) {
			if _, changed := changedFunctions[s]; changed {
				return false
			}
		}
		if isCallable(item.Kind) || item.Kind == "Variable" {
			return true
		}
		_, hasChild := parents[qualified(scope, item.Name)]
		return !hasChild
	}
}

func symbolNode(file, nodeType string, item semantic.DiffItem) Node {
	_, scope := splitIdentity(item.Identity)
	return Node{
		ID: nodeID(file, nodeType, item.Identity), Type: nodeType, Name: item.Name, Kind: item.Kind,
		Scope: scope, Line: item.Line, Change: strings.ToLower(item.Type),
	}
}

// FindSymbol resolves a symbol node id back to its change.
func FindSymbol(a promptcontext.FileAnalysis, id string) (semantic.DiffItem, bool) {
	for nodeType, items := range map[string][]semantic.DiffItem{
		TypeOverlap: a.SmartDiff.Collisions, TypeOurs: a.SmartDiff.OurChanges, TypeTheirs: a.SmartDiff.TheirChanges,
	} {
		for _, item := range items {
			if nodeID(laneKey(a), nodeType, item.Identity) == id {
				return item, true
			}
		}
	}
	return semantic.DiffItem{}, false
}

func lineCount(text string) int {
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func laneKey(a promptcontext.FileAnalysis) string { return a.Repository + "/" + a.File }

func nodeID(file, nodeType, key string) string {
	sum := sha256.Sum256([]byte(file + "\x00" + nodeType + "\x00" + key))
	return hex.EncodeToString(sum[:8])
}

func splitIdentity(identity string) (file, scope string) {
	parts := strings.SplitN(strings.TrimPrefix(identity, "decl|"), "|", 3)
	if len(parts) < 3 {
		return "", ""
	}
	return parts[0], parts[1]
}

func qualified(scope, name string) string {
	if scope == "" {
		return name
	}
	return scope + "." + name
}

func parentScope(scope string) string {
	if i := strings.LastIndexByte(scope, '.'); i >= 0 {
		return scope[:i]
	}
	return ""
}

func isCallable(kind string) bool {
	return kind == "Function" || kind == "Method" || kind == "Constructor"
}
