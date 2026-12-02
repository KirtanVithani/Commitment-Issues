package parser

import (
	"path/filepath"
	"regexp"
	"strings"
)

// ImportSpec represents a structured import parsed from language-specific import text.
type ImportSpec struct {
	Path    string   `json:"path"`              // Module or file path, e.g. "./auth", "github.com/foo/bar", "services.order"
	Symbols []string `json:"symbols,omitempty"` // Specifically imported symbols, e.g. ["login"], ["OrderProcessor"]
	Alias   string   `json:"alias,omitempty"`   // Local alias, e.g. "auth" or "_" or "."
	Line    int      `json:"line"`
}

var (
	// Regex for Go import strings: optionally alias then quoted path
	goSingleImportRe = regexp.MustCompile(`^(?:([a-zA-Z0-9_.]+)\s+)?\"([^\"]+)\"`)

	// Regex for JS/TS: import ... from 'path' or import 'path'
	jsFromRe    = regexp.MustCompile(`from\s+['"]([^'"]+)['"]`)
	jsRequireRe = regexp.MustCompile(`require\s*\(\s*['"]([^'"]+)['"]\s*\)`)
	jsNamedRe   = regexp.MustCompile(`\{([^}]+)\}`)

	// Regex for Python: from X import Y, or import X
	pyFromRe   = regexp.MustCompile(`^from\s+([a-zA-Z0-9_.]+)\s+import\s+(.+)`)
	pyImportRe = regexp.MustCompile(`^import\s+([a-zA-Z0-9_.,\s]+)`)
)

// ParseImportSpecs parses raw import elements into structured ImportSpecs.
func ParseImportSpecs(imports []CodeElement, lang string) []ImportSpec {
	if len(imports) == 0 {
		return nil
	}
	var specs []ImportSpec

	canonLang := strings.ToLower(lang)
	for _, imp := range imports {
		text := strings.TrimSpace(imp.Content)
		if text == "" {
			text = strings.TrimSpace(imp.Name)
		}
		if text == "" {
			continue
		}

		switch {
		case canonLang == "go":
			specs = append(specs, parseGoImports(text, imp.Line)...)

		case isJSTypeScript(canonLang):
			specs = append(specs, parseJSImports(text, imp.Line)...)

		case canonLang == "python":
			specs = append(specs, parsePythonImports(text, imp.Line)...)

		default:
			// Generic fallback: extract quoted string paths
			specs = append(specs, parseGenericImports(text, imp.Line)...)
		}
	}

	return specs
}

func isJSTypeScript(lang string) bool {
	switch lang {
	case "javascript", "typescript", "tsx", "jsx", "js", "ts":
		return true
	default:
		return false
	}
}

// parseGoImports parses single or grouped Go import statements.
func parseGoImports(content string, baseLine int) []ImportSpec {
	var results []ImportSpec
	lines := strings.Split(content, "\n")

	for offset, line := range lines {
		trimmed := strings.TrimSpace(line)
		// Strip leading "import" or parentheses
		trimmed = strings.TrimPrefix(trimmed, "import")
		trimmed = strings.TrimSpace(trimmed)
		trimmed = strings.Trim(trimmed, "()")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}

		matches := goSingleImportRe.FindStringSubmatch(trimmed)
		if len(matches) == 3 {
			alias := matches[1]
			path := matches[2]
			results = append(results, ImportSpec{
				Path:  path,
				Alias: alias,
				Line:  baseLine + offset,
			})
		}
	}
	return results
}

// parseJSImports parses ES6 imports and CommonJS require calls.
func parseJSImports(content string, line int) []ImportSpec {
	var results []ImportSpec
	trimmed := strings.TrimSpace(content)

	// Check require(...) first
	if reqMatches := jsRequireRe.FindStringSubmatch(trimmed); len(reqMatches) > 1 {
		path := reqMatches[1]
		var alias string
		if eqIdx := strings.Index(trimmed, "="); eqIdx > 0 {
			left := strings.TrimSpace(trimmed[:eqIdx])
			left = strings.TrimPrefix(left, "const ")
			left = strings.TrimPrefix(left, "let ")
			left = strings.TrimPrefix(left, "var ")
			alias = strings.TrimSpace(left)
		}
		results = append(results, ImportSpec{
			Path:  path,
			Alias: alias,
			Line:  line,
		})
		return results
	}

	// ES6 import ... from 'path'
	if fromMatches := jsFromRe.FindStringSubmatch(trimmed); len(fromMatches) > 1 {
		path := fromMatches[1]
		spec := ImportSpec{
			Path: path,
			Line: line,
		}

		// Named imports: import { a, b as c } from 'path'
		if namedMatches := jsNamedRe.FindStringSubmatch(trimmed); len(namedMatches) > 1 {
			rawSymbols := strings.Split(namedMatches[1], ",")
			for _, sym := range rawSymbols {
				sym = strings.TrimSpace(sym)
				if sym == "" {
					continue
				}
				parts := strings.Fields(sym)
				if len(parts) == 3 && strings.ToLower(parts[1]) == "as" {
					spec.Symbols = append(spec.Symbols, parts[0])
				} else if len(parts) >= 1 {
					spec.Symbols = append(spec.Symbols, parts[0])
				}
			}
		} else {
			// Default or namespace: import foo from 'path' or import * as foo from 'path'
			preFrom := trimmed[:strings.Index(trimmed, "from")]
			preFrom = strings.TrimPrefix(strings.TrimSpace(preFrom), "import")
			preFrom = strings.TrimSpace(preFrom)
			if strings.HasPrefix(preFrom, "* as ") {
				spec.Alias = strings.TrimSpace(strings.TrimPrefix(preFrom, "* as "))
			} else if preFrom != "" && !strings.Contains(preFrom, "{") {
				spec.Symbols = append(spec.Symbols, preFrom)
			}
		}

		results = append(results, spec)
		return results
	}

	// Bare import 'path'
	clean := strings.TrimPrefix(trimmed, "import")
	clean = strings.Trim(strings.TrimSpace(clean), `'" ;`)
	if clean != "" && !strings.Contains(clean, " ") {
		results = append(results, ImportSpec{
			Path: clean,
			Line: line,
		})
	}

	return results
}

// parsePythonImports parses Python import and from ... import statements.
func parsePythonImports(content string, line int) []ImportSpec {
	var results []ImportSpec
	trimmed := strings.TrimSpace(content)

	// from X import Y, Z
	if m := pyFromRe.FindStringSubmatch(trimmed); len(m) > 2 {
		modPath := m[1]
		symbolsPart := m[2]
		spec := ImportSpec{
			Path: modPath,
			Line: line,
		}
		rawSymbols := strings.Split(symbolsPart, ",")
		for _, sym := range rawSymbols {
			sym = strings.TrimSpace(sym)
			if sym == "" {
				continue
			}
			parts := strings.Fields(sym)
			if len(parts) >= 3 && parts[1] == "as" {
				spec.Symbols = append(spec.Symbols, parts[0])
			} else if len(parts) >= 1 {
				spec.Symbols = append(spec.Symbols, parts[0])
			}
		}
		results = append(results, spec)
		return results
	}

	// import X, Y as Z
	if m := pyImportRe.FindStringSubmatch(trimmed); len(m) > 1 {
		mods := strings.Split(m[1], ",")
		for _, mod := range mods {
			mod = strings.TrimSpace(mod)
			if mod == "" {
				continue
			}
			parts := strings.Fields(mod)
			if len(parts) >= 3 && parts[1] == "as" {
				results = append(results, ImportSpec{
					Path:  parts[0],
					Alias: parts[2],
					Line:  line,
				})
			} else if len(parts) >= 1 {
				results = append(results, ImportSpec{
					Path:  parts[0],
					Line:  line,
				})
			}
		}
		return results
	}

	return results
}

// parseGenericImports looks for quoted strings as import targets.
func parseGenericImports(content string, line int) []ImportSpec {
	var results []ImportSpec
	quoteRe := regexp.MustCompile(`["'<]([^"'>]+)[">]`)
	matches := quoteRe.FindAllStringSubmatch(content, -1)
	for _, m := range matches {
		if len(m) > 1 {
			target := strings.TrimSpace(m[1])
			if target != "" {
				results = append(results, ImportSpec{
					Path: filepath.ToSlash(target),
					Line: line,
				})
			}
		}
	}
	return results
}

