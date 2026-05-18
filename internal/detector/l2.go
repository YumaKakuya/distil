package detector

import (
	"os"
	"strings"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/graph"
	"github.com/YumaKakuya/distil/internal/parser"
)

// L2Finding represents a detected unused public type.
type L2Finding struct {
	File       string
	Line       int
	Symbol     string
	Confidence int
	Reason     string
	Modifiers  []string
}

// L2Detector detects unused public types (class / interface / enum).
type L2Detector struct {
	files             []*parser.ParsedFile
	fileGraph         *graph.FileGraph
	symbolGraph       *graph.SymbolGraph
	importMap         map[string]string
	packageFiles      map[string][]*parser.ParsedFile
	packageClassNames map[string]map[string]string
	fileContent       map[string]string
	frameworks        config.FrameworkConfig
	entryPoints       *EntryPointDetector
	skipAnnotations   []string
}

// SetEntryPoints injects the entry point detector for skipping entrypoint classes.
func (d *L2Detector) SetEntryPoints(ep *EntryPointDetector) {
	d.entryPoints = ep
}

// SetSkipAnnotations sets the skip annotations list for dead-code suppression (REQ-CONFIG-002).
func (d *L2Detector) SetSkipAnnotations(skip []string) {
	d.skipAnnotations = skip
}

// NewL2Detector creates an L2 detector from parsed files, file graph, and symbol graph.
func NewL2Detector(files []*parser.ParsedFile, fileGraph *graph.FileGraph, symbolGraph *graph.SymbolGraph, frameworks config.FrameworkConfig) *L2Detector {
	d := &L2Detector{
		files:             files,
		fileGraph:         fileGraph,
		symbolGraph:       symbolGraph,
		importMap:         buildImportMap(files),
		packageFiles:      make(map[string][]*parser.ParsedFile),
		packageClassNames: make(map[string]map[string]string),
		fileContent:       make(map[string]string),
		frameworks:        frameworks,
	}

	for _, f := range files {
		d.packageFiles[f.Package] = append(d.packageFiles[f.Package], f)
		if d.packageClassNames[f.Package] == nil {
			d.packageClassNames[f.Package] = make(map[string]string)
		}
		for _, c := range f.Classes {
			// Inner/nested classes use qualified keys (OuterClass.Name) to
			// avoid overwriting top-level class entries in the same package.
			// First-write-wins prevents inner class simple-name shadowing.
			name := c.Name
			if c.OuterClass != "" {
				name = c.OuterClass + "." + c.Name
			}
			if _, exists := d.packageClassNames[f.Package][name]; !exists {
				d.packageClassNames[f.Package][name] = f.Path
			}
		}
		if len(f.Source) > 0 {
			d.fileContent[f.Path] = string(f.Source)
		} else {
			content, err := os.ReadFile(f.Path)
			if err == nil {
				d.fileContent[f.Path] = string(content)
			}
		}
	}

	return d
}

// Detect returns all unused public type findings.
func (d *L2Detector) Detect() []L2Finding {
	var findings []L2Finding
	spring := &SpringDetector{}

	for _, pf := range d.files {
		for _, c := range pf.Classes {
			if !isPublic(c.Modifiers) {
				continue
			}

			// Skip annotations suppression (REQ-CONFIG-002)
			if hasSkipAnnotation(c.Annotations, d.skipAnnotations) {
				continue
			}

			// Skip test classes (conservative: files in src/test/ or classes with test annotations)
			if isTestFile(pf.Path) {
				continue
			}
			hasTestAnnotation := false
			for _, m := range pf.Methods {
				if m.ClassName == c.Name && (hasAnnotation(m.Annotations, "Test") || hasAnnotation(m.Annotations, "ParameterizedTest")) {
					hasTestAnnotation = true
					break
				}
			}
			if hasTestAnnotation {
				continue
			}

			// Skip entrypoint classes (SpringBootApplication, Controller, RestController)
			// and classes containing entrypoint methods (main(String[]) etc.)
			if d.entryPoints != nil {
				if d.entryPoints.IsEntryPointClass(c) {
					continue
				}
				hasEntryPointMethod := false
				for _, m := range pf.Methods {
					if m.ClassName == c.Name && d.entryPoints.IsEntryPointMethod(c, m) {
						hasEntryPointMethod = true
						break
					}
				}
				if hasEntryPointMethod {
					continue
				}
			}

			// Spring skip checks
			if d.frameworks.Spring {
				if spring.IsSpringAspect(c) {
					continue
				}
				if hasAnnotation(c.Annotations, "ConfigurationProperties") ||
					spring.IsSpringConfiguration(c) {
					continue
				}
				if spring.IsSpringConditional(c, parser.MethodInfo{}) {
					continue
				}
				// Skip @Component classes implementing known Spring Boot callback/actuator
				// interfaces (e.g., HealthIndicator). These are auto-discovered by Spring Boot
				// via component scanning and do not require explicit imports.
				if spring.IsSpringComponent(c) && spring.IsSpringBootCallback(c, pf) {
					continue
				}
			}

			fqn := buildFQN(pf.Package, c)
			if d.isReferenced(fqn, c, pf) {
				continue
			}

			// REQ-L2-003: skip if SymbolGraph shows subtypes
			if d.symbolGraph != nil {
				subtypes := d.symbolGraph.Subtypes(fqn)
				if len(subtypes) > 0 {
					continue
				}
			}

			// ── Inner/nested class suppression ──
			// For inner/nested classes: skip when referenced within own file
			// (by enclosing class or sibling inner classes) or when the owning
			// outer class is framework-managed (Spring @ConfigurationProperties,
			// @Configuration, @Component) or a Lombok DTO-like class.
			// These inner classes are commonly builder targets, framework
			// reflection targets, or Lombok-generated boilerplate (GATE-2 FP fix).
			if c.OuterClass != "" {
				if d.isInnerReferencedByOwnFile(c, pf) {
					continue
				}
				if d.frameworks.Spring && d.isSpringManagedOuterClass(c.OuterClass, pf) {
					continue
				}
				if d.isLombokDTOOuter(c.OuterClass, pf) {
					continue
				}
			}

			confidence := 95
			modifiers := []string{}
			if d.frameworks.Spring && spring.IsSpringComponent(c) {
				confidence = 50
				modifiers = append(modifiers, "spring_component:50")
				// REQ-SPRING-002: if component and NOT autowired anywhere, bump to 70%
				if !spring.IsAutowiredAnywhere(d.files, c.Name) {
					confidence = 70
					modifiers = append(modifiers, "spring_not_autowired:+20")
				}
			}

			if confidence < 50 {
				continue
			}

			findings = append(findings, L2Finding{
				File:       pf.Path,
				Line:       c.Line,
				Symbol:     fqn,
				Confidence: confidence,
				Reason:     "Public type with zero cross-file references.",
				Modifiers:  modifiers,
			})
		}
	}

	return findings
}

func isPublic(modifiers []string) bool {
	for _, m := range modifiers {
		if m == "public" {
			return true
		}
	}
	return false
}

func buildFQN(pkg string, c parser.ClassInfo) string {
	if c.OuterClass != "" {
		return pkg + "." + c.OuterClass + "." + c.Name
	}
	return pkg + "." + c.Name
}

func (d *L2Detector) isReferenced(fqn string, c parser.ClassInfo, pf *parser.ParsedFile) bool {
	simpleName := c.Name
	qualifiedName := simpleName
	if c.OuterClass != "" {
		qualifiedName = c.OuterClass + "." + simpleName
	}

	for _, other := range d.files {
		if other.Path == pf.Path {
			continue
		}

		content := d.fileContent[other.Path]
		if content == "" {
			continue
		}

		// Check imports
		for _, imp := range other.Imports {
			imp = strings.TrimSpace(imp)
			if imp == "" {
				continue
			}

			isStatic := strings.HasPrefix(imp, "static ")
			if isStatic {
				imp = strings.TrimPrefix(imp, "static ")
			}

			isWildcard := strings.HasSuffix(imp, ".*")
			if isWildcard {
				pkgPrefix := strings.TrimSuffix(imp, ".*")
				if fqn == pkgPrefix || strings.HasPrefix(fqn, pkgPrefix+".") {
					return true
				}
			} else {
				if imp == fqn {
					return true
				}
				if isStatic {
					lastDot := strings.LastIndex(imp, ".")
					if lastDot > 0 {
						targetClass := imp[:lastDot]
						if targetClass == fqn {
							return true
						}
					}
				}
			}
		}

		// Same-package implicit references
		if other.Package == pf.Package {
			if containsIdent(content, simpleName) {
				return true
			}
			if qualifiedName != simpleName && containsIdent(content, qualifiedName) {
				return true
			}
		}

		// FQCN usage
		if containsIdent(content, fqn) {
			return true
		}
	}

	return false
}

// BuildSymbolGraph builds a SymbolGraph from parsed files (extends / implements).
func BuildSymbolGraph(files []*parser.ParsedFile) *graph.SymbolGraph {
	g := graph.NewSymbolGraph()

	// First pass: register all symbols
	for _, pf := range files {
		for _, c := range pf.Classes {
			fqn := buildFQN(pf.Package, c)
			g.AddSymbol(fqn)
		}
	}

	// Second pass: add inheritance edges
	for _, pf := range files {
		for _, c := range pf.Classes {
			fqn := buildFQN(pf.Package, c)
			if c.Extends != "" {
				parentFQN := resolveTypeFQN(c.Extends, pf.Package, pf.Imports)
				g.AddEdge(fqn, parentFQN)
			}
			for _, iface := range c.Implements {
				ifaceFQN := resolveTypeFQN(iface, pf.Package, pf.Imports)
				g.AddEdge(fqn, ifaceFQN)
			}
		}
	}

	return g
}

func resolveTypeFQN(typeName, pkg string, imports []string) string {
	if strings.Contains(typeName, ".") {
		return typeName
	}
	for _, imp := range imports {
		imp = strings.TrimSpace(imp)
		imp = strings.TrimPrefix(imp, "static ")
		if strings.HasSuffix(imp, "."+typeName) {
			return imp
		}
	}
	return pkg + "." + typeName
}

// isInnerReferencedByOwnFile checks if an inner/nested class is referenced
// by code in its own file (enclosing class or sibling inner classes).
// This prevents false L2 findings for builder/helper inner classes that
// are used exclusively within their enclosing file (e.g., Registration.Builder
// used by Registration.create() and Registration.copyOf()).
// Strategy: the inner class name appears at least once in its declaration.
// If it appears at least twice, it is also used elsewhere in the file.
func (d *L2Detector) isInnerReferencedByOwnFile(c parser.ClassInfo, pf *parser.ParsedFile) bool {
	content := d.fileContent[pf.Path]
	if content == "" {
		return false
	}
	return strings.Count(content, c.Name) >= 2
}

// isSpringManagedOuterClass returns true when the outer class of an inner
// class is a Spring-managed bean (has @ConfigurationProperties, @Configuration,
// or @Component / @Service / @Repository). Inner classes of such outer
// classes are often loaded via reflection or framework conventions, making
// them false-positive candidates for unused-public-type detection.
func (d *L2Detector) isSpringManagedOuterClass(outerName string, pf *parser.ParsedFile) bool {
	if !d.frameworks.Spring {
		return false
	}
	spring := &SpringDetector{}
	for _, oc := range pf.Classes {
		if oc.Name == outerName {
			if hasAnnotation(oc.Annotations, "ConfigurationProperties") {
				return true
			}
			if spring.IsSpringConfiguration(oc) {
				return true
			}
			if spring.IsSpringComponent(oc) {
				return true
			}
			return false
		}
	}
	return false
}

// isLombokDTOOuter returns true when the outer class has Lombok DTO
// annotations (@Data, @Builder, @Value, etc.), indicating inner/nested
// classes may be Lombok-generated builder targets or framework reflection
// targets that L2 should conservatively skip.
func (d *L2Detector) isLombokDTOOuter(outerName string, pf *parser.ParsedFile) bool {
	for _, oc := range pf.Classes {
		if oc.Name == outerName {
			for _, ann := range oc.Annotations {
				switch ann {
				case "Data", "Builder", "Value", "Getter", "Setter",
					"AllArgsConstructor", "NoArgsConstructor", "RequiredArgsConstructor",
					"EqualsAndHashCode", "ToString":
					return true
				}
			}
			return false
		}
	}
	return false
}
