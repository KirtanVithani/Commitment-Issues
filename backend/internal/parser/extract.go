package parser

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	sitter "github.com/smacker/go-tree-sitter"
)

// nodeRole tells the extractor what to do with a grammar node.
type nodeRole uint8

const (
	roleNone nodeRole = iota
	roleFunction
	roleMethod
	roleSingletonMethod
	roleConstructor
	roleClass
	roleInterface
	roleStruct
	roleClassSpecifier
	roleEnum
	roleTrait
	roleGoType
	roleRustImpl
	roleRubyModule
	roleNamespace
	roleAssignment
	roleJSDeclaration
	roleGoVar
	roleGoShortVar
	roleRustBinding
	roleField
	roleImport
	roleElement
	roleCall
)

var roleByType = map[string]nodeRole{
	"function_declaration": roleFunction, "function_definition": roleFunction, "function_item": roleFunction,
	"method_declaration": roleMethod, "method_definition": roleMethod, "method": roleMethod,
	"singleton_method":        roleSingletonMethod,
	"constructor_declaration": roleConstructor,
	"class_definition":        roleClass, "class_declaration": roleClass, "class": roleClass,
	"interface_declaration": roleInterface,
	"struct_declaration":    roleStruct, "struct_item": roleStruct, "struct_specifier": roleStruct,
	"class_specifier":  roleClassSpecifier,
	"enum_declaration": roleEnum, "enum_item": roleEnum,
	"trait_declaration": roleTrait, "trait_item": roleTrait,
	"type_declaration":      roleGoType,
	"impl_item":             roleRustImpl,
	"module":                roleRubyModule,
	"namespace_declaration": roleNamespace,
	"assignment":            roleAssignment,
	"lexical_declaration":   roleJSDeclaration, "variable_declaration": roleJSDeclaration,
	"var_declaration": roleGoVar, "const_declaration": roleGoVar,
	"short_var_declaration": roleGoShortVar,
	"let_declaration":       roleRustBinding, "const_item": roleRustBinding, "static_item": roleRustBinding,
	"field_declaration": roleField, "local_variable_declaration": roleField,
	"import_statement": roleImport, "import_from_statement": roleImport, "import_declaration": roleImport,
	"preproc_include": roleImport, "using_directive": roleImport, "use_declaration": roleImport,
	"namespace_use_declaration": roleImport,
	"element":                   roleElement,
	"call_expression":           roleCall, "call": roleCall, "method_invocation": roleCall,
	"invocation_expression": roleCall, "function_call_expression": roleCall,
}

// grammar finds declarations and calls with one tree-sitter query, so the walk happens in C
// and only the nodes that matter cross into Go.
type grammar struct {
	query *sitter.Query
	roles []nodeRole
}

var grammars sync.Map

// grammarFor builds each grammar once, even when several files of a language are parsed at the same time.
func grammarFor(name string, lang *sitter.Language) (*grammar, error) {
	build, ok := grammars.Load(name)
	if !ok {
		build, _ = grammars.LoadOrStore(name, sync.OnceValues(func() (*grammar, error) { return newGrammar(name, lang) }))
	}
	return build.(func() (*grammar, error))()
}

func newGrammar(name string, lang *sitter.Language) (*grammar, error) {
	g := &grammar{roles: make([]nodeRole, lang.SymbolCount())}
	var pattern strings.Builder
	seen := make(map[string]bool)
	for i := range g.roles {
		symbol := sitter.Symbol(i)
		if lang.SymbolType(symbol) != sitter.SymbolTypeRegular {
			continue
		}
		nodeType := lang.SymbolName(symbol)
		role := roleByType[nodeType]
		if role == roleNone || role == roleRubyModule && name != "ruby" || role == roleElement && name != "html" {
			continue
		}
		g.roles[i] = role
		if !seen[nodeType] {
			seen[nodeType] = true
			pattern.WriteString("(" + nodeType + ") @n\n")
		}
	}
	if pattern.Len() > 0 {
		query, err := sitter.NewQuery([]byte(pattern.String()), lang)
		if err != nil {
			return nil, fmt.Errorf("build %s symbol query: %w", name, err)
		}
		g.query = query
	}
	return g, nil
}

const noFunction = -1

type extractor struct {
	source string
	lang   string
	out    *ASTContext
	calls  []map[string]struct{}
	frames []frame
	// quietUntil marks the end of a plain variable's value: calls inside it count, declarations do not.
	quietUntil uint32
}

// frame is the scope and enclosing function that apply until a byte offset.
type frame struct {
	start, end uint32
	scope      string
	function   int
}

type hit struct {
	node       *sitter.Node
	role       nodeRole
	start, end uint32
}

func (e *extractor) text(n *sitter.Node) string {
	return e.source[n.StartByte():n.EndByte()]
}

func (e *extractor) run(root *sitter.Node, g *grammar) {
	if g.query == nil {
		return
	}
	cursor := sitter.NewQueryCursor()
	defer cursor.Close()
	cursor.Exec(g.query, root)
	var hits []hit
	for {
		match, ok := cursor.NextMatch()
		if !ok {
			break
		}
		for _, capture := range match.Captures {
			node := capture.Node
			if symbol := int(node.Symbol()); symbol < len(g.roles) && g.roles[symbol] != roleNone {
				hits = append(hits, hit{node, g.roles[symbol], node.StartByte(), node.EndByte()})
			}
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		if a.start != b.start {
			return cmp.Compare(a.start, b.start)
		}
		return cmp.Compare(b.end, a.end)
	})

	e.frames = append(e.frames, frame{end: math.MaxUint32, function: noFunction})
	for _, h := range hits {
		for len(e.frames) > 1 && e.frames[len(e.frames)-1].end <= h.start {
			e.frames = e.frames[:len(e.frames)-1]
		}
		current := e.currentFrame(h.start)
		if h.start < e.quietUntil && h.role != roleCall {
			continue
		}
		if h.role == roleJSDeclaration {
			e.jsDeclaration(h.node, current.scope)
			continue
		}
		scope, function := e.visit(h.node, h.role, current.scope, current.function)
		if scope != current.scope || function != current.function {
			e.frames = append(e.frames, frame{h.start, h.end, scope, function})
		}
	}
}

// currentFrame skips frames that begin later: one statement can declare several functions.
func (e *extractor) currentFrame(offset uint32) frame {
	for i := len(e.frames) - 1; i > 0; i-- {
		if e.frames[i].start <= offset && offset < e.frames[i].end {
			return e.frames[i]
		}
	}
	return e.frames[0]
}

func (e *extractor) addFunction(node *sitter.Node, name, kind, scope string, withSignature bool) int {
	el := CodeElement{
		Name: name, Kind: kind, Scope: scope,
		Line: startLine(node), EndLine: endLine(node), Content: e.text(node),
	}
	if withSignature {
		el.Signature = e.signature(node)
	}
	e.out.Functions = append(e.out.Functions, el)
	return len(e.out.Functions) - 1
}

func (e *extractor) addVariable(name, scope, content string, line, end int) {
	e.out.Variables = append(e.out.Variables, CodeElement{
		Name: name, Kind: "Variable", Scope: scope, Line: line, EndLine: end, Content: content,
	})
}

// visit records the declaration at node and returns the scope and enclosing function for its children.
func (e *extractor) visit(node *sitter.Node, role nodeRole, scope string, function int) (string, int) {
	switch role {
	case roleFunction:
		if name := e.functionName(node); name != "" {
			kind := "Function"
			if scope != "" && (e.lang == "python" || e.lang == "rust" || e.lang == "php") {
				kind = "Method"
			}
			return joinScope(scope, name), e.addFunction(node, name, kind, scope, true)
		}

	case roleMethod:
		nameNode := node.ChildByFieldName("name")
		if nameNode == nil {
			break
		}
		name := e.text(nameNode)
		kind := "Method"
		if name == "constructor" {
			kind = "Constructor"
		}
		methodScope := scope
		if e.lang == "go" {
			if receiver := node.ChildByFieldName("receiver"); receiver != nil {
				if t := receiverType(e.text(receiver)); t != "" {
					methodScope = t
				}
			}
		}
		return joinScope(methodScope, name), e.addFunction(node, name, kind, methodScope, true)

	case roleSingletonMethod, roleConstructor:
		if name := e.nameOf(node); name != "" {
			kind := "Method"
			if role == roleConstructor {
				kind = "Constructor"
			}
			return joinScope(scope, name), e.addFunction(node, name, kind, scope, true)
		}

	case roleClass, roleClassSpecifier, roleInterface, roleStruct, roleEnum, roleTrait, roleRubyModule:
		if name := e.nameOf(node); name != "" {
			e.addFunction(node, name, containerKind[role], scope, false)
			return joinScope(scope, name), function
		}

	case roleGoType:
		eachChild(node, func(child *sitter.Node) {
			if child.Type() != "type_spec" {
				return
			}
			name := e.nameOf(child)
			if name == "" {
				return
			}
			kind := "Type"
			if t := child.ChildByFieldName("type"); t != nil {
				switch t.Type() {
				case "struct_type":
					kind = "Struct"
				case "interface_type":
					kind = "Interface"
				}
			}
			e.addFunction(child, name, kind, scope, false)
		})

	case roleRustImpl:
		if t := node.ChildByFieldName("type"); t != nil {
			return joinScope(scope, e.text(t)), function
		}

	case roleNamespace:
		if name := e.nameOf(node); name != "" {
			return joinScope(scope, name), function
		}

	case roleAssignment:
		if left := node.ChildByFieldName("left"); left != nil {
			if name := e.text(left); name != "" && !strings.ContainsAny(name, ".[") {
				e.addVariable(name, scope, e.text(node), startLine(node), endLine(node))
			}
		}

	case roleGoVar:
		eachChild(node, func(spec *sitter.Node) {
			if t := spec.Type(); t != "var_spec" && t != "const_spec" {
				return
			}
			if name := spec.ChildByFieldName("name"); name != nil {
				e.addVariable(e.text(name), scope, e.text(spec), startLine(name), endLine(spec))
			}
		})

	case roleGoShortVar:
		if left := node.ChildByFieldName("left"); left != nil {
			eachChild(left, func(child *sitter.Node) {
				if child.Type() == "identifier" {
					e.addVariable(e.text(child), scope, e.text(node), startLine(node), endLine(node))
				}
			})
		}

	case roleRustBinding:
		name := node.ChildByFieldName("pattern")
		if name == nil {
			name = node.ChildByFieldName("name")
		}
		if name != nil {
			e.addVariable(e.text(name), scope, e.text(node), startLine(node), endLine(node))
		}

	case roleField:
		eachChild(node, func(child *sitter.Node) {
			if child.Type() != "variable_declarator" {
				return
			}
			if name := child.ChildByFieldName("name"); name != nil {
				e.addVariable(e.text(name), scope, e.text(child), startLine(node), endLine(node))
			}
		})

	case roleImport:
		text := strings.TrimSpace(e.text(node))
		e.out.Imports = append(e.out.Imports, CodeElement{
			Name: text, Kind: "Import", Line: startLine(node), EndLine: endLine(node), Content: text, Scope: scope,
		})

	case roleElement:
		if tag := node.Child(0); tag != nil && tag.Type() == "start_tag" {
			if name := tag.Child(1); name != nil {
				e.addFunction(node, e.text(name), "Element", scope, false)
			}
		}

	case roleCall:
		if function != noFunction {
			e.recordCall(function, e.calleeName(node))
		}
	}
	return scope, function
}

var containerKind = map[nodeRole]string{
	roleClass: "Class", roleClassSpecifier: "Class", roleInterface: "Interface",
	roleStruct: "Struct", roleEnum: "Enum", roleTrait: "Trait", roleRubyModule: "Module",
}

func (e *extractor) jsDeclaration(node *sitter.Node, scope string) {
	eachChild(node, func(child *sitter.Node) {
		if child.Type() != "variable_declarator" {
			return
		}
		nameNode := child.ChildByFieldName("name")
		if nameNode == nil {
			return
		}
		value := child.ChildByFieldName("value")
		content := ""
		if value != nil {
			content = e.text(value)
		}
		switch nameNode.Type() {
		case "identifier":
			name := e.text(nameNode)
			if !isFunctionLike(value) {
				e.addVariable(name, scope, content, startLine(nameNode), endLine(child))
				e.quietUntil = max(e.quietUntil, child.EndByte())
				return
			}
			e.out.Functions = append(e.out.Functions, CodeElement{
				Name: name, Kind: "Function", Scope: scope, Content: content, Signature: e.signature(value),
				Line: startLine(nameNode), EndLine: endLine(child),
			})
			e.frames = append(e.frames, frame{value.StartByte(), value.EndByte(), joinScope(scope, name), len(e.out.Functions) - 1})
		case "array_pattern", "object_pattern":
			e.patternNames(nameNode, scope, content, endLine(node))
			e.quietUntil = max(e.quietUntil, child.EndByte())
		}
	})
}

func (e *extractor) patternNames(node *sitter.Node, scope, content string, end int) {
	eachChild(node, func(child *sitter.Node) {
		switch child.Type() {
		case "identifier", "shorthand_property_identifier_pattern":
			e.addVariable(e.text(child), scope, content, startLine(child), end)
		case "assignment_pattern":
			if left := child.ChildByFieldName("left"); left != nil && left.Type() == "identifier" {
				e.addVariable(e.text(left), scope, content, startLine(left), end)
			}
		case "array_pattern", "object_pattern":
			e.patternNames(child, scope, content, end)
		}
	})
}

func (e *extractor) recordCall(function int, name string) {
	if name == "" {
		return
	}
	for len(e.calls) <= function {
		e.calls = append(e.calls, nil)
	}
	if e.calls[function] == nil {
		e.calls[function] = make(map[string]struct{})
	}
	if _, seen := e.calls[function][name]; seen {
		return
	}
	e.calls[function][name] = struct{}{}
	e.out.Functions[function].Calls = append(e.out.Functions[function].Calls, name)
}

func (e *extractor) functionName(node *sitter.Node) string {
	if name := node.ChildByFieldName("name"); name != nil {
		return e.text(name)
	}
	return e.declaratorName(node.ChildByFieldName("declarator"))
}

func (e *extractor) declaratorName(node *sitter.Node) string {
	if node == nil {
		return ""
	}
	switch node.Type() {
	case "identifier", "field_identifier":
		return e.text(node)
	case "function_declarator", "pointer_declarator", "parenthesized_declarator":
		if inner := node.ChildByFieldName("declarator"); inner != nil {
			return e.declaratorName(inner)
		}
		return e.declaratorName(node.Child(0))
	case "qualified_identifier":
		if name := node.ChildByFieldName("name"); name != nil {
			return e.text(name)
		}
	}
	return ""
}

func (e *extractor) nameOf(node *sitter.Node) string {
	if name := node.ChildByFieldName("name"); name != nil {
		return e.text(name)
	}
	found := ""
	eachChild(node, func(child *sitter.Node) {
		if found != "" {
			return
		}
		switch child.Type() {
		case "identifier", "type_identifier", "constant":
			found = e.text(child)
		}
	})
	return found
}

func (e *extractor) calleeName(node *sitter.Node) string {
	for _, field := range [...]string{"function", "name", "method"} {
		if callee := node.ChildByFieldName(field); callee != nil {
			return strings.TrimSpace(e.text(callee))
		}
	}
	if callee := node.Child(0); callee != nil {
		return strings.TrimSpace(e.text(callee))
	}
	return ""
}

func (e *extractor) signature(node *sitter.Node) string {
	if params := node.ChildByFieldName("parameters"); params != nil {
		return e.text(params)
	}
	return ""
}

func isFunctionLike(node *sitter.Node) bool {
	if node == nil {
		return false
	}
	switch node.Type() {
	case "arrow_function", "function", "function_expression":
		return true
	}
	return false
}

func receiverType(receiver string) string {
	receiver = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(receiver), "("), ")")
	parts := strings.Fields(receiver)
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func joinScope(parent, name string) string {
	switch {
	case parent == "":
		return name
	case name == "":
		return parent
	default:
		return parent + "." + name
	}
}

func startLine(node *sitter.Node) int { return int(node.StartPoint().Row) + 1 }

func endLine(node *sitter.Node) int { return int(node.EndPoint().Row) + 1 }

// eachChild uses a cursor because Node.Child(i) rescans from the first child on every call.
func eachChild(node *sitter.Node, visit func(*sitter.Node)) {
	cursor := sitter.NewTreeCursor(node)
	defer cursor.Close()
	if !cursor.GoToFirstChild() {
		return
	}
	for {
		visit(cursor.CurrentNode())
		if !cursor.GoToNextSibling() {
			return
		}
	}
}

const maxDiagnostics = 50

func collectDiagnostics(node *sitter.Node, source string, out *[]Diagnostic) {
	if node == nil || len(*out) >= maxDiagnostics || !(node.HasError() || node.IsMissing()) {
		return
	}
	position := node.StartPoint()
	diagnostic := Diagnostic{Line: int(position.Row) + 1, Column: int(position.Column) + 1, Severity: "error"}
	switch {
	case node.IsMissing():
		diagnostic.Message = "missing " + node.Type()
		*out = append(*out, diagnostic)
	case node.IsError():
		content := source[node.StartByte():node.EndByte()]
		if len(content) > 40 {
			content = strings.ToValidUTF8(content[:40], "") + "..."
		}
		diagnostic.Message = "syntax error near " + content
		*out = append(*out, diagnostic)
	}
	eachChild(node, func(child *sitter.Node) { collectDiagnostics(child, source, out) })
}
