package detector

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/discovery"
	"github.com/YumaKakuya/distil/internal/graph"
	"github.com/YumaKakuya/distil/internal/parser"
)

// L1Finding represents a detected orphan file.
type L1Finding struct {
	File       string
	Confidence int
	Reason     string
	Modifiers  []string
}

// L1Detector detects orphan files.
type L1Detector struct {
	fileGraph       *graph.FileGraph
	entryPoints     *EntryPointDetector
	files           []*parser.ParsedFile
	fileMap         map[string]*parser.ParsedFile
	importMap       map[string]string // FQCN → file path, built once in SetParsedFiles
	frameworks      config.FrameworkConfig
	skipAnnotations []string
}

// NewL1Detector creates an L1 detector from a FileGraph and entry point detector.
func NewL1Detector(fileGraph *graph.FileGraph, entryPoints *EntryPointDetector, frameworks config.FrameworkConfig) *L1Detector {
	return &L1Detector{
		fileGraph:   fileGraph,
		entryPoints: entryPoints,
		frameworks:  frameworks,
	}
}

// SetSkipAnnotations sets the skip annotations list for dead-code suppression (REQ-CONFIG-002).
func (d *L1Detector) SetSkipAnnotations(skip []string) {
	d.skipAnnotations = skip
}

// SetParsedFiles sets the parsed files and builds indices for O(1) lookup.
func (d *L1Detector) SetParsedFiles(files []*parser.ParsedFile) {
	d.files = files
	d.fileMap = make(map[string]*parser.ParsedFile, len(files))
	for _, pf := range files {
		d.fileMap[pf.Path] = pf
	}
	d.importMap = buildImportMap(files)
}

// Detect returns all orphan file findings.
func (d *L1Detector) Detect() []L1Finding {
	if d.fileGraph == nil {
		return nil
	}

	var findings []L1Finding
	orphanSet := make(map[string]int)

	// Step 1: Identify initial orphans (no incoming edges, not entry point, not SPI, not spring metadata)
	for path := range d.fileGraph.Files() {
		if d.isEntryPointFile(path) {
			continue
		}
		if isSPIFile(path) {
			continue
		}
		if isSpringMetadataFile(path) {
			continue
		}
		// Skip package-info.java (package metadata, not orphan source)
		if filepath.Base(path) == "package-info.java" {
			continue
		}
		// Skip annotations suppression (REQ-CONFIG-002)
		if pf := d.findParsedFile(path); pf != nil && hasSkipAnnotationForFile(pf, d.skipAnnotations) {
			continue
		}
		// Spring skip check
		pf := d.findParsedFile(path)
		if pf != nil && d.frameworks.Spring {
			spring := &SpringDetector{}
			_, skip := spring.GetSpringConfidenceAdjustment(pf)
			if skip {
				continue
			}
		}
		if !d.fileGraph.HasIncomingEdges(path) {
			confidence := d.calculateConfidence(path)
			if confidence >= 50 {
				findings = append(findings, L1Finding{
					File:       path,
					Confidence: confidence,
					Reason:     "Orphan file. No imports found anywhere in project.",
					Modifiers:  d.buildModifiers(path),
				})
				orphanSet[path] = confidence
			}
		}
	}

	// Step 2: Identify chain orphans
	for orphanPath, orphanConf := range orphanSet {
		outgoing := d.getOutgoingEdges(orphanPath)
		for referencedPath := range outgoing {
			if d.isEntryPointFile(referencedPath) {
				continue
			}
			if isSPIFile(referencedPath) {
				continue
			}
			if isSpringMetadataFile(referencedPath) {
				continue
			}
			if filepath.Base(referencedPath) == "package-info.java" {
				continue
			}
			// Skip annotations suppression (REQ-CONFIG-002)
			if rpf := d.findParsedFile(referencedPath); rpf != nil && hasSkipAnnotationForFile(rpf, d.skipAnnotations) {
				continue
			}
			// Spring skip check for referenced file
			rpf := d.findParsedFile(referencedPath)
			if rpf != nil && d.frameworks.Spring {
				spring := &SpringDetector{}
				_, skip := spring.GetSpringConfidenceAdjustment(rpf)
				if skip {
					continue
				}
			}
			// Check if referenced file is ONLY imported by this orphan
			referencedBy := d.fileGraph.ReferencedBy(referencedPath)
			if len(referencedBy) == 1 {
				if _, ok := referencedBy[orphanPath]; ok {
					chainConfidence := orphanConf - 10
					if chainConfidence >= 50 {
						if !d.findingExists(findings, referencedPath) {
							modifiers := append([]string{"chain_orphan:-10"}, d.buildModifiers(referencedPath)...)
							findings = append(findings, L1Finding{
								File:       referencedPath,
								Confidence: chainConfidence,
								Reason:     "Chain orphan. Only referenced by orphan file.",
								Modifiers:  modifiers,
							})
						}
					}
				}
			}
		}
	}

	// Step 3: Identify cycle orphans (REQ-GRAPH-004)
	// Files in a cycle with no external references are dead candidates
	cycles := d.fileGraph.FindCycles()
	for _, cycle := range cycles {
		cycleNodes := make(map[string]struct{})
		for _, node := range cycle {
			cycleNodes[node] = struct{}{}
		}

		hasExternal := false
		for node := range cycleNodes {
			for from := range d.fileGraph.ReferencedBy(node) {
				if _, inCycle := cycleNodes[from]; !inCycle {
					hasExternal = true
					break
				}
			}
			if hasExternal {
				break
			}
		}

		if !hasExternal {
			for node := range cycleNodes {
				if d.isEntryPointFile(node) || isSPIFile(node) {
					continue
				}
				if isSpringMetadataFile(node) {
					continue
				}
				if filepath.Base(node) == "package-info.java" {
					continue
				}
				// Skip annotations suppression (REQ-CONFIG-002)
				if npf := d.findParsedFile(node); npf != nil && hasSkipAnnotationForFile(npf, d.skipAnnotations) {
					continue
				}
				// Spring skip check
				npf := d.findParsedFile(node)
				if npf != nil && d.frameworks.Spring {
					spring := &SpringDetector{}
					_, skip := spring.GetSpringConfidenceAdjustment(npf)
					if skip {
						continue
					}
				}
				if !d.findingExists(findings, node) {
					confidence := d.calculateConfidence(node)
					if confidence >= 50 {
						modifiers := append([]string{"cyclic_orphan"}, d.buildModifiers(node)...)
						findings = append(findings, L1Finding{
							File:       node,
							Confidence: confidence,
							Reason:     "Cyclic orphan. Part of reference cycle with no external references.",
							Modifiers:  modifiers,
						})
					}
				}
			}
		}
	}

	return findings
}

// findingExists checks if a file is already in the findings list.
func (d *L1Detector) findingExists(findings []L1Finding, path string) bool {
	for _, f := range findings {
		if f.File == path {
			return true
		}
	}
	return false
}

// hasSkipAnnotationForFile returns true if any class in the file has an
// annotation matching one of the configured skip annotations (REQ-CONFIG-002).
func hasSkipAnnotationForFile(pf *parser.ParsedFile, skipAnnotations []string) bool {
	if len(skipAnnotations) == 0 {
		return false
	}
	for _, c := range pf.Classes {
		for _, ann := range c.Annotations {
			for _, skip := range skipAnnotations {
				if strings.HasSuffix(ann, skip) {
					return true
				}
			}
		}
	}
	return false
}

// isEntryPointFile returns true if any class or method in the file is an entry point.
func (d *L1Detector) isEntryPointFile(path string) bool {
	if d.entryPoints == nil {
		return false
	}
	pf := d.findParsedFile(path)
	if pf == nil {
		return false
	}

	classMap := make(map[string]parser.ClassInfo)
	for _, c := range pf.Classes {
		classMap[c.Name] = c
		if d.entryPoints.IsEntryPointClass(c) {
			return true
		}
	}

	for _, m := range pf.Methods {
		class, ok := classMap[m.ClassName]
		if !ok {
			continue
		}
		if d.entryPoints.IsEntryPointMethod(class, m) {
			return true
		}
	}

	// Test subclass detection: a file in a test directory whose class
	// extends another class in the project that has @Test / @ParameterizedTest
	// methods is a test entry point even if it has no own @Test methods.
	// This prevents false L1 orphans for test classes that inherit their
	// test methods from an abstract base (common in Spring Boot projects).
	if isTestDirectoryPath(path) {
		for _, c := range pf.Classes {
			if c.Extends != "" {
				if parentFile := d.resolveExtendsToFile(c.Extends, pf); parentFile != nil {
					if fileHasTestMethods(parentFile) {
						return true
					}
				}
			}
		}
	}

	return false
}

// isTestDirectoryPath returns true if the path is inside a test source directory.
// Matches common patterns: src/test/java/..., test/java/..., or */test/*/....
func isTestDirectoryPath(path string) bool {
	sep := string(filepath.Separator)
	return strings.Contains(path, sep+"src"+sep+"test"+sep) ||
		strings.HasPrefix(path, "test"+sep) ||
		strings.Contains(path, sep+"test"+sep+"java"+sep)
}

// resolveExtendsToFile resolves an extends clause (simple or scoped name) to
// the ParsedFile of the parent class within the project. Returns nil if not found.
func (d *L1Detector) resolveExtendsToFile(extendsName string, pf *parser.ParsedFile) *parser.ParsedFile {
	if strings.Contains(extendsName, ".") {
		// Scoped or fully-qualified name: look up directly
		if targetPath, ok := d.importMap[extendsName]; ok {
			return d.findParsedFile(targetPath)
		}
		return nil
	}

	// Simple name: try same package first, then imported classes
	fqName := pf.Package + "." + extendsName
	if targetPath, ok := d.importMap[fqName]; ok {
		return d.findParsedFile(targetPath)
	}

	// Check imports for a matching simple name
	for _, imp := range pf.Imports {
		imp = strings.TrimSpace(imp)
		if !strings.HasPrefix(imp, "static ") &&
			strings.HasSuffix(imp, "."+extendsName) &&
			!strings.HasSuffix(imp, ".*") {
			if targetPath, ok := d.importMap[imp]; ok {
				return d.findParsedFile(targetPath)
			}
		}
	}

	return nil
}

// fileHasTestMethods returns true if any class in the file has at least one
// method annotated with @Test or @ParameterizedTest.
func fileHasTestMethods(pf *parser.ParsedFile) bool {
	for _, c := range pf.Classes {
		for _, m := range pf.Methods {
			if m.ClassName == c.Name {
				if hasAnnotation(m.Annotations, "Test") ||
					hasAnnotation(m.Annotations, "ParameterizedTest") {
					return true
				}
			}
		}
	}
	return false
}

// isSPIFile returns true if the file is registered via SPI (META-INF/services).
func isSPIFile(path string) bool {
	return strings.Contains(path, "META-INF"+string(filepath.Separator)+"services")
}

// isSpringMetadataFile returns true if the path is a Spring auto-configuration
// metadata file (spring.factories or AutoConfiguration.imports).  These files
// are never dead-code candidates themselves — they are metadata.
func isSpringMetadataFile(path string) bool {
	base := filepath.Base(path)
	if base == "spring.factories" && filepath.Base(filepath.Dir(path)) == "META-INF" {
		return true
	}
	if strings.HasSuffix(base, "AutoConfiguration.imports") {
		parent := filepath.Dir(path)
		if strings.HasSuffix(parent, filepath.Join("META-INF", "spring")) {
			return true
		}
	}
	return false
}

// calculateConfidence calculates the orphan confidence for a file.
func (d *L1Detector) calculateConfidence(path string) int {
	confidence := 100
	pf := d.findParsedFile(path)
	if pf == nil {
		return confidence
	}

	if d.frameworks.Spring {
		spring := &SpringDetector{}
		springConf, _ := spring.GetSpringConfidenceAdjustment(pf)
		if springConf > 0 {
			confidence = springConf
			// REQ-SPRING-002: if component and NOT autowired anywhere, bump to 70%
			for _, c := range pf.Classes {
				if spring.IsSpringComponent(c) && !spring.IsAutowiredAnywhere(d.files, c.Name) {
					confidence = 70
				}
			}
		}
	}

	if pf != nil && pf.HasReflection {
		confidence -= 30
	}

	if confidence < 0 {
		confidence = 0
	}
	if confidence > 100 {
		confidence = 100
	}

	return confidence
}

// buildModifiers returns the list of modifier strings for a file.
func (d *L1Detector) buildModifiers(path string) []string {
	var modifiers []string
	pf := d.findParsedFile(path)
	if pf == nil {
		return modifiers
	}

	if d.frameworks.Spring {
		spring := &SpringDetector{}
		for _, c := range pf.Classes {
			if spring.IsSpringComponent(c) {
				modifiers = append(modifiers, "spring_component:50")
				if !spring.IsAutowiredAnywhere(d.files, c.Name) {
					modifiers = append(modifiers, "spring_not_autowired:+20")
				}
			}
		}
	}

	if pf != nil && pf.HasReflection {
		modifiers = append(modifiers, "reflection:-30")
	}

	return modifiers
}

// findParsedFile finds a ParsedFile by path (O(1) via pre-built index, falls back to O(n) if map not built).
func (d *L1Detector) findParsedFile(path string) *parser.ParsedFile {
	if d.fileMap != nil {
		return d.fileMap[path]
	}
	for _, pf := range d.files {
		if pf.Path == path {
			return pf
		}
	}
	return nil
}

// getOutgoingEdges returns all files referenced by the given file.
func (d *L1Detector) getOutgoingEdges(path string) map[string]struct{} {
	result := make(map[string]struct{})
	allFiles := d.fileGraph.Files()
	for otherPath := range allFiles {
		if otherPath == path {
			continue
		}
		refs := d.fileGraph.ReferencedBy(otherPath)
		if _, ok := refs[path]; ok {
			result[otherPath] = struct{}{}
		}
	}
	return result
}

// buildImportMap creates a mapping from package+class -> file path.
func buildImportMap(files []*parser.ParsedFile) map[string]string {
	m := make(map[string]string)
	for _, f := range files {
		for _, c := range f.Classes {
			key := f.Package + "." + c.Name
			m[key] = f.Path
		}
	}
	return m
}

// ── FQCN reference extraction helpers ────────────────────────────────

// isJavaIdStart reports whether c is a valid start character for a Java identifier.
func isJavaIdStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

// isJavaIdPart reports whether c is a valid continuation character for a Java identifier.
func isJavaIdPart(c byte) bool {
	return isJavaIdStart(c) || (c >= '0' && c <= '9')
}

// containsIdent returns true if word appears in content as a standalone Java identifier
// (not as part of a longer identifier).  This prevents spurious matches when one
// class name is an identifier prefix of another (e.g. PerfClass1 ∈ PerfClass10).
func containsIdent(content, word string) bool {
	if word == "" || len(content) < len(word) {
		return false
	}
	pos := 0
	for pos <= len(content)-len(word) {
		idx := strings.Index(content[pos:], word)
		if idx < 0 {
			return false
		}
		absIdx := pos + idx
		// Check character before (if not at start, must be non-identifier)
		if absIdx > 0 && isJavaIdPart(content[absIdx-1]) {
			pos = absIdx + 1
			continue
		}
		// Check character after (if not at end, must be non-identifier)
		endIdx := absIdx + len(word)
		if endIdx < len(content) && isJavaIdPart(content[endIdx]) {
			pos = absIdx + 1
			continue
		}
		return true
	}
	return false
}

// extractFQCNReferences scans source content for fully-qualified class names
// that match project classes (from importMap) and that are not already covered
// by import statements or same-package detection.
// Returns the set of target file paths that are referenced via FQCN direct use.
// Performance: single-pass scan of content with O(1) importMap lookups.
func extractFQCNReferences(content string, importMap map[string]string, pkg string, importedSet map[string]bool, selfPath string) []string {
	seen := make(map[string]struct{}) // deduplicate within this file
	var results []string

	i := 0
	for i < len(content) {
		// Find start of a potential Java identifier
		if !isJavaIdStart(content[i]) {
			i++
			continue
		}

		start := i
		hasDot := false
		for i < len(content) && (isJavaIdPart(content[i]) || content[i] == '.') {
			if content[i] == '.' {
				hasDot = true
			}
			i++
		}

		if hasDot && i > start {
			candidate := content[start:i]
			// Quick reject: no leading/trailing dots, no consecutive dots
			if candidate[0] != '.' && candidate[len(candidate)-1] != '.' &&
				!strings.Contains(candidate, "..") {
				if targetPath, ok := importMap[candidate]; ok {
					if targetPath != selfPath &&
						!importedSet[candidate] &&
						!strings.HasPrefix(candidate, pkg+".") {
						if _, exists := seen[targetPath]; !exists {
							seen[targetPath] = struct{}{}
							results = append(results, targetPath)
						}
					}
				}
			}
		}
	}

	return results
}

// buildFileGraph builds a FileGraph from parsed files.
// BuildFileGraph creates a FileGraph from parsed files.
func BuildFileGraph(files []*parser.ParsedFile) *graph.FileGraph {
	g := graph.NewFileGraph()
	importMap := buildImportMap(files)

	// Group files by package
	packageFiles := make(map[string][]*parser.ParsedFile)
	for _, f := range files {
		packageFiles[f.Package] = append(packageFiles[f.Package], f)
	}

	// Build same-package class name map
	packageClassNames := make(map[string]map[string]string) // package -> className -> path
	for _, f := range files {
		if packageClassNames[f.Package] == nil {
			packageClassNames[f.Package] = make(map[string]string)
		}
		for _, c := range f.Classes {
			packageClassNames[f.Package][c.Name] = f.Path
		}
	}

	// Read file contents for same-package detection
	fileContent := make(map[string]string)
	for _, f := range files {
		if len(f.Source) > 0 {
			fileContent[f.Path] = string(f.Source)
		} else {
			content, err := os.ReadFile(f.Path)
			if err == nil {
				fileContent[f.Path] = string(content)
			}
		}
	}

	for _, f := range files {
		g.AddFile(f.Path)

		// Handle imports
		for _, imp := range f.Imports {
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
				pkg := strings.TrimSuffix(imp, ".*")
				for _, target := range packageFiles[pkg] {
					if target.Path != f.Path {
						g.AddEdge(f.Path, target.Path)
					}
				}
			} else {
				targetClass := imp
				if isStatic {
					// For static imports, remove the member name to get the class
					parts := strings.Split(imp, ".")
					if len(parts) > 1 {
						targetClass = strings.Join(parts[:len(parts)-1], ".")
					}
				}
				if targetPath, ok := importMap[targetClass]; ok && targetPath != f.Path {
					g.AddEdge(f.Path, targetPath)
				}
			}
		}

		// Same-package implicit references
		if classes, ok := packageClassNames[f.Package]; ok {
			content := fileContent[f.Path]
			for className, targetPath := range classes {
				if targetPath == f.Path {
					continue
				}
				if containsIdent(content, className) {
					g.AddEdge(f.Path, targetPath)
				}
			}
		}

		// FQCN (fully-qualified class name) direct references.
		// Detect patterns like `new com.example.Foo()` where a
		// class is referenced by its full name without an import
		// statement (REQ-L1-001).  This pass scans each file's
		// source exactly once and does O(1) import-map lookups,
		// so the cost is proportional to total source length.
		content := fileContent[f.Path]
		if content != "" {
			// Build set of FQCNs already covered by explicit imports
			// so we don't add redundant edges.
			importedSet := make(map[string]bool, len(f.Imports))
			for _, imp := range f.Imports {
				imp = strings.TrimSpace(imp)
				if !strings.HasPrefix(imp, "static ") && !strings.HasSuffix(imp, ".*") {
					importedSet[imp] = true
				}
			}
			fqcnEdges := extractFQCNReferences(content, importMap, f.Package, importedSet, f.Path)
			for _, targetPath := range fqcnEdges {
				g.AddEdge(f.Path, targetPath)
			}
		}
	}

	return g
}

// NewL1DetectorFromRoot creates an L1Detector by discovering, parsing, and building the graph from root.
func NewL1DetectorFromRoot(root string, entryPoints *EntryPointDetector, frameworks config.FrameworkConfig) (*L1Detector, error) {
	files, err := discovery.FindJavaFilesWithGit(root, true) // REQ-L1-001: prefer git-tracked
	if err != nil {
		return nil, err
	}

	var parsedFiles []*parser.ParsedFile
	for _, path := range files {
		pf, err := parser.ParseFile(path)
		if err != nil {
			// Skip unparsable files for Phase 1
			continue
		}
		parsedFiles = append(parsedFiles, pf)
	}

	g := BuildFileGraph(parsedFiles)

	// Enrich with Spring auto-configuration metadata references.
	// Classes registered via META-INF/spring.factories or
	// META-INF/spring/org.springframework.boot.autoconfigure.AutoConfiguration.imports
	// are discovered by Spring Boot at runtime without Java imports.
	// Without this enrichment they would be false-positive L1 orphans.
	EnrichFileGraphWithSpringAutoConfig(g, root, parsedFiles)

	detector := NewL1Detector(g, entryPoints, frameworks)
	detector.files = parsedFiles

	return detector, nil
}

// DefaultL1Detector creates an L1Detector with default config from a project root.
func DefaultL1Detector(root string) (*L1Detector, error) {
	cfg := config.Default()
	ep := NewEntryPointDetector(cfg)
	return NewL1DetectorFromRoot(root, ep, cfg.Frameworks)
}

// ── Spring auto-configuration metadata enrichment ──────────────────────
//
// Spring Boot discovers auto-configuration classes through metadata files
// (META-INF/spring.factories for Boot 2.x, *.AutoConfiguration.imports for
// Boot 3.x+) rather than Java imports.  Without recognising these references,
// L1 would falsely flag every auto-configuration class (and every class that
// is *only* referenced by such a class) as an orphan.
//
// This enrichment scans for those metadata files under the project root,
// extracts every fully-qualified class name they list, resolves each to a
// .java file through the import map, and adds an edge from the metadata file
// to the target .java file in the FileGraph.  That gives the target file at
// least one incoming reference and keeps it out of the orphan set.
//
// The approach is conservative:
//   • It only adds edges — it never removes an existing edge or downgrades
//     confidence.  Therefore it cannot create new false-negatives.
//   • Matching is by fully-qualified class name, not by filename pattern,
//     so unrelated classes with similar short names are not affected.
//   • If a metadata file lists a class that is not present in the project
//     (e.g. a class from an external dependency), the import-map lookup
//     simply misses and no edge is added.

// EnrichFileGraphWithSpringAutoConfig adds edges from Spring auto-configuration
// metadata files to the Java class files they reference.
func EnrichFileGraphWithSpringAutoConfig(g *graph.FileGraph, root string, files []*parser.ParsedFile) {
	importMap := buildImportMap(files)
	metaRefs := findSpringMetadataFiles(root)
	for metaPath, classNames := range metaRefs {
		g.AddFile(metaPath)
		for _, fqcn := range classNames {
			if targetPath, ok := importMap[fqcn]; ok {
				g.AddEdge(metaPath, targetPath)
			}
		}
	}
}

// findSpringMetadataFiles walks the project tree looking for
//   - META-INF/spring.factories  (Spring Boot 2.x)
//   - META-INF/spring/org.springframework.boot.autoconfigure.AutoConfiguration.imports (Boot 3.x+)
//   - META-INF/spring/AutoConfiguration.imports  (alternative naming)
//
// Build output directories (target/, build/) are skipped.
// Returns a map from metadata file path → extracted fully-qualified class names.
func findSpringMetadataFiles(root string) map[string][]string {
	result := make(map[string][]string)

	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip unreadable
		}
		if info.IsDir() {
			name := info.Name()
			if name == "target" || name == "build" || name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}

		var classNames []string
		matched := false

		// spring.factories
		if info.Name() == "spring.factories" && filepath.Base(filepath.Dir(path)) == "META-INF" {
			data, err := os.ReadFile(path)
			if err == nil {
				classNames = parseSpringFactories(string(data))
				matched = true
			}
		}

		// AutoConfiguration.imports (standard name:
		// org.springframework.boot.autoconfigure.AutoConfiguration.imports)
		if !matched && strings.HasSuffix(info.Name(), "AutoConfiguration.imports") {
			parentDir := filepath.Dir(path)
			if !strings.HasSuffix(parentDir, filepath.Join("META-INF", "spring")) {
				return nil
			}
			data, err := os.ReadFile(path)
			if err == nil {
				classNames = parseAutoConfigurationImports(string(data))
				matched = true
			}
		}

		if matched && len(classNames) > 0 {
			result[path] = classNames
		}
		return nil
	})

	return result
}

// parseSpringFactories extracts fully-qualified class names from a
// spring.factories file (key=value1,value2,... format with \ line
// continuation).  Comment lines (starting with #) are ignored.
func parseSpringFactories(content string) []string {
	// Join continuation lines: backslash + newline → remove.
	joined := strings.ReplaceAll(content, "\\\n", "")
	joined = strings.ReplaceAll(joined, "\\\r\n", "")

	var classNames []string
	for _, line := range strings.Split(joined, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Split on first '='.
		idx := strings.Index(line, "=")
		if idx < 0 {
			continue
		}
		// Everything after the first '=' is the value, possibly comma-separated.
		values := strings.TrimSpace(line[idx+1:])
		if values == "" {
			continue
		}
		for _, val := range strings.Split(values, ",") {
			val = strings.TrimSpace(val)
			if val != "" {
				classNames = append(classNames, val)
			}
		}
	}
	return classNames
}

// parseAutoConfigurationImports extracts fully-qualified class names from an
// AutoConfiguration.imports file (one class per line, no key=value).
func parseAutoConfigurationImports(content string) []string {
	var classNames []string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			classNames = append(classNames, line)
		}
	}
	return classNames
}
