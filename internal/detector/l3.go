package detector

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/graph"
	"github.com/YumaKakuya/distil/internal/parser"
	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/java"
)

// L3Finding represents a detected unused method.
type L3Finding struct {
	File       string
	Line       int
	Symbol     string
	Confidence int
	Reason     string
	Modifiers  []string
}

// L3Detector detects unused methods.
type L3Detector struct {
	files           []*parser.ParsedFile
	callGraph       *graph.CallGraph
	symbolGraph     *graph.SymbolGraph
	entryPoints     *EntryPointDetector
	fileContent     map[string]string
	methodsByFQN    map[string]methodDef
	methodsByName   map[string][]methodDef
	overloadCounts  map[string]int
	allCallSites    []callSite
	callsByName     map[string][]*callSite
	reflectedNames  map[string]bool
	frameworks      config.FrameworkConfig
	skipAnnotations []string
}

type methodDef struct {
	pf     *parser.ParsedFile
	class  parser.ClassInfo
	method parser.MethodInfo
	fqn    string
}

type callSite struct {
	calleeName   string
	argCount     int
	callType     string
	sourceFile   string
	sourcePkg    string
	callerFQN    string
	receiverType string
}

// SetSkipAnnotations sets the skip annotations list for dead-code suppression (REQ-CONFIG-002).
func (d *L3Detector) SetSkipAnnotations(skip []string) {
	d.skipAnnotations = skip
}

// NewL3Detector creates an L3 detector from parsed files, symbol graph, and entry point detector.
func NewL3Detector(files []*parser.ParsedFile, symbolGraph *graph.SymbolGraph, entryPoints *EntryPointDetector, frameworks config.FrameworkConfig) *L3Detector {
	d := &L3Detector{
		files:          files,
		symbolGraph:    symbolGraph,
		entryPoints:    entryPoints,
		fileContent:    make(map[string]string),
		methodsByFQN:   make(map[string]methodDef),
		methodsByName:  make(map[string][]methodDef),
		overloadCounts: make(map[string]int),
		reflectedNames: make(map[string]bool),
		frameworks:     frameworks,
	}

	for _, pf := range files {
		if len(pf.Source) > 0 {
			d.fileContent[pf.Path] = string(pf.Source)
		} else {
			content, err := os.ReadFile(pf.Path)
			if err == nil {
				d.fileContent[pf.Path] = string(content)
			}
		}
	}

	// Inject Lombok-generated methods before building the method registry.
	if d.frameworks.Lombok {
		for _, pf := range files {
			fieldMap := make(map[string][]parser.FieldInfo)
			for _, f := range pf.Fields {
				fieldMap[f.ClassName] = append(fieldMap[f.ClassName], f)
			}
			ld := &LombokDetector{}
			for _, c := range pf.Classes {
				fields := fieldMap[c.Name]
				generated := ld.DetectGeneratedMethods(c, fields)
				pf.Methods = append(pf.Methods, generated...)
			}
		}
	}

	d.buildMethodRegistry()
	d.allCallSites = d.extractAllCallSites()

	// Build callsByName index for O(1) lookup by callee name.
	d.callsByName = make(map[string][]*callSite)
	for i := range d.allCallSites {
		call := &d.allCallSites[i]
		d.callsByName[call.calleeName] = append(d.callsByName[call.calleeName], call)
	}

	d.buildReflectedNames()
	d.callGraph = d.buildCallGraph()

	return d
}

func (d *L3Detector) buildMethodRegistry() {
	for _, pf := range d.files {
		classMap := make(map[string]parser.ClassInfo)
		for _, c := range pf.Classes {
			classMap[c.Name] = c
		}
		for _, m := range pf.Methods {
			class, ok := classMap[m.ClassName]
			if !ok {
				continue
			}
			fqn := buildMethodFQN(pf.Package, class.Name, m)
			def := methodDef{
				pf:     pf,
				class:  class,
				method: m,
				fqn:    fqn,
			}
			d.methodsByFQN[fqn] = def
			d.methodsByName[m.Name] = append(d.methodsByName[m.Name], def)
			d.overloadCounts[class.Name+"#"+m.Name]++
		}
	}
}

func buildMethodFQN(pkg, className string, method parser.MethodInfo) string {
	paramTypes := make([]string, len(method.Params))
	for i, p := range method.Params {
		paramTypes[i] = p.Type
	}
	return fmt.Sprintf("%s.%s#%s(%s)", pkg, className, method.Name, strings.Join(paramTypes, ","))
}

func (d *L3Detector) extractAllCallSites() []callSite {
	var all []callSite
	for _, pf := range d.files {
		all = append(all, d.extractCallsFromFile(pf)...)
		all = append(all, d.extractStringBasedCalls(pf)...)
	}
	return all
}

func (d *L3Detector) extractCallsFromFile(pf *parser.ParsedFile) []callSite {
	contentStr := d.fileContent[pf.Path]
	if contentStr == "" {
		return nil
	}
	content := []byte(contentStr)

	var root *sitter.Node
	if pf.Root != nil {
		root = pf.Root
	} else {
		// Fallback: re-parse for manually constructed ParsedFile (e.g. in tests)
		lang := java.GetLanguage()
		var err error
		root, err = sitter.ParseCtx(context.Background(), content, lang)
		if err != nil {
			return nil
		}
	}

	classMap := make(map[string]parser.ClassInfo)
	for _, c := range pf.Classes {
		classMap[c.Name] = c
	}

	var calls []callSite
	var currentMethodFQN string
	var currentClassName string

	var walk func(node *sitter.Node)
	walk = func(node *sitter.Node) {
		if node == nil {
			return
		}

		switch node.Type() {
		case "method_declaration", "constructor_declaration":
			savedFQN := currentMethodFQN
			savedClass := currentClassName
			methodName := ""
			for i := 0; i < int(node.ChildCount()); i++ {
				child := node.Child(i)
				if child.Type() == "identifier" {
					methodName = child.Content(content)
					break
				}
			}
			for _, m := range pf.Methods {
				if m.Name == methodName || (m.IsConstructor && methodName == m.ClassName) {
					if class, ok := classMap[m.ClassName]; ok {
						currentMethodFQN = buildMethodFQN(pf.Package, class.Name, m)
						currentClassName = class.Name
					}
					break
				}
			}
			for i := 0; i < int(node.ChildCount()); i++ {
				walk(node.Child(i))
			}
			currentMethodFQN = savedFQN
			currentClassName = savedClass
			return

		case "method_invocation":
			callee := extractMethodInvocationName(node, content)
			argCount := countArguments(node, content)
			receiver, hasReceiver := extractReceiver(node, content)
			callType := "direct"
			if receiver == "this" || !hasReceiver {
				receiver = currentClassName
			}
			if receiver == "super" {
				callType = "super"
				// Resolve super to superclass name
				for _, c := range pf.Classes {
					if c.Name == currentClassName {
						receiver = c.Extends
						break
					}
				}
			}
			if callee != "" {
				calls = append(calls, callSite{
					calleeName:   callee,
					argCount:     argCount,
					callType:     callType,
					sourceFile:   pf.Path,
					sourcePkg:    pf.Package,
					callerFQN:    currentMethodFQN,
					receiverType: receiver,
				})
			}

		case "object_creation_expression":
			className := extractObjectCreationClassName(node, content)
			argCount := countArguments(node, content)
			if className != "" {
				calls = append(calls, callSite{
					calleeName: className,
					argCount:   argCount,
					callType:   "constructor",
					sourceFile: pf.Path,
					sourcePkg:  pf.Package,
					callerFQN:  currentMethodFQN,
				})
			}

		case "super_method_invocation":
			methodName := extractSuperMethodName(node, content)
			argCount := countArguments(node, content)
			// Determine superclass for receiver constraint
			superClass := ""
			if currentClassName != "" {
				for _, c := range pf.Classes {
					if c.Name == currentClassName {
						superClass = c.Extends
						break
					}
				}
			}
			if methodName != "" {
				calls = append(calls, callSite{
					calleeName:   methodName,
					argCount:     argCount,
					callType:     "super",
					sourceFile:   pf.Path,
					sourcePkg:    pf.Package,
					callerFQN:    currentMethodFQN,
					receiverType: superClass,
				})
			}
		}

		for i := 0; i < int(node.ChildCount()); i++ {
			walk(node.Child(i))
		}
	}

	walk(root)
	return calls
}

func extractMethodInvocationName(node *sitter.Node, content []byte) string {
	var lastIdentifier string
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "identifier" {
			lastIdentifier = child.Content(content)
		} else if child.Type() == "argument_list" {
			return lastIdentifier
		}
	}
	return lastIdentifier
}

func extractReceiver(node *sitter.Node, content []byte) (string, bool) {
	var lastDotIndex int = -1
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "." {
			lastDotIndex = i
		}
	}
	if lastDotIndex <= 0 {
		return "", false
	}
	receiverNode := node.Child(lastDotIndex - 1)
	switch receiverNode.Type() {
	case "this":
		return "this", true
	case "super":
		return "super", true
	case "identifier":
		return receiverNode.Content(content), true
	case "field_access":
		for i := 0; i < int(receiverNode.ChildCount()); i++ {
			child := receiverNode.Child(i)
			if child.Type() == "identifier" {
				return child.Content(content), true
			}
		}
		return "", true
	case "object_creation_expression":
		return extractObjectCreationClassName(receiverNode, content), true
	case "method_invocation":
		return "", true
	default:
		return "", true
	}
}

func extractObjectCreationClassName(node *sitter.Node, content []byte) string {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "type_identifier" || child.Type() == "scoped_type_identifier" {
			return child.Content(content)
		}
	}
	return ""
}

func extractSuperMethodName(node *sitter.Node, content []byte) string {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "identifier" {
			return child.Content(content)
		}
	}
	return ""
}

func countArguments(node *sitter.Node, content []byte) int {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "argument_list" {
			count := 0
			for j := 0; j < int(child.ChildCount()); j++ {
				arg := child.Child(j)
				t := arg.Type()
				if t != "(" && t != ")" && t != "," {
					count++
				}
			}
			return count
		}
	}
	return 0
}

// isIdentChar returns true if the rune is valid in a Java identifier.
func isIdentChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '$'
}

// extractWordAfter extracts the Java identifier starting at position start in s.
// Handles generic type arguments like ::<String>methodName.
func extractWordAfter(s string, start int) string {
	if start >= len(s) {
		return ""
	}
	i := start
	// Skip whitespace
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	// Skip generic type arguments
	if i < len(s) && s[i] == '<' {
		depth := 1
		i++
		for i < len(s) && depth > 0 {
			switch s[i] {
			case '<':
				depth++
			case '>':
				depth--
			}
			i++
		}
		// Skip whitespace after >
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	// Extract identifier
	startWord := i
	for i < len(s) && isIdentChar(rune(s[i])) {
		i++
	}
	if i > startWord {
		return s[startWord:i]
	}
	return ""
}

// extractWordBefore extracts the trailing Java identifier ending just before position end.
func extractWordBefore(s string, end int) string {
	if end > len(s) {
		end = len(s)
	}
	if end <= 0 {
		return ""
	}
	i := end - 1
	// Skip whitespace
	for i >= 0 && (s[i] == ' ' || s[i] == '\t') {
		i--
	}
	endWord := i + 1
	for i >= 0 && isIdentChar(rune(s[i])) {
		i--
	}
	if i+1 < endWord {
		return s[i+1 : endWord]
	}
	return ""
}

// extractStringBasedCalls scans file content for :: method references and reflection calls.
// Replaces the old O(methods × content) approach with a single O(content) scan.
func (d *L3Detector) extractStringBasedCalls(pf *parser.ParsedFile) []callSite {
	content := d.fileContent[pf.Path]
	if content == "" {
		return nil
	}
	var calls []callSite

	// Single-pass scan for :: method-reference tokens.
	idx := 0
	for {
		pos := strings.Index(content[idx:], "::")
		if pos == -1 {
			break
		}
		absPos := idx + pos

		// Extract class name before :: (needed for constructor ref Foo::new)
		className := extractWordBefore(content, absPos)

		// Extract method name after ::
		methodName := extractWordAfter(content, absPos+2)

		if methodName == "new" {
			// Constructor reference: Foo::new, Foo::<String>new
			if className != "" {
				calls = append(calls, callSite{
					calleeName: className,
					argCount:   -1,
					callType:   "constructor_ref",
					sourceFile: pf.Path,
					sourcePkg:  pf.Package,
				})
			}
		} else if methodName != "" {
			// Method reference: Foo::methodName, this::methodName, etc.
			calls = append(calls, callSite{
				calleeName: methodName,
				argCount:   -1,
				callType:   "method_ref",
				sourceFile: pf.Path,
				sourcePkg:  pf.Package,
			})
		}

		// Advance past the ::
		idx = absPos + 2
		if idx <= absPos {
			idx = absPos + 1 // safety against overflow
		}
	}

	// Reflection: getMethod("name") / getDeclaredMethod("name") — unchanged.
	calls = append(calls, d.extractReflectionCalls(content, pf)...)

	return calls
}

func (d *L3Detector) extractReflectionCalls(content string, pf *parser.ParsedFile) []callSite {
	var calls []callSite
	methods := []string{"getMethod", "getDeclaredMethod"}
	for _, method := range methods {
		search := method + `("`
		idx := 0
		for {
			pos := strings.Index(content[idx:], search)
			if pos == -1 {
				break
			}
			start := idx + pos + len(search)
			end := strings.Index(content[start:], `"`)
			if end == -1 {
				break
			}
			methodName := content[start : start+end]
			if methodName != "" {
				calls = append(calls, callSite{
					calleeName: methodName,
					argCount:   -1,
					callType:   "reflection",
					sourceFile: pf.Path,
					sourcePkg:  pf.Package,
				})
			}
			idx = start + end + 1
		}
	}
	return calls
}

func (d *L3Detector) buildReflectedNames() {
	for _, call := range d.allCallSites {
		if call.callType == "reflection" {
			d.reflectedNames[call.calleeName] = true
		}
	}
}

// buildCallGraph constructs the call graph using indexed lookups instead of O(calls × methods).
func (d *L3Detector) buildCallGraph() *graph.CallGraph {
	cg := graph.NewCallGraph()
	for fqn := range d.methodsByFQN {
		cg.AddMethod(fqn)
	}
	for _, call := range d.allCallSites {
		candidates := d.methodsByName[call.calleeName]
		for _, def := range candidates {
			if d.callMatchesMethod(call, def) {
				caller := call.callerFQN
				if caller == "" {
					caller = "synthetic:" + call.sourceFile
				}
				cg.AddEdge(caller, def.fqn)
			}
		}
	}
	return cg
}

func (d *L3Detector) callMatchesMethod(call callSite, def methodDef) bool {
	if call.callType == "reflection" || call.callType == "method_ref" {
		return call.calleeName == def.method.Name
	}

	if call.callType == "constructor_ref" {
		if !def.method.IsConstructor {
			return false
		}
		return call.calleeName == def.method.ClassName
	}

	if call.callType == "constructor" {
		if !def.method.IsConstructor {
			return false
		}
		return call.calleeName == def.method.ClassName
	}

	// After the constructor check, before "direct or super":
	if call.callType == "super" {
		if call.calleeName != def.method.Name {
			return false
		}
		if call.receiverType == "" {
			// No explicit extends → implicit Object superclass.
			// Only Object methods can be called via super, and those are external.
			return false
		}
		// Constrain to superclass chain
		if !d.isInSuperclassChain(call.receiverType, def.method.ClassName) {
			return false
		}
		// Check overloads via index
		overloads := d.overloadCounts[def.method.ClassName+"#"+def.method.Name]
		if overloads <= 1 {
			return true
		}
		if call.argCount >= 0 && call.argCount != len(def.method.Params) {
			return false
		}
		return true
	}

	// direct
	if call.calleeName != def.method.Name {
		return false
	}

	// Receiver type resolution
	if call.receiverType != "" {
		if isLowercaseFirst(call.receiverType) {
			// Variable receiver: no type inference, be conservative and allow match
		} else {
			// Uppercase receiver: likely class name or static call — require match
			if call.receiverType != def.method.ClassName {
				return false
			}
		}
	}

	// Check overloads via index
	overloads := d.overloadCounts[def.method.ClassName+"#"+def.method.Name]
	if overloads <= 1 {
		return true
	}

	if call.argCount >= 0 && call.argCount != len(def.method.Params) {
		return false
	}
	return true
}

func isLowercaseFirst(s string) bool {
	if s == "" {
		return false
	}
	r := rune(s[0])
	return r >= 'a' && r <= 'z'
}

// Detect returns all unused method findings.
func (d *L3Detector) Detect() []L3Finding {
	var findings []L3Finding

	for fqn, def := range d.methodsByFQN {
		if d.shouldSkip(def) {
			continue
		}

		if d.hasCalls(def) {
			continue
		}

		confidence, reason, modifiers := d.calculateConfidence(def)
		if confidence < 50 {
			continue
		}

		findings = append(findings, L3Finding{
			File:       def.pf.Path,
			Line:       def.method.Line,
			Symbol:     fqn,
			Confidence: confidence,
			Reason:     reason,
			Modifiers:  modifiers,
		})
	}

	return findings
}

func (d *L3Detector) shouldSkip(def methodDef) bool {
	// Skip all methods in test files (src/test/). Test framework/lifecycle/helper
	// methods are not dead production code for v0.1 release-candidate signal.
	if isTestFile(def.pf.Path) {
		return true
	}

	// Skip annotations suppression (REQ-CONFIG-002).
	// Methods or classes annotated with configured skip annotations
	// do not produce dead-code findings.
	if hasSkipAnnotation(def.method.Annotations, d.skipAnnotations) ||
		hasSkipAnnotation(def.class.Annotations, d.skipAnnotations) {
		return true
	}

	// Entry point methods
	if d.entryPoints != nil && d.entryPoints.IsEntryPointMethod(def.class, def.method) {
		return true
	}

	// main(String[])
	if isMainMethod(def.method) {
		return true
	}

	// Skip methods declared in interfaces — interface declarations are contracts
	// and cannot be dead code (REQ-L3-002).
	if d.isInterface(def.class, def.pf.Path) {
		return true
	}

	// Skip abstract methods — abstract declarations are contracts
	// and cannot be dead code (REQ-L3-002).
	if hasModifier(def.method.Modifiers, "abstract") {
		return true
	}

	// JMH annotations — methods annotated with @Benchmark, @Setup, or @TearDown
	// are invoked reflectively by the JMH benchmarking framework.
	if hasAnnotation(def.method.Annotations, "Benchmark") ||
		hasAnnotation(def.method.Annotations, "Setup") ||
		hasAnnotation(def.method.Annotations, "TearDown") {
		return true
	}

	// Jackson reflective annotations — methods annotated with core Jackson
	// method-level annotations are invoked reflectively by Jackson.
	if isJacksonMethod(def.method) {
		return true
	}

	// @Override non-Object methods
	if hasAnnotation(def.method.Annotations, "Override") && !isObjectMethod(def.method.Name) {
		return true
	}

	// Interface/abstract implementation without @Override
	// REQ-SERIAL-001: Serializable special methods (readObject, writeObject,
	// readResolve, writeReplace) bypass the external-interface conservative skip
	// so they reach calculateConfidence where a -20 penalty is applied instead.
	if !(isSerializableClass(def.class) && isSerializationSpecialMethod(def.method)) {
		if d.isInterfaceOrAbstractImplementation(def) {
			return true
		}
	}

	// JPA entity getters/setters and no-args constructors (annotation-driven,
	// always-on so it works even when framework auto-detection misses transitive deps).
	{
		jpa := &JPADetector{}
		if jpa.IsJPAEntity(def.class) && jpa.ShouldSkipMethod(def.class, def.method) {
			return true
		}
	}

	// Spring Data repository interfaces: methods declared in interfaces that extend
	// Repository, JpaRepository, CrudRepository, etc. are implemented by Spring Data at
	// runtime and are never dead code.
	if d.isSpringDataRepoInterface(def) {
		return true
	}

	if d.frameworks.Spring {
		spring := &SpringDetector{}

		// REQ-SPRING-001: @ConfigurationProperties classes are framework-managed
		// for property binding; all methods within them are conservatively skipped.
		if hasAnnotation(def.class.Annotations, "ConfigurationProperties") {
			return true
		}

		if spring.IsSpringBean(def.method) {
			return true
		}
		if spring.IsSpringConditional(def.class, def.method) {
			return true
		}
		if spring.IsSpringAspect(def.class) {
			return true
		}
		if spring.IsSpringAspectMethod(def.method) {
			return true
		}
		// Spring MVC framework-called methods
		if hasAnnotation(def.method.Annotations, "ModelAttribute") ||
			hasAnnotation(def.method.Annotations, "InitBinder") ||
			hasAnnotation(def.method.Annotations, "ExceptionHandler") {
			return true
		}

		// Spring lifecycle callbacks: @PostConstruct, @PreDestroy
		if hasAnnotation(def.method.Annotations, "PostConstruct") ||
			hasAnnotation(def.method.Annotations, "PreDestroy") {
			return true
		}

		// Spring async/event callback annotations: @Async, @EventListener,
		// @TransactionalEventListener — invoked by the Spring event/async
		// infrastructure.
		if hasAnnotation(def.method.Annotations, "Async") ||
			hasAnnotation(def.method.Annotations, "EventListener") ||
			hasAnnotation(def.method.Annotations, "TransactionalEventListener") {
			return true
		}

		// Spring-created constructors (DI): @Controller, @RestController,
		// @Component, @Service, @Repository, @Configuration, @SpringBootApplication
		if def.method.IsConstructor && isSpringManagedClass(def.class) {
			return true
		}

		// Spring Boot Actuator endpoint operations: @ReadOperation, @WriteOperation,
		// @DeleteOperation, @Selector — invoked by the actuator framework (JMX/HTTP).
		if hasAnnotation(def.method.Annotations, "ReadOperation") ||
			hasAnnotation(def.method.Annotations, "WriteOperation") ||
			hasAnnotation(def.method.Annotations, "DeleteOperation") ||
			hasAnnotation(def.method.Annotations, "Selector") {
			return true
		}
	}

	// Constructor annotated with @Builder — Lombok codegen entry point.
	// When @Builder is placed on a constructor, Lombok generates a builder
	// that invokes this constructor at build() time. Direct project calls
	// are consistently undercounted.
	// Also checks raw content for scoped @lombok.Builder which the parser's
	// extractAnnotationName does not extract (scoped_identifier annotation nodes).
	if def.method.IsConstructor && hasAnnotation(def.method.Annotations, "Builder") {
		return true
	}
	if def.method.IsConstructor {
		content := d.fileContent[def.pf.Path]
		if strings.Contains(content, "@lombok.Builder") {
			return true
		}
	}

	// Private no-arg constructor in utility class: skip when all declared
	// non-constructor methods are static, indicating the constructor exists
	// only to prevent instantiation.
	if def.method.IsConstructor && len(def.method.Params) == 0 && hasModifier(def.method.Modifiers, "private") {
		if d.isUtilityClass(def.class, def.pf) {
			return true
		}
	}

	// JavaBean accessors on abstract classes: abstract base/config classes are
	// often consumed via subclass/config binding and direct project calls are
	// consistently undercounted (GATE-2 L3 FP fix).
	if !def.method.IsConstructor {
		vis := getVisibility(def.method.Modifiers)
		if (vis == "public" || vis == "protected") && hasModifier(def.class.Modifiers, "abstract") {
			if isJavaBeanAccessor(def.method, def.pf, def.class.Name) {
				return true
			}
		}
	}

	// JavaBean accessor methods (getX/isX/setX) on framework-reflection likely
	// classes: Spring imports/annotations or Lombok annotations indicate the class
	// is managed by framework reflection. Public/protected accessors matching a
	// field in the same class are conservatively skipped (GATE-2 L3 FP fix).
	if !def.method.IsConstructor {
		vis := getVisibility(def.method.Modifiers)
		if vis == "public" || vis == "protected" {
			if isJavaBeanAccessor(def.method, def.pf, def.class.Name) && d.isFrameworkReflectionLikely(def) {
				return true
			}
		}
	}

	// Lombok-generated synthetic methods on inner/nested DTO classes.
	// LombokDetector sets Line == class.Line for generated methods.
	// Inner classes with DTO annotations whose synthetic method line equals the
	// class line are Lombok-generated noise (GATE-2 L3 FP fix).
	if def.class.OuterClass != "" && def.method.Line == def.class.Line {
		if hasAnnotation(def.class.Annotations, "Data") ||
			hasAnnotation(def.class.Annotations, "Builder") ||
			hasAnnotation(def.class.Annotations, "Getter") ||
			hasAnnotation(def.class.Annotations, "Setter") ||
			hasAnnotation(def.class.Annotations, "Value") {
			return true
		}
	}

	// Constructors of inner/nested DTO classes with Lombok/Jackson DTO
	// annotations (@Data, @JsonInclude, @JsonProperty, @Builder, etc.).
	// These classes are data holders consumed via serialization/deserialization
	// or Lombok builder patterns. Their constructors are invoked by framework
	// code and direct project calls are consistently undercounted.
	if def.method.IsConstructor && def.class.OuterClass != "" {
		dtoAnnotations := []string{
			"Data", "Builder", "Getter", "Setter", "Value",
			"JsonInclude", "JsonProperty", "JsonNaming",
		}
		for _, ann := range dtoAnnotations {
			if hasAnnotation(def.class.Annotations, ann) {
				return true
			}
		}
	}

	// Constructors for abstract classes cannot be invoked directly — always dead
	// from L3 perspective. Constructors for classes with known subtypes are
	// undercounted because super(...) calls are not fully tracked. Skip both
	// conservatively (GATE-2 L3 FP fix).
	if def.method.IsConstructor {
		if hasModifier(def.class.Modifiers, "abstract") {
			return true
		}
		if d.hasSubclasses(def.class.Name) {
			return true
		}
	}

	return false
}

func isObjectMethod(name string) bool {
	switch name {
	case "toString", "equals", "hashCode", "clone", "finalize":
		return true
	}
	return false
}

// serializationMethods lists the four special methods defined by REQ-SERIAL-001
// that receive reduced confidence when declared in a Serializable class.
var serializationMethods = map[string]struct{}{
	"readObject":   {},
	"writeObject":  {},
	"readResolve":  {},
	"writeReplace": {},
}

// isSerializableClass returns true if the class implements java.io.Serializable.
// Checks both short name "Serializable" and FQN "java.io.Serializable" in the
// class's Implements list, which is populated by the parser from source text.
func isSerializableClass(class parser.ClassInfo) bool {
	for _, iface := range class.Implements {
		if iface == "Serializable" || iface == "java.io.Serializable" {
			return true
		}
	}
	return false
}

// isSerializationSpecialMethod returns true if the method is one of the four
// special serialization methods whose confidence is reduced by REQ-SERIAL-001.
// readObject and writeObject must have exactly one parameter;
// readResolve and writeReplace must have zero parameters.
func isSerializationSpecialMethod(method parser.MethodInfo) bool {
	if _, ok := serializationMethods[method.Name]; !ok {
		return false
	}
	switch method.Name {
	case "readObject", "writeObject":
		return len(method.Params) == 1
	default:
		return len(method.Params) == 0
	}
}

func (d *L3Detector) isInterfaceOrAbstractImplementation(def methodDef) bool {
	if hasAnnotation(def.method.Annotations, "Override") {
		return false
	}

	// Check each implemented interface for a matching method name
	for _, iface := range def.class.Implements {
		parent := d.findClass(iface)
		if parent == nil {
			// Interface not found in project files — conservative skip
			return true
		}
		if d.classHasMethodWithArity(iface, def.method.Name, len(def.method.Params)) {
			return true
		}
	}

	// Check abstract parent class
	if def.class.Extends != "" && def.class.Extends != "Object" {
		parent := d.findClass(def.class.Extends)
		if parent == nil {
			// Parent not found in project files — conservative skip
			return true
		}
		isAbstract := false
		for _, m := range parent.Modifiers {
			if m == "abstract" {
				isAbstract = true
				break
			}
		}
		if isAbstract && d.classHasMethodWithArity(def.class.Extends, def.method.Name, len(def.method.Params)) {
			return true
		}
	}

	return false
}

func (d *L3Detector) classHasMethodWithArity(className, methodName string, paramCount int) bool {
	for _, pf := range d.files {
		for _, c := range pf.Classes {
			if c.Name == className {
				for _, m := range pf.Methods {
					if m.ClassName == c.Name && m.Name == methodName && len(m.Params) == paramCount {
						return true
					}
				}
				return false
			}
			fqn := buildFQN(pf.Package, c)
			if fqn == className {
				for _, m := range pf.Methods {
					if m.ClassName == c.Name && m.Name == methodName && len(m.Params) == paramCount {
						return true
					}
				}
				return false
			}
		}
	}
	return false
}

func (d *L3Detector) isInSuperclassChain(startClass, targetClass string) bool {
	current := startClass
	visited := make(map[string]bool)
	for current != "" && !visited[current] {
		if current == targetClass {
			return true
		}
		visited[current] = true
		parent := d.findClass(current)
		if parent == nil {
			// Can't resolve further — conservative: accept match
			return true
		}
		current = parent.Extends
	}
	return false
}

func (d *L3Detector) findClass(name string) *parser.ClassInfo {
	for _, pf := range d.files {
		for i := range pf.Classes {
			c := &pf.Classes[i]
			if c.Name == name {
				return c
			}
			fqn := buildFQN(pf.Package, *c)
			if fqn == name {
				return c
			}
		}
	}
	return nil
}

// hasCalls checks whether any call in the indexed call list matches the given method.
// Uses callsByName index for O(1) lookup by method name instead of scanning all calls.
func (d *L3Detector) hasCalls(def methodDef) bool {
	// @Autowired methods are called by Spring DI
	if hasAnnotation(def.method.Annotations, "Autowired") {
		return true
	}

	visibility := getVisibility(def.method.Modifiers)

	// Gather candidate calls by method name (and class name for constructors).
	allCalls := make([]*callSite, 0, len(d.callsByName[def.method.Name])+len(d.callsByName[def.method.ClassName]))
	allCalls = append(allCalls, d.callsByName[def.method.Name]...)
	if def.method.IsConstructor {
		allCalls = append(allCalls, d.callsByName[def.method.ClassName]...)
	}

	for _, call := range allCalls {
		// Reflection string matches do not count as definitive calls;
		// they only reduce confidence (REQ-L3-003).
		if call.callType == "reflection" {
			continue
		}
		if !d.callMatchesMethod(*call, def) {
			continue
		}

		switch visibility {
		case "private":
			if call.sourceFile == def.pf.Path {
				return true
			}
		case "package":
			// For Phase 1: same-file calls count as package-private usage
			// Same-package cross-file calls require import analysis (future enhancement)
			if call.sourceFile == def.pf.Path {
				return true
			}
		case "protected", "public":
			return true
		}
	}

	if visibility == "protected" && d.hasSubclasses(def.class.Name) {
		return true
	}

	return false
}

func (d *L3Detector) hasSubclasses(className string) bool {
	if d.symbolGraph == nil {
		return false
	}
	for _, pf := range d.files {
		for _, c := range pf.Classes {
			if c.Name == className {
				fqn := buildFQN(pf.Package, c)
				if len(d.symbolGraph.Subtypes(fqn)) > 0 {
					return true
				}
			}
		}
	}
	return false
}

func (d *L3Detector) calculateConfidence(def methodDef) (int, string, []string) {
	visibility := getVisibility(def.method.Modifiers)
	var confidence int
	var reason string
	var modifiers []string

	switch visibility {
	case "private":
		confidence = 100
		reason = "Private method with zero calls in same file."
	case "protected":
		confidence = 95
		reason = "Protected method with zero same-package calls and no subclasses."
	case "public":
		if d.hasTestOnlyCalls(def) {
			confidence = 90
			reason = "Public method with test-only references."
		} else {
			confidence = 95
			reason = "Public method with zero project-wide calls."
		}
	case "package":
		confidence = 95
		reason = "Package-private method with zero same-package calls."
	default:
		return 0, "", nil
	}

	// REQ-SCORE-003: File-level reflection penalty
	// If this file contains reflection API calls, apply -30 to all methods in file
	fileHasReflection := def.pf.HasReflection
	nameMatchedReflection := d.reflectedNames[def.method.Name]

	// Apply -30 ONCE if either condition is true (AMENDED H-001: no double deduction)
	if nameMatchedReflection || fileHasReflection {
		confidence -= 30
		if nameMatchedReflection {
			modifiers = append(modifiers, "reflection:-30")
		} else {
			modifiers = append(modifiers, "reflection_file:-30")
		}
	}

	// REQ-SERIAL-001: Serializable special methods confidence reduction
	// For classes that implement java.io.Serializable, reduce confidence by 20
	// for readObject, writeObject, readResolve, and writeReplace.
	if isSerializableClass(def.class) && isSerializationSpecialMethod(def.method) {
		confidence -= 20
		modifiers = append(modifiers, "serializable:-20")
	}

	if confidence < 50 {
		return 0, "", nil
	}
	if confidence > 100 {
		confidence = 100
	}

	return confidence, reason, modifiers
}

func getVisibility(modifiers []string) string {
	for _, m := range modifiers {
		switch m {
		case "public":
			return "public"
		case "protected":
			return "protected"
		case "private":
			return "private"
		}
	}
	return "package"
}

func isTestFile(path string) bool {
	normalized := strings.ReplaceAll(path, "\\", "/")
	return strings.Contains(normalized, "/test/")
}

// isSpringDataRepoInterface returns true if the method's class is a Spring Data repository
// interface — i.e., an interface that extends Repository, JpaRepository, CrudRepository,
// PagingAndSortingRepository, or other Spring Data base types. Methods in these interfaces
// are implemented by Spring Data at runtime via dynamic proxies and are never dead code.
func (d *L3Detector) isSpringDataRepoInterface(def methodDef) bool {
	// Check if the class is an interface by searching raw file content.
	// The parser does not distinguish interface_declaration from class_declaration,
	// so we fall back to a substring match for "interface ClassName".
	if !d.isInterface(def.class, def.pf.Path) {
		return false
	}

	springDataBases := []string{
		"Repository", "JpaRepository", "CrudRepository",
		"PagingAndSortingRepository", "QueryByExampleExecutor",
	}
	for _, impl := range def.class.Implements {
		for _, base := range springDataBases {
			if impl == base {
				return true
			}
		}
	}
	return false
}

// isInterface checks whether a class is a Java interface by searching the raw file content
// for the "interface ClassName" declaration pattern.
func (d *L3Detector) isInterface(class parser.ClassInfo, filePath string) bool {
	content := d.fileContent[filePath]
	if content == "" {
		return false
	}
	// Match "interface ClassName" or "interface ClassName<T>"
	if strings.Contains(content, "interface "+class.Name) {
		return true
	}
	// Handle "interface  ClassName" (extra whitespace in source)
	if strings.Contains(content, "interface  "+class.Name) {
		return true
	}
	return false
}

// isSpringManagedClass returns true if the class has a Spring stereotype annotation
// that causes Spring to construct it via dependency injection.
func isSpringManagedClass(class parser.ClassInfo) bool {
	managedAnnotations := []string{
		"Controller", "RestController", "Component", "Service",
		"Repository", "Configuration", "AutoConfiguration", "SpringBootApplication",
	}
	for _, ann := range managedAnnotations {
		if hasAnnotation(class.Annotations, ann) {
			return true
		}
	}
	return false
}

// hasTestOnlyCalls checks whether the only calls to the method come from test files.
// Uses callsByName index for O(1) lookup by method name.
func (d *L3Detector) hasTestOnlyCalls(def methodDef) bool {
	allCalls := make([]*callSite, 0, len(d.callsByName[def.method.Name])+len(d.callsByName[def.method.ClassName]))
	allCalls = append(allCalls, d.callsByName[def.method.Name]...)
	if def.method.IsConstructor {
		allCalls = append(allCalls, d.callsByName[def.method.ClassName]...)
	}

	hasAny := false
	hasProd := false
	hasTest := false

	for _, call := range allCalls {
		if call.callType == "reflection" {
			continue
		}
		if !d.callMatchesMethod(*call, def) {
			continue
		}
		hasAny = true
		if isTestFile(call.sourceFile) {
			hasTest = true
		} else {
			hasProd = true
		}
	}

	return hasAny && !hasProd && hasTest
}

// hasModifier checks if a modifier is present in the modifiers list.
func hasModifier(modifiers []string, name string) bool {
	for _, m := range modifiers {
		if m == name {
			return true
		}
	}
	return false
}

// jacksonMethodAnnotations lists method-level Jackson annotations that indicate
// the method is invoked reflectively by the Jackson serialization framework.
var jacksonMethodAnnotations = []string{
	"JsonProperty", "JsonValue", "JsonCreator", "JsonAnyGetter",
	"JsonAnySetter", "JsonUnwrapped", "JsonGetter", "JsonSetter",
}

// isJacksonMethod returns true if the method has a Jackson annotation
// that indicates reflective invocation by the Jackson framework.
func isJacksonMethod(method parser.MethodInfo) bool {
	for _, ann := range method.Annotations {
		for _, ja := range jacksonMethodAnnotations {
			if ann == ja {
				return true
			}
		}
	}
	return false
}

// isUtilityClass checks whether all declared non-constructor methods in the
// class are static. Combined with a private no-arg constructor check (caller
// responsibility), this identifies utility classes whose constructor exists
// only to prevent instantiation.
// Only methods in pf (the parsed file containing the class being evaluated)
// are inspected to avoid cross-file false positives from same-named classes.
func (d *L3Detector) isUtilityClass(class parser.ClassInfo, pf *parser.ParsedFile) bool {
	for _, m := range pf.Methods {
		if m.ClassName != class.Name || m.IsConstructor {
			continue
		}
		if !hasModifier(m.Modifiers, "static") {
			return false
		}
	}
	return true
}

// isJavaBeanAccessor returns true if the method follows the JavaBean accessor
// naming convention (getX/isX/setX) and corresponds to a field in the same class.
func isJavaBeanAccessor(method parser.MethodInfo, pf *parser.ParsedFile, className string) bool {
	var fieldName string
	name := method.Name

	if strings.HasPrefix(name, "get") && len(name) > 3 && len(method.Params) == 0 {
		fieldName = lowercaseFirst(name[3:])
	} else if strings.HasPrefix(name, "is") && len(name) > 2 && len(method.Params) == 0 {
		fieldName = lowercaseFirst(name[2:])
	} else if strings.HasPrefix(name, "set") && len(name) > 3 && len(method.Params) == 1 {
		fieldName = lowercaseFirst(name[3:])
	} else {
		return false
	}

	for _, f := range pf.Fields {
		if f.ClassName == className && f.Name == fieldName {
			return true
		}
	}
	return false
}

// lowercaseFirst returns s with the first character lowercased.
// Safe for non-empty ASCII strings (standard Java identifiers).
func lowercaseFirst(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// isFrameworkReflectionLikely returns true when the file or class carries
// indicators that its public accessors are invoked reflectively by a framework
// (Spring DI, Spring Boot binding, Lombok-generated callers, etc.).
func (d *L3Detector) isFrameworkReflectionLikely(def methodDef) bool {
	// File-level Spring imports
	for _, imp := range def.pf.Imports {
		if strings.Contains(imp, "springframework") {
			return true
		}
	}
	// Class-level Spring or Lombok annotations
	frameworkAnnotations := []string{
		"Component", "Service", "Repository", "Controller", "RestController",
		"Configuration", "ConfigurationProperties", "SpringBootApplication",
		"AutoConfiguration",
		"Data", "Getter", "Setter", "Builder", "Value",
	}
	for _, ann := range def.class.Annotations {
		for _, target := range frameworkAnnotations {
			if ann == target {
				return true
			}
		}
	}
	return false
}
