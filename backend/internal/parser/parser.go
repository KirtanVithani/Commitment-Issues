package parser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"

	"CommitIssues/internal/fileutil"

	sitter "github.com/smacker/go-tree-sitter"
	bash "github.com/smacker/go-tree-sitter/bash"
	c "github.com/smacker/go-tree-sitter/c"
	cpp "github.com/smacker/go-tree-sitter/cpp"
	csharp "github.com/smacker/go-tree-sitter/csharp"
	css "github.com/smacker/go-tree-sitter/css"
	dockerfile "github.com/smacker/go-tree-sitter/dockerfile"
	golang "github.com/smacker/go-tree-sitter/golang"
	html "github.com/smacker/go-tree-sitter/html"
	java "github.com/smacker/go-tree-sitter/java"
	js "github.com/smacker/go-tree-sitter/javascript"
	kotlin "github.com/smacker/go-tree-sitter/kotlin"
	php "github.com/smacker/go-tree-sitter/php"
	py "github.com/smacker/go-tree-sitter/python"
	ruby "github.com/smacker/go-tree-sitter/ruby"
	rust "github.com/smacker/go-tree-sitter/rust"
	swift "github.com/smacker/go-tree-sitter/swift"
	toml "github.com/smacker/go-tree-sitter/toml"
	tsx "github.com/smacker/go-tree-sitter/typescript/tsx"
	typescript "github.com/smacker/go-tree-sitter/typescript/typescript"
	yaml "github.com/smacker/go-tree-sitter/yaml"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

var (
	ErrFileTooLarge = errors.New("file exceeds maximum supported size for AST parsing")
	ErrBinaryFile   = errors.New("file is binary; cannot parse as source code")
)

// Diagnostic represents a syntax error or parser warning located in source text.
type Diagnostic struct {
	Message  string `json:"message"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Severity string `json:"severity"`
}

// CodeElement represents a syntactic declaration: function, class, method, constructor, interface, struct,
// variable, or import.
type CodeElement struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Line      int      `json:"line"`
	EndLine   int      `json:"endLine,omitempty"`
	Content   string   `json:"content"`
	Calls     []string `json:"calls,omitempty"`
	File      string   `json:"file,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	Signature string   `json:"signature,omitempty"`
}

const CurrentParserVersion = "2.0.0"

const CurrentSchemaVersion = "1.0.0"

// ASTContext represents extracted symbols, imports, and parser diagnostics from an analyzed file.
type ASTContext struct {
	Functions   []CodeElement `json:"functions"`
	Variables   []CodeElement `json:"variables"`
	Imports     []CodeElement `json:"imports,omitempty"`
	Language    string        `json:"language,omitempty"`
	ParserName  string        `json:"parserName,omitempty"`
	ParserVer   string        `json:"parserVersion,omitempty"`
	Diagnostics []Diagnostic  `json:"diagnostics,omitempty"`
	ContentHash string        `json:"contentHash,omitempty"`
}

// Clone returns a deep copy of ASTContext to guarantee caller immutability.
func (ctx ASTContext) Clone() ASTContext {
	out := ctx
	if ctx.Functions != nil {
		out.Functions = make([]CodeElement, len(ctx.Functions))
		for i, fn := range ctx.Functions {
			out.Functions[i] = fn
			if fn.Calls != nil {
				out.Functions[i].Calls = append([]string(nil), fn.Calls...)
			}
		}
	}
	if ctx.Variables != nil {
		out.Variables = make([]CodeElement, len(ctx.Variables))
		for i, v := range ctx.Variables {
			out.Variables[i] = v
			if v.Calls != nil {
				out.Variables[i].Calls = append([]string(nil), v.Calls...)
			}
		}
	}
	if ctx.Imports != nil {
		out.Imports = make([]CodeElement, len(ctx.Imports))
		for i, imp := range ctx.Imports {
			out.Imports[i] = imp
			if imp.Calls != nil {
				out.Imports[i].Calls = append([]string(nil), imp.Calls...)
			}
		}
	}
	if ctx.Diagnostics != nil {
		out.Diagnostics = make([]Diagnostic, len(ctx.Diagnostics))
		copy(out.Diagnostics, ctx.Diagnostics)
	}
	return out
}

// NormalizeUTF8 strips a byte-order mark, decoding UTF-16 when the mark says so.
func NormalizeUTF8(input []byte) []byte {
	if len(input) == 0 || (input[0] != 0xEF && input[0] != 0xFE && input[0] != 0xFF) {
		return input
	}
	reader := transform.NewReader(bytes.NewReader(input), unicode.BOMOverride(transform.Nop))
	if out, err := io.ReadAll(reader); err == nil {
		return out
	}
	return input
}

// GetLanguageName returns the canonical language name for filename, or "" if unsupported.
func GetLanguageName(filename string) string {
	base := strings.ToLower(filepath.Base(filename))
	if base == "dockerfile" || base == "containerfile" {
		return "dockerfile"
	}
	ext := strings.ToLower(filepath.Ext(filename))
	return languageByExtension()[ext]
}

var languageByExtension = sync.OnceValue(func() map[string]string {
	index := make(map[string]string)
	for name, info := range LanguageRegistry {
		for _, ext := range info.FileExtensions {
			index[ext] = name
		}
	}
	return index
})

// IsSupportedLanguage reports whether filename has a supported grammar parser.
func IsSupportedLanguage(filename string) bool {
	return GetLanguageForFile(filename) != nil
}

// GetLanguageForFile returns the Tree-Sitter language grammar for filename, or nil if unsupported.
func GetLanguageForFile(filename string) *sitter.Language {
	name := GetLanguageName(filename)
	switch name {
	case "python":
		return py.GetLanguage()
	case "go":
		return golang.GetLanguage()
	case "javascript":
		return js.GetLanguage()
	case "typescript":
		return typescript.GetLanguage()
	case "tsx":
		return tsx.GetLanguage()
	case "java":
		return java.GetLanguage()
	case "c":
		return c.GetLanguage()
	case "cpp":
		return cpp.GetLanguage()
	case "csharp":
		return csharp.GetLanguage()
	case "php":
		return php.GetLanguage()
	case "ruby":
		return ruby.GetLanguage()
	case "rust":
		return rust.GetLanguage()
	case "html":
		return html.GetLanguage()
	case "kotlin":
		return kotlin.GetLanguage()
	case "swift":
		return swift.GetLanguage()
	case "bash":
		return bash.GetLanguage()
	case "toml":
		return toml.GetLanguage()
	case "yaml":
		return yaml.GetLanguage()
	case "css":
		return css.GetLanguage()
	case "dockerfile":
		return dockerfile.GetLanguage()
	default:
		return nil
	}
}

// ParseAndCheckSyntax parses source using the grammar for filename.
func ParseAndCheckSyntax(filename string, source []byte) error {
	lang := GetLanguageForFile(filename)
	if lang == nil {
		return nil
	}
	p := sitter.NewParser()
	defer p.Close()
	p.SetLanguage(lang)
	tree, err := p.ParseCtx(context.Background(), nil, NormalizeUTF8(source))
	if err != nil {
		return err
	}
	if tree == nil {
		return fmt.Errorf("failed to parse syntax for %s", filename)
	}
	defer tree.Close()
	root := tree.RootNode()
	if root != nil && root.HasError() {
		return fmt.Errorf("syntax error in %s", filename)
	}
	return nil
}

// HashSource returns the hex-encoded SHA-256 hash of normalized source bytes.
func HashSource(source []byte) string {
	sum := sha256.Sum256(NormalizeUTF8(source))
	return hex.EncodeToString(sum[:])
}

// ParseAndExtract parses source using the grammar for filename, running file-size and binary safeguards
// first.
func ParseAndExtract(filename string, source []byte) (ASTContext, error) {
	contentHash := HashSource(source)
	if len(source) > fileutil.MaxFileSize {
		return ASTContext{
			Language:    "unsupported",
			ContentHash: contentHash,
			Diagnostics: []Diagnostic{{
				Message:  fmt.Sprintf("file exceeds maximum supported size (%d bytes)", fileutil.MaxFileSize),
				Severity: "error",
			}},
		}, ErrFileTooLarge
	}
	if fileutil.IsBinaryContent(source) {
		return ASTContext{
			Language:    "unsupported",
			ContentHash: contentHash,
			Diagnostics: []Diagnostic{{
				Message:  "binary file detected; parsing skipped",
				Severity: "error",
			}},
		}, ErrBinaryFile
	}

	lang := GetLanguageForFile(filename)
	langName := GetLanguageName(filename)
	if lang == nil {
		return ASTContext{
			Language:    "unsupported",
			ContentHash: contentHash,
			Diagnostics: []Diagnostic{{
				Message:  fmt.Sprintf("unsupported file extension %q; text fallback applied", filepath.Ext(filename)),
				Severity: "warning",
			}},
		}, nil
	}

	cleanSource := NormalizeUTF8(source)
	p := sitter.NewParser()
	defer p.Close()
	p.SetLanguage(lang)
	tree, err := p.ParseCtx(context.Background(), nil, cleanSource)
	if err != nil {
		return ASTContext{
			Language:    langName,
			ContentHash: contentHash,
			Diagnostics: []Diagnostic{{
				Message:  fmt.Sprintf("parser failed: %v", err),
				Severity: "error",
			}},
		}, err
	}
	if tree == nil {
		return ASTContext{
			Language:    langName,
			ContentHash: contentHash,
			Diagnostics: []Diagnostic{{
				Message:  "failed to generate parse tree",
				Severity: "error",
			}},
		}, fmt.Errorf("failed to parse syntax for %s", filename)
	}

	ctx := ASTContext{
		Functions:   make([]CodeElement, 0),
		Variables:   make([]CodeElement, 0),
		Imports:     make([]CodeElement, 0),
		Language:    langName,
		ParserName:  "tree-sitter-" + langName,
		ParserVer:   CurrentParserVersion,
		ContentHash: contentHash,
	}

	defer tree.Close()

	text := string(cleanSource)
	g, err := grammarFor(langName, lang)
	if err != nil {
		return ctx, err
	}
	extract := &extractor{source: text, lang: langName, out: &ctx}
	extract.run(tree.RootNode(), g)
	for _, elements := range [][]CodeElement{ctx.Functions, ctx.Variables, ctx.Imports} {
		for i := range elements {
			elements[i].File = filename
		}
	}
	collectDiagnostics(tree.RootNode(), text, &ctx.Diagnostics)
	return ctx, nil
}
