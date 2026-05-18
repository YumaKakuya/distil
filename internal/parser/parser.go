package parser

import (
	"context"
	"fmt"
	"os"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/java"
)

// ParamInfo represents a method parameter.
type ParamInfo struct {
	Name string
	Type string
}

// ClassInfo represents a parsed class declaration.
type ClassInfo struct {
	Name        string
	Modifiers   []string
	Annotations []string
	Extends     string
	Implements  []string
	OuterClass  string
	Line        int
}

// MethodInfo represents a parsed method or constructor declaration.
type MethodInfo struct {
	Name          string
	ClassName     string
	Modifiers     []string
	Annotations   []string
	ReturnType    string
	Params        []ParamInfo
	IsConstructor bool
	Line          int
}

// FieldInfo represents a parsed field declaration.
type FieldInfo struct {
	Name        string
	ClassName   string
	Type        string
	Modifiers   []string
	Annotations []string
}

// ParsedFile holds the extracted symbols from a Java source file.
type ParsedFile struct {
	Path          string
	Package       string
	Imports       []string
	Classes       []ClassInfo
	Fields        []FieldInfo
	Methods       []MethodInfo
	HasReflection bool
	// Source is the raw source content (retained from ParseFile to avoid re-read).
	// Nil when ParsedFile was constructed manually (e.g. in tests).
	Source []byte
	// Root is the root AST node (retained from ParseFile to avoid re-parse).
	// Nil when ParsedFile was constructed manually or parse failed.
	Root *sitter.Node
}

// ParseFile parses a single Java file and extracts symbols.
func ParseFile(path string) (*ParsedFile, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading file: %w", err)
	}

	lang := java.GetLanguage()
	root, err := sitter.ParseCtx(context.Background(), content, lang)
	if err != nil {
		return nil, fmt.Errorf("parsing file: %w", err)
	}

	if root == nil {
		return nil, fmt.Errorf("parse returned nil root")
	}

	pf := &ParsedFile{Path: path}
	pf.Source = content
	pf.Root = root
	pf.parseRoot(root, content)
	pf.HasReflection = detectReflection(root, content)
	return pf, nil
}

func detectReflection(root *sitter.Node, content []byte) bool {
	var found bool
	var walk func(node *sitter.Node)
	walk = func(node *sitter.Node) {
		if found {
			return
		}
		if node.Type() == "method_invocation" {
			var lastIdentifier string
			hasDot := false
			for i := 0; i < int(node.ChildCount()); i++ {
				child := node.Child(i)
				if child.Type() == "identifier" {
					lastIdentifier = child.Content(content)
				} else if child.Type() == "." {
					hasDot = true
				} else if child.Type() == "argument_list" {
					break
				}
			}
			switch lastIdentifier {
			case "forName", "getMethod", "getDeclaredMethod":
				found = true
				return
			case "invoke":
				if hasDot {
					found = true
					return
				}
			}
		}
		for i := 0; i < int(node.ChildCount()); i++ {
			walk(node.Child(i))
		}
	}
	walk(root)
	return found
}

func (pf *ParsedFile) parseRoot(root *sitter.Node, content []byte) {
	for i := 0; i < int(root.ChildCount()); i++ {
		child := root.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "package_declaration":
			pf.Package = extractDeclarationContent(child, content, "package")
		case "import_declaration":
			imp := extractDeclarationContent(child, content, "import")
			if imp != "" {
				pf.Imports = append(pf.Imports, imp)
			}
		case "class_declaration", "interface_declaration", "enum_declaration",
			"record_declaration", "annotation_type_declaration":
			pf.parseClassDeclaration(child, content, "")
		}
	}
}

func (pf *ParsedFile) parseClassDeclaration(node *sitter.Node, content []byte, outerClass string) {
	className := ""
	modifiers := []string{}
	annotations := []string{}
	extends := ""
	implements := []string{}
	line := int(node.StartPoint().Row) + 1

	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "identifier":
			className = child.Content(content)
		case "modifiers":
			mods, anns := parseModifiers(child, content)
			modifiers = append(modifiers, mods...)
			annotations = append(annotations, anns...)
		case "superclass":
			extends = extractSuperclassName(child, content)
		case "super_interfaces", "extends_interfaces":
			implements = extractTypeList(child, content)
		case "class_body", "interface_body", "enum_body", "record_body":
			if className != "" {
				pf.parseBody(child, className, content)
			}
		}
	}

	if className != "" {
		pf.Classes = append(pf.Classes, ClassInfo{
			Name:        className,
			Modifiers:   modifiers,
			Annotations: annotations,
			Extends:     extends,
			Implements:  implements,
			OuterClass:  outerClass,
			Line:        line,
		})
	}
}

func (pf *ParsedFile) parseBody(bodyNode *sitter.Node, className string, content []byte) {
	for i := 0; i < int(bodyNode.ChildCount()); i++ {
		child := bodyNode.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "method_declaration":
			pf.parseMethodDeclaration(child, className, content, false)
		case "constructor_declaration":
			pf.parseMethodDeclaration(child, className, content, true)
		case "field_declaration":
			fields := parseFieldDeclaration(child, className, content)
			pf.Fields = append(pf.Fields, fields...)
		case "class_declaration", "interface_declaration", "enum_declaration",
			"record_declaration":
			pf.parseClassDeclaration(child, content, className)
		}
	}
}

func (pf *ParsedFile) parseMethodDeclaration(node *sitter.Node, className string, content []byte, isConstructor bool) {
	methodName := ""
	modifiers := []string{}
	annotations := []string{}
	returnType := ""
	params := []ParamInfo{}

	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "identifier":
			methodName = child.Content(content)
		case "modifiers":
			mods, anns := parseModifiers(child, content)
			modifiers = append(modifiers, mods...)
			annotations = append(annotations, anns...)
		case "formal_parameters":
			params = parseFormalParameters(child, content)
		case "void_type", "type_identifier", "integral_type", "floating_point_type",
			"boolean_type", "scoped_type_identifier", "array_type", "generic_type":
			if returnType == "" {
				returnType = child.Content(content)
			}
		}
	}

	if methodName != "" || isConstructor {
		name := methodName
		if isConstructor {
			name = className
		}
		pf.Methods = append(pf.Methods, MethodInfo{
			Name:          name,
			ClassName:     className,
			Modifiers:     modifiers,
			Annotations:   annotations,
			ReturnType:    returnType,
			Params:        params,
			IsConstructor: isConstructor,
			Line:          int(node.StartPoint().Row) + 1,
		})
	}
}

func parseFieldDeclaration(node *sitter.Node, className string, content []byte) []FieldInfo {
	var modifiers []string
	var annotations []string
	var typ string

	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "modifiers":
			mods, anns := parseModifiers(child, content)
			modifiers = append(modifiers, mods...)
			annotations = append(annotations, anns...)
		case "type_identifier", "void_type", "integral_type", "floating_point_type",
			"boolean_type", "scoped_type_identifier", "array_type", "generic_type":
			if typ == "" {
				typ = child.Content(content)
			}
		}
	}

	var fields []FieldInfo
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil || child.Type() != "variable_declarator" {
			continue
		}
		name := ""
		for j := 0; j < int(child.ChildCount()); j++ {
			sub := child.Child(j)
			if sub == nil {
				continue
			}
			if sub.Type() == "identifier" {
				name = sub.Content(content)
				break
			}
		}
		if name != "" {
			fields = append(fields, FieldInfo{
				Name:        name,
				ClassName:   className,
				Type:        typ,
				Modifiers:   modifiers,
				Annotations: annotations,
			})
		}
	}
	return fields
}

func parseModifiers(node *sitter.Node, content []byte) (modifiers []string, annotations []string) {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "marker_annotation":
			ann := extractAnnotationName(child, content)
			if ann != "" {
				annotations = append(annotations, ann)
			}
		case "annotation":
			ann := extractAnnotationName(child, content)
			if ann != "" {
				annotations = append(annotations, ann)
			}
		case "public", "private", "protected", "static", "final", "abstract",
			"synchronized", "volatile", "transient", "native", "strictfp":
			modifiers = append(modifiers, child.Type())
		}
	}
	return modifiers, annotations
}

func extractAnnotationName(node *sitter.Node, content []byte) string {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		if child.Type() == "identifier" || child.Type() == "type_identifier" {
			return child.Content(content)
		}
	}
	return ""
}

func parseFormalParameters(node *sitter.Node, content []byte) []ParamInfo {
	var params []ParamInfo
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "formal_parameter":
			param := parseFormalParameter(child, content)
			if param.Name != "" {
				params = append(params, param)
			}
		case "spread_parameter":
			param := parseFormalParameter(child, content)
			if param.Name != "" {
				param.Type = param.Type + "..."
				params = append(params, param)
			}
		}
	}
	return params
}

func parseFormalParameter(node *sitter.Node, content []byte) ParamInfo {
	var name, typ string
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "identifier":
			name = child.Content(content)
		case "type_identifier", "void_type", "integral_type", "floating_point_type",
			"boolean_type", "scoped_type_identifier", "array_type":
			if typ == "" {
				typ = child.Content(content)
			}
		case "variable_declarator":
			for j := 0; j < int(child.ChildCount()); j++ {
				sub := child.Child(j)
				if sub != nil && sub.Type() == "identifier" {
					name = sub.Content(content)
					break
				}
			}
		}
	}
	return ParamInfo{Name: name, Type: typ}
}

// extractDeclarationContent returns the text between the keyword and the trailing semicolon.
func extractDeclarationContent(node *sitter.Node, content []byte, keyword string) string {
	text := strings.TrimSpace(node.Content(content))
	// Remove trailing semicolon
	text = strings.TrimSuffix(text, ";")
	// Remove keyword prefix
	text = strings.TrimPrefix(text, keyword)
	text = strings.TrimSpace(text)
	return text
}

// extractSuperclassName extracts the superclass name from a superclass node.
func extractSuperclassName(node *sitter.Node, content []byte) string {
	// superclass node structure: (superclass "extends" type_identifier)
	// We need to find the type_identifier or scoped_type_identifier child
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Type() {
		case "type_identifier", "scoped_type_identifier":
			return child.Content(content)
		}
	}
	return ""
}

// extractTypeList extracts type identifiers from a type_list node.
func extractTypeList(node *sitter.Node, content []byte) []string {
	var result []string
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		if child.Type() == "type_list" {
			for j := 0; j < int(child.ChildCount()); j++ {
				typeChild := child.Child(j)
				if typeChild == nil {
					continue
				}
				switch typeChild.Type() {
				case "type_identifier", "scoped_type_identifier":
					result = append(result, typeChild.Content(content))
				case "generic_type":
					// Extract base type from generics, e.g. JpaRepository<Foo,Bar> → "JpaRepository"
					for k := 0; k < int(typeChild.ChildCount()); k++ {
						gc := typeChild.Child(k)
						if gc != nil && (gc.Type() == "type_identifier" || gc.Type() == "scoped_type_identifier") {
							result = append(result, gc.Content(content))
							break
						}
					}
				}
			}
		}
	}
	return result
}
