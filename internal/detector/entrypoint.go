package detector

import (
	"strings"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/parser"
)

// EntryPointDetector identifies code that is an application entry point.
type EntryPointDetector struct {
	patterns []EntryPointPattern
}

// EntryPointPattern describes a user-configured entry point rule.
type EntryPointPattern struct {
	Kind  string // "method_signature" or "annotation"
	Value string
}

// NewEntryPointDetector creates a detector from config.
func NewEntryPointDetector(cfg *config.Config) *EntryPointDetector {
	patterns := buildBuiltInPatterns()

	// Merge user-defined entry_points from config
	for _, ep := range cfg.EntryPoints {
		pattern := parseEntryPointPattern(ep)
		if pattern.Kind != "" {
			patterns = append(patterns, pattern)
		}
	}

	return &EntryPointDetector{patterns: patterns}
}

// buildBuiltInPatterns creates the default entry point patterns.
func buildBuiltInPatterns() []EntryPointPattern {
	return []EntryPointPattern{
		// @SpringBootApplication class
		{Kind: "annotation", Value: "SpringBootApplication"},
		// @Controller / @RestController classes
		{Kind: "annotation", Value: "Controller"},
		{Kind: "annotation", Value: "RestController"},
		// @Test / @ParameterizedTest methods
		{Kind: "annotation", Value: "Test"},
		{Kind: "annotation", Value: "ParameterizedTest"},
		// @RequestMapping / @GetMapping / @PostMapping / @PutMapping / @DeleteMapping / @PatchMapping
		{Kind: "annotation", Value: "RequestMapping"},
		{Kind: "annotation", Value: "GetMapping"},
		{Kind: "annotation", Value: "PostMapping"},
		{Kind: "annotation", Value: "PutMapping"},
		{Kind: "annotation", Value: "DeleteMapping"},
		{Kind: "annotation", Value: "PatchMapping"},
		// @Scheduled methods
		{Kind: "annotation", Value: "Scheduled"},
		// @EventListener methods
		{Kind: "annotation", Value: "EventListener"},
	}
}

// parseEntryPointPattern parses a user-defined entry point string into a pattern.
// Formats:
//   - "@AnnotationName" → annotation pattern
//   - "methodName" or "ClassName.methodName" → method signature pattern (exact match)
//   - "*.main(String[])" → method signature pattern (wildcard)
func parseEntryPointPattern(ep string) EntryPointPattern {
	ep = strings.TrimSpace(ep)
	if ep == "" {
		return EntryPointPattern{}
	}

	// Annotation pattern: starts with @
	if strings.HasPrefix(ep, "@") {
		ann := strings.TrimPrefix(ep, "@")
		// Remove leading @ and return annotation pattern
		return EntryPointPattern{Kind: "annotation", Value: ann}
	}

	// Method signature pattern: contains ( or )
	if strings.Contains(ep, "(") || strings.Contains(ep, ")") {
		return EntryPointPattern{Kind: "method_signature", Value: ep}
	}

	// Simple method name pattern
	return EntryPointPattern{Kind: "method_name", Value: ep}
}

// IsEntryPointClass returns true if the class should be treated as an entry point.
func (d *EntryPointDetector) IsEntryPointClass(class parser.ClassInfo) bool {
	// Check for SpringBootApplication annotation
	if hasAnnotation(class.Annotations, "SpringBootApplication") {
		return true
	}

	// Check for Controller/RestController annotations
	if hasAnnotation(class.Annotations, "Controller") ||
		hasAnnotation(class.Annotations, "RestController") {
		return true
	}

	// Check user-defined annotation patterns
	for _, pattern := range d.patterns {
		if pattern.Kind == "annotation" {
			if hasAnnotation(class.Annotations, pattern.Value) {
				return true
			}
		}
	}

	return false
}

// IsEntryPointMethod returns true if the method should be treated as an entry point.
// The class parameter is provided for context (e.g., checking extends HttpServlet).
func (d *EntryPointDetector) IsEntryPointMethod(class parser.ClassInfo, method parser.MethodInfo) bool {
	// Check for main(String[]) method signature
	if isMainMethod(method) {
		return true
	}

	// Check for @Test / @ParameterizedTest annotations
	if hasAnnotation(method.Annotations, "Test") ||
		hasAnnotation(method.Annotations, "ParameterizedTest") {
		return true
	}

	// Check for Spring MVC annotations
	if hasAnnotation(method.Annotations, "RequestMapping") ||
		hasAnnotation(method.Annotations, "GetMapping") ||
		hasAnnotation(method.Annotations, "PostMapping") ||
		hasAnnotation(method.Annotations, "PutMapping") ||
		hasAnnotation(method.Annotations, "DeleteMapping") ||
		hasAnnotation(method.Annotations, "PatchMapping") {
		return true
	}

	// Check for @Scheduled
	if hasAnnotation(method.Annotations, "Scheduled") {
		return true
	}

	// Check for @EventListener
	if hasAnnotation(method.Annotations, "EventListener") {
		return true
	}

	// Check for Servlet methods (doGet, doPost, service)
	if isServletMethod(method) && classExtendsHttpServlet(class) {
		return true
	}

	// Check user-defined patterns
	for _, pattern := range d.patterns {
		switch pattern.Kind {
		case "annotation":
			if hasAnnotation(method.Annotations, pattern.Value) {
				return true
			}
		case "method_name":
			if method.Name == pattern.Value {
				return true
			}
		case "method_signature":
			if matchesMethodSignature(method, pattern.Value) {
				return true
			}
		}
	}

	return false
}

// hasAnnotation returns true if the annotations list contains an annotation
// that ends with the given name (simple suffix match).
func hasAnnotation(annotations []string, name string) bool {
	for _, ann := range annotations {
		if strings.HasSuffix(ann, name) {
			return true
		}
	}
	return false
}

// hasSkipAnnotation returns true if any annotation in the list matches one of
// the configured skip annotations (suffix match). Used by L1/L2/L3 detectors
// to suppress findings per REQ-CONFIG-002.
func hasSkipAnnotation(annotations []string, skipAnnotations []string) bool {
	if len(skipAnnotations) == 0 {
		return false
	}
	for _, ann := range annotations {
		for _, skip := range skipAnnotations {
			if strings.HasSuffix(ann, skip) {
				return true
			}
		}
	}
	return false
}

// isMainMethod returns true if the method is public static void main(String[] args).
func isMainMethod(method parser.MethodInfo) bool {
	// Must be named "main"
	if method.Name != "main" {
		return false
	}

	// Must have exactly 1 parameter
	if len(method.Params) != 1 {
		return false
	}

	// Parameter type must be String[] or String...
	paramType := method.Params[0].Type
	if !strings.HasSuffix(paramType, "String[]") && !strings.HasSuffix(paramType, "String...") {
		return false
	}

	// Must be void return type
	if method.ReturnType != "void" {
		return false
	}

	// Must be public static
	hasPublic := false
	hasStatic := false
	for _, m := range method.Modifiers {
		if m == "public" {
			hasPublic = true
		}
		if m == "static" {
			hasStatic = true
		}
	}
	return hasPublic && hasStatic
}

// classExtendsHttpServlet returns true if the class extends HttpServlet.
func classExtendsHttpServlet(class parser.ClassInfo) bool {
	extends := class.Extends
	if extends == "" {
		return false
	}
	// Check for HttpServlet or javax.servlet.http.HttpServlet
	return strings.HasSuffix(extends, "HttpServlet")
}

// isServletMethod returns true if the method name is a servlet method.
func isServletMethod(method parser.MethodInfo) bool {
	switch method.Name {
	case "doGet", "doPost", "doPut", "doDelete", "doPatch", "service":
		return true
	}
	return false
}

// matchesMethodSignature checks if a method matches a user-defined signature pattern.
// Supports patterns like:
//   - "*.main(String[])" - wildcard class name
//   - "customMain" - exact method name match
//   - "ClassName.methodName(String)" - exact class and method match
func matchesMethodSignature(method parser.MethodInfo, pattern string) bool {
	// Handle wildcard pattern: *.main(String[])
	if strings.HasPrefix(pattern, "*.") {
		methodSig := extractMethodSignature(pattern[2:])
		if methodSig == nil {
			return false
		}
		return method.Name == methodSig.Name && matchesParamTypes(method.Params, methodSig.Params)
	}

	// Handle ClassName.methodName pattern
	if idx := strings.Index(pattern, "."); idx != -1 {
		_ = pattern[:idx] // className is used for future extension
		methodPart := pattern[idx+1:]
		methodSig := extractMethodSignature(methodPart)
		if methodSig == nil {
			// No parentheses, just method name
			return method.Name == methodPart
		}
		return method.Name == methodSig.Name && matchesParamTypes(method.Params, methodSig.Params)
	}

	// Simple method name pattern (handled elsewhere as "method_name")
	return false
}

// methodSignature represents a parsed method signature.
type methodSignature struct {
	Name   string
	Params []string
}

// extractMethodSignature extracts method name and parameters from a signature string.
// Input: "main(String[])" → returns &methodSignature{Name: "main", Params: ["String[]"]}
func extractMethodSignature(sig string) *methodSignature {
	// Find the opening parenthesis
	idx := strings.Index(sig, "(")
	if idx == -1 {
		return nil
	}

	name := sig[:idx]
	paramsStr := sig[idx+1:]
	// Remove trailing )
	if strings.HasSuffix(paramsStr, ")") {
		paramsStr = paramsStr[:len(paramsStr)-1]
	}

	params := parseParamTypes(paramsStr)
	return &methodSignature{Name: name, Params: params}
}

// parseParamTypes parses comma-separated parameter types.
func parseParamTypes(paramsStr string) []string {
	if strings.TrimSpace(paramsStr) == "" {
		return []string{}
	}
	var params []string
	for _, p := range strings.Split(paramsStr, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			params = append(params, p)
		}
	}
	return params
}

// matchesParamTypes checks if method params match the expected param types.
func matchesParamTypes(methodParams []parser.ParamInfo, expectedTypes []string) bool {
	if len(methodParams) != len(expectedTypes) {
		return false
	}
	for i, ep := range expectedTypes {
		mp := methodParams[i].Type
		// Handle array types: String[] matches String
		if strings.HasSuffix(mp, "[]") && strings.TrimSuffix(mp, "[]") == ep {
			continue
		}
		if strings.HasSuffix(mp, "...") && strings.TrimSuffix(mp, "...") == ep {
			continue
		}
		if mp != ep {
			return false
		}
	}
	return true
}
