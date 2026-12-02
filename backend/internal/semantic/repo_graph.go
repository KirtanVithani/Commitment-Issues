package semantic

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"CommitIssues/internal/parser"
)

// RepoEdgeType describes the relationship between nodes in the multi-file repository graph.
type RepoEdgeType string

const (
	EdgeImports    RepoEdgeType = "IMPORTS"     // File -> File
	EdgeDeclares   RepoEdgeType = "DECLARES"    // File -> Symbol
	EdgeCallsLocal RepoEdgeType = "CALLS"       // Symbol -> Symbol (same file)
	EdgeCallsCross RepoEdgeType = "CALLS_CROSS" // Symbol -> Symbol (across files)
)

// GlobalSymbol represents a declaration indexed across the entire repository.
type GlobalSymbol struct {
	File      string   `json:"file"`      // Repository-relative path, e.g. "conflicts/sample2.py"
	Scope     string   `json:"scope"`     // Package, class, or receiver scope
	Name      string   `json:"name"`      // Symbol name
	Kind      string   `json:"kind"`      // "Function", "Method", "Class", "Struct", "Interface", "Variable"
	Line      int      `json:"line"`
	EndLine   int      `json:"endLine"`
	Signature string   `json:"signature"` // Parameters and return signature
	Exported  bool     `json:"exported"`  // Whether symbol is public/exported
	Calls     []string `json:"calls"`     // Callee identifiers called within this symbol
	Identity  string   `json:"identity"`  // Stable SymbolIdentity
}

// RepoNode represents a node (file or symbol) in the repository graph.
type RepoNode struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // "file", "function", "method", "class", "struct", "interface", "variable"
	Label    string `json:"label"`
	File     string `json:"file"`
	Name     string `json:"name"`
	Scope    string `json:"scope,omitempty"`
	Line     int    `json:"line,omitempty"`
	Identity string `json:"identity,omitempty"`
	Exported bool   `json:"exported,omitempty"`
}

// RepoEdge represents a directed dependency or call edge.
type RepoEdge struct {
	ID     string       `json:"id"`
	Source string       `json:"source"`
	Target string       `json:"target"`
	Type   RepoEdgeType `json:"type"`
	Label  string       `json:"label,omitempty"`
}

// RepoGraph represents the unified repository-wide knowledge graph.
type RepoGraph struct {
	Nodes []RepoNode `json:"nodes"`
	Edges []RepoEdge `json:"edges"`
}

// RepoSymbolTable indexes symbols and imports across multiple files for fast querying.
type RepoSymbolTable struct {
	SymbolsByFile map[string][]GlobalSymbol
	ImportsByFile map[string][]parser.ImportSpec
	SymbolsByName map[string][]GlobalSymbol
	SymbolsByKey  map[string]GlobalSymbol // Identity -> GlobalSymbol
	AvailableFiles []string
}

// SanitizeID replaces punctuation with underscores for stable element IDs.
func sanitizeID(s string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", ":", "_", ".", "_", " ", "_", "|", "_", "#", "_")
	return r.Replace(s)
}

// IsExportedSymbol determines whether a symbol is public/exported in its language.
func IsExportedSymbol(name, lang string) bool {
	if name == "" {
		return false
	}
	canonLang := strings.ToLower(lang)
	switch canonLang {
	case "go":
		firstRune := []rune(name)[0]
		return unicode.IsUpper(firstRune)
	case "python":
		return !strings.HasPrefix(name, "_")
	default:
		// JS/TS, Java, etc. default to true for top-level elements unless private prefix
		return !strings.HasPrefix(name, "#") && !strings.HasPrefix(name, "_")
	}
}

// BuildRepoSymbolTable extracts and indexes symbols and imports across all provided file ASTs.
func BuildRepoSymbolTable(files map[string]parser.ASTContext) *RepoSymbolTable {
	table := &RepoSymbolTable{
		SymbolsByFile: make(map[string][]GlobalSymbol),
		ImportsByFile: make(map[string][]parser.ImportSpec),
		SymbolsByName: make(map[string][]GlobalSymbol),
		SymbolsByKey:  make(map[string]GlobalSymbol),
	}

	for fPath, ctx := range files {
		cleanPath := filepath.ToSlash(fPath)
		table.AvailableFiles = append(table.AvailableFiles, cleanPath)

		// 1. Index imports
		specs := parser.ParseImportSpecs(ctx.Imports, ctx.Language)
		table.ImportsByFile[cleanPath] = specs

		// 2. Index functions, methods, classes
		for _, fn := range ctx.Functions {
			sym := GlobalSymbol{
				File:      cleanPath,
				Scope:     fn.Scope,
				Name:      fn.Name,
				Kind:      fn.Kind,
				Line:      fn.Line,
				EndLine:   fn.EndLine,
				Signature: fn.Signature,
				Exported:  IsExportedSymbol(fn.Name, ctx.Language),
				Calls:     append([]string(nil), fn.Calls...),
				Identity:  SymbolIdentity(fn),
			}
			table.SymbolsByFile[cleanPath] = append(table.SymbolsByFile[cleanPath], sym)
			lowerName := strings.ToLower(sym.Name)
			table.SymbolsByName[lowerName] = append(table.SymbolsByName[lowerName], sym)
			table.SymbolsByKey[sym.Identity] = sym
		}

		// 3. Index variables
		for _, v := range ctx.Variables {
			sym := GlobalSymbol{
				File:      cleanPath,
				Scope:     v.Scope,
				Name:      v.Name,
				Kind:      v.Kind,
				Line:      v.Line,
				EndLine:   v.EndLine,
				Exported:  IsExportedSymbol(v.Name, ctx.Language),
				Identity:  SymbolIdentity(v),
			}
			table.SymbolsByFile[cleanPath] = append(table.SymbolsByFile[cleanPath], sym)
			lowerName := strings.ToLower(sym.Name)
			table.SymbolsByName[lowerName] = append(table.SymbolsByName[lowerName], sym)
			table.SymbolsByKey[sym.Identity] = sym
		}
	}

	sort.Strings(table.AvailableFiles)
	return table
}

// BuildRepoGraph constructs the multi-file dependency and cross-call graph.
func BuildRepoGraph(files map[string]parser.ASTContext) RepoGraph {
	table := BuildRepoSymbolTable(files)
	var nodes []RepoNode
	var edges []RepoEdge
	seenNodeIDs := make(map[string]struct{})
	seenEdgeIDs := make(map[string]struct{})

	addNode := func(n RepoNode) {
		if _, exists := seenNodeIDs[n.ID]; !exists {
			seenNodeIDs[n.ID] = struct{}{}
			nodes = append(nodes, n)
		}
	}

	addEdge := func(e RepoEdge) {
		if _, exists := seenEdgeIDs[e.ID]; !exists {
			seenEdgeIDs[e.ID] = struct{}{}
			edges = append(edges, e)
		}
	}

	// 1. Add file nodes and their declaration nodes
	for _, fPath := range table.AvailableFiles {
		fileID := "file__" + sanitizeID(fPath)
		addNode(RepoNode{
			ID:    fileID,
			Kind:  "file",
			Label: fPath,
			File:  fPath,
			Name:  filepath.Base(fPath),
		})

		symbols := table.SymbolsByFile[fPath]
		for _, sym := range symbols {
			symNodeID := "sym__" + sanitizeID(fPath+"__"+sym.Identity)
			addNode(RepoNode{
				ID:       symNodeID,
				Kind:     strings.ToLower(sym.Kind),
				Label:    fmt.Sprintf("%s (%s)", sym.Name, sym.Kind),
				File:     fPath,
				Name:     sym.Name,
				Scope:    sym.Scope,
				Line:     sym.Line,
				Identity: sym.Identity,
				Exported: sym.Exported,
			})

			// Edge: File DECLARES Symbol
			addEdge(RepoEdge{
				ID:     fmt.Sprintf("%s__DECLARES__%s", fileID, symNodeID),
				Source: fileID,
				Target: symNodeID,
				Type:   EdgeDeclares,
			})
		}
	}

	// 2. Resolve imports and cross-file calls
	for _, fPath := range table.AvailableFiles {
		fileID := "file__" + sanitizeID(fPath)
		specs := table.ImportsByFile[fPath]

		// Track which other files this file imports
		importedFiles := make(map[string]struct{})
		for _, spec := range specs {
			targetFile := ResolveImportToFile(spec.Path, fPath, table.AvailableFiles)
			if targetFile != "" && targetFile != fPath {
				importedFiles[targetFile] = struct{}{}
				targetFileID := "file__" + sanitizeID(targetFile)
				addEdge(RepoEdge{
					ID:     fmt.Sprintf("%s__IMPORTS__%s", fileID, targetFileID),
					Source: fileID,
					Target: targetFileID,
					Type:   EdgeImports,
					Label:  spec.Path,
				})
			}
		}

		// Resolve calls from functions in this file
		symbols := table.SymbolsByFile[fPath]
		for _, sym := range symbols {
			if !callableKind(sym.Kind) || len(sym.Calls) == 0 {
				continue
			}
			symNodeID := "sym__" + sanitizeID(fPath+"__"+sym.Identity)

			for _, callName := range sym.Calls {
				cleanCall := strings.TrimSpace(callName)
				if cleanCall == "" {
					continue
				}

				// Check same-file first
				foundLocal := false
				for _, otherSym := range symbols {
					if strings.EqualFold(otherSym.Name, cleanCall) && otherSym.Identity != sym.Identity {
						targetNodeID := "sym__" + sanitizeID(fPath+"__"+otherSym.Identity)
						addEdge(RepoEdge{
							ID:     fmt.Sprintf("%s__CALLS__%s", symNodeID, targetNodeID),
							Source: symNodeID,
							Target: targetNodeID,
							Type:   EdgeCallsLocal,
							Label:  cleanCall,
						})
						foundLocal = true
						break
					}
				}

				if foundLocal {
					continue
				}

				// Check explicitly imported files
				resolvedCross := false
				for targetFile := range importedFiles {
					for _, targetSym := range table.SymbolsByFile[targetFile] {
						if targetSym.Exported && strings.EqualFold(targetSym.Name, cleanCall) {
							targetNodeID := "sym__" + sanitizeID(targetFile+"__"+targetSym.Identity)
							addEdge(RepoEdge{
								ID:     fmt.Sprintf("%s__CALLS_CROSS__%s", symNodeID, targetNodeID),
								Source: symNodeID,
								Target: targetNodeID,
								Type:   EdgeCallsCross,
								Label:  cleanCall,
							})
							resolvedCross = true
							break
						}
					}
					if resolvedCross {
						break
					}
				}

				if resolvedCross {
					continue
				}

				// Check global exported symbols by name if unique
				candidates := table.SymbolsByName[strings.ToLower(cleanCall)]
				var exportedCandidates []GlobalSymbol
				for _, c := range candidates {
					if c.Exported && c.File != fPath {
						exportedCandidates = append(exportedCandidates, c)
					}
				}
				if len(exportedCandidates) == 1 {
					targetSym := exportedCandidates[0]
					targetNodeID := "sym__" + sanitizeID(targetSym.File+"__"+targetSym.Identity)
					addEdge(RepoEdge{
						ID:     fmt.Sprintf("%s__CALLS_CROSS__%s", symNodeID, targetNodeID),
						Source: symNodeID,
						Target: targetNodeID,
						Type:   EdgeCallsCross,
						Label:  cleanCall,
					})
				}
			}
		}
	}

	// 3. Stable sorting for complete determinism
	sort.SliceStable(nodes, func(i, j int) bool {
		return nodes[i].ID < nodes[j].ID
	})
	sort.SliceStable(edges, func(i, j int) bool {
		return edges[i].ID < edges[j].ID
	})

	return RepoGraph{Nodes: nodes, Edges: edges}
}

// ResolveImportToFile maps an import path (relative, module or package) to an available file.
func ResolveImportToFile(importPath, currentFile string, availableFiles []string) string {
	importPath = filepath.ToSlash(strings.TrimSpace(importPath))
	if importPath == "" {
		return ""
	}

	// 1. Relative imports: ./something or ../something
	if strings.HasPrefix(importPath, "./") || strings.HasPrefix(importPath, "../") {
		baseDir := filepath.Dir(currentFile)
		combined := filepath.ToSlash(filepath.Clean(filepath.Join(baseDir, importPath)))
		// Check exact match
		for _, f := range availableFiles {
			if f == combined {
				return f
			}
		}
		// Check standard file extensions
		extensions := []string{".js", ".jsx", ".ts", ".tsx", ".py", ".go"}
		for _, ext := range extensions {
			candidate := combined + ext
			for _, f := range availableFiles {
				if f == candidate {
					return f
				}
			}
		}
		// Check index files
		for _, ext := range extensions {
			candidate := combined + "/index" + ext
			for _, f := range availableFiles {
				if f == candidate {
					return f
				}
			}
		}
		return ""
	}

	// 2. Package / Module path: convert dots to slashes for Python / Java
	dottedSlash := strings.ReplaceAll(importPath, ".", "/")
	candidates := []string{importPath, dottedSlash}

	for _, cand := range candidates {
		cand = strings.Trim(cand, "/")
		for _, f := range availableFiles {
			// Direct file match
			fWithoutExt := strings.TrimSuffix(f, filepath.Ext(f))
			if fWithoutExt == cand || strings.HasSuffix(fWithoutExt, "/"+cand) {
				return f
			}
			// Directory / package match (e.g. cand "internal/git" matches "backend/internal/git/git.go")
			dir := filepath.ToSlash(filepath.Dir(f))
			if dir == cand || strings.HasSuffix(dir, "/"+cand) {
				return f
			}
		}
	}

	return ""
}

// CallersOf returns all nodes that call the given symbol identity.
func (g RepoGraph) CallersOf(symbolIdentity string) []RepoNode {
	targetID := ""
	for _, n := range g.Nodes {
		if n.Identity == symbolIdentity {
			targetID = n.ID
			break
		}
	}
	if targetID == "" {
		return nil
	}

	nodeMap := make(map[string]RepoNode)
	for _, n := range g.Nodes {
		nodeMap[n.ID] = n
	}

	var callers []RepoNode
	for _, e := range g.Edges {
		if e.Target == targetID && (e.Type == EdgeCallsLocal || e.Type == EdgeCallsCross) {
			if caller, ok := nodeMap[e.Source]; ok {
				callers = append(callers, caller)
			}
		}
	}
	return callers
}

// CalleesOf returns all nodes called by the given symbol identity.
func (g RepoGraph) CalleesOf(symbolIdentity string) []RepoNode {
	sourceID := ""
	for _, n := range g.Nodes {
		if n.Identity == symbolIdentity {
			sourceID = n.ID
			break
		}
	}
	if sourceID == "" {
		return nil
	}

	nodeMap := make(map[string]RepoNode)
	for _, n := range g.Nodes {
		nodeMap[n.ID] = n
	}

	var callees []RepoNode
	for _, e := range g.Edges {
		if e.Source == sourceID && (e.Type == EdgeCallsLocal || e.Type == EdgeCallsCross) {
			if callee, ok := nodeMap[e.Target]; ok {
				callees = append(callees, callee)
			}
		}
	}
	return callees
}

// DependenciesOfFile returns the paths of all files imported by the given file.
func (g RepoGraph) DependenciesOfFile(file string) []string {
	cleanFile := filepath.ToSlash(file)
	fileID := "file__" + sanitizeID(cleanFile)
	var deps []string

	for _, e := range g.Edges {
		if e.Source == fileID && e.Type == EdgeImports {
			// Extract target file path from node
			for _, n := range g.Nodes {
				if n.ID == e.Target && n.Kind == "file" {
					deps = append(deps, n.File)
				}
			}
		}
	}
	sort.Strings(deps)
	return deps
}
