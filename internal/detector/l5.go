package detector

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/YumaKakuya/distil/internal/discovery"
	"github.com/YumaKakuya/distil/internal/parser"
)

// L5Finding represents a detected unused Maven dependency.
type L5Finding struct {
	Dependency string
	GroupID    string
	ArtifactID string
	Confidence int
	Reason     string
	Modifiers  []string
}

// L5Detector detects unused Maven/Gradle dependencies.
type L5Detector struct {
	root        string
	useGit      bool // whether to restrict to git-tracked files (REQ-L1-001)
	deps        []mavenDependency
	gradleDeps  []gradleDependency
	pomPath     string
	gradlePath  string            // path to build.gradle / build.gradle.kts, or "" if none
	srcImports  map[string]bool   // package prefixes imported in src/main/java
	testImports map[string]bool   // package prefixes imported in src/test/java
	mavenCache  map[string]string // offline groupId->prefix cache (REQ-L5-005)
	unmapped    []L5Finding       // dependencies that couldn't be mapped
	seen        map[string]bool   // dedup key: [MASKED] (empty scope = compile)
}

// mavenDependency represents a dependency parsed from pom.xml.
type mavenDependency struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Scope      string `xml:"scope"`
	Optional   string `xml:"optional"`
}

// gradleDependency represents a dependency parsed from Gradle build files.
type gradleDependency struct {
	GroupID       string
	ArtifactID    string
	Configuration string // implementation, api, compileOnly, runtimeOnly, testImplementation, etc.
}

// pomXML represents the Maven pom.xml structure.
type pomXML struct {
	Dependencies   []mavenDependency `xml:"dependencies>dependency"`
	DependencyMgmt []mavenDependency `xml:"dependencyManagement>dependencies>dependency"`
	Modules        []string          `xml:"modules>module"`
	Profiles       []pomProfile      `xml:"profiles>profile"`
}

// pomProfile represents a Maven profile containing optional modules.
type pomProfile struct {
	ID      string   `xml:"id"`
	Modules []string `xml:"modules>module"`
}

// knownMappings maps Maven groupId to Java package prefixes.
var knownMappings = map[string]string{
	"org.springframework":       "org.springframework",
	"org.springframework.boot":  "org.springframework.boot",
	"com.google.guava":          "com.google.common",
	"org.apache.commons":        "org.apache.commons",
	"com.fasterxml.jackson":     "com.fasterxml.jackson",
	"org.slf4j":                 "org.slf4j",
	"ch.qos.logback":            "ch.qos.logback",
	"org.hibernate":             "org.hibernate",
	"org.junit.jupiter":         "org.junit.jupiter",
	"org.mockito":               "org.mockito",
	"org.projectlombok":         "lombok",
	"junit":                     "junit.framework",
	"org.assertj":               "org.assertj.core",
	"org.apache.httpcomponents": "org.apache.http",
	"commons-codec":             "org.apache.commons.codec",
	"commons-io":                "org.apache.commons.io",
	"com.google.code.gson":      "com.google.gson",
	"org.yaml":                  "org.yaml.snakeyaml",
	"org.mockito.kotlin":        "org.mockito.kotlin",
	"javax.servlet":             "javax.servlet",
	"jakarta.servlet":           "jakarta.servlet",
	"javax.cache":               "javax.cache",
	"jakarta.xml.bind":          "jakarta.xml.bind",
	"org.testcontainers":        "org.testcontainers",
}

// mavenCacheSchema supports two JSON cache formats:
//
//	Standard: {"mappings": {"com.example": "com.example"}}
//	Flat:     {"com.example": "com.example"}  (robustness fallback)
type mavenCacheSchema struct {
	Mappings map[string]string `json:"mappings"`
}

// loadMavenCache loads groupId→prefix mappings from offline cache files.
// Priority: 1) project-root .distil-maven-cache.json
//  2. $HOME/.cache/distil/maven-metadata.json
//
// Returns nil if no readable cache file is found.
func loadMavenCache(root string) map[string]string {
	paths := []string{
		filepath.Join(root, ".distil-maven-cache.json"),
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".cache", "distil", "maven-metadata.json"))
	}
	for _, p := range paths {
		m, err := parseMavenCacheFile(p)
		if err != nil || len(m) == 0 {
			continue
		}
		return m
	}
	return nil
}

// parseMavenCacheFile reads and parses a JSON cache file.
// No network access — reads local file only (standard library).
func parseMavenCacheFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	// Try standard format with "mappings" wrapper
	var schema mavenCacheSchema
	if err := json.Unmarshal(data, &schema); err == nil && len(schema.Mappings) > 0 {
		return schema.Mappings, nil
	}

	// Fallback: try flat key-value format for robustness
	flat := make(map[string]string)
	if err := json.Unmarshal(data, &flat); err == nil && len(flat) > 0 {
		return flat, nil
	}

	return nil, fmt.Errorf("unrecognized maven cache format in %s", path)
}

// gradleConfigs is the set of recognized Gradle dependency configurations.
var gradleConfigs = map[string]bool{
	"implementation":      true,
	"api":                 true,
	"compileOnly":         true,
	"runtimeOnly":         true,
	"testImplementation":  true,
	"testCompileOnly":     true,
	"annotationProcessor": true,
}

// gradleScope maps a Gradle configuration to its equivalent Maven scope for evaluation.
func gradleScope(config string) string {
	switch config {
	case "runtimeOnly":
		return "runtime"
	case "testImplementation", "testCompileOnly":
		return "test"
	case "annotationProcessor":
		return "annotationprocessor"
	case "implementation", "api", "compileOnly":
		return ""
	default:
		return ""
	}
}

// NewL5Detector creates an L5Detector from a project root.
// Uses git-aware discovery (git-tracked files only) by default.
func NewL5Detector(root string) (*L5Detector, error) {
	return NewL5DetectorWithGit(root, true)
}

// NewL5DetectorWithGit creates an L5Detector from a project root,
// optionally restricting import collection to git-tracked files only.
func NewL5DetectorWithGit(root string, useGit bool) (*L5Detector, error) {
	d := &L5Detector{
		root:        root,
		useGit:      useGit,
		srcImports:  make(map[string]bool),
		testImports: make(map[string]bool),
		seen:        make(map[string]bool),
	}

	// Load offline Maven cache (REQ-L5-005) — fail-safe; nil = no cache available
	d.mavenCache = loadMavenCache(root)

	hasPom := false
	hasGradle := false

	// Check for pom.xml
	pomPath := filepath.Join(root, "pom.xml")
	if _, err := os.Stat(pomPath); err == nil {
		d.pomPath = pomPath
		hasPom = true
	}

	// Check for build.gradle / build.gradle.kts
	for _, name := range []string{"build.gradle", "build.gradle.kts"} {
		gp := filepath.Join(root, name)
		if _, err := os.Stat(gp); err == nil {
			d.gradlePath = gp
			hasGradle = true
			break
		}
	}

	// Neither pom.xml nor build.gradle — nothing to detect
	if !hasPom && !hasGradle {
		return d, nil
	}

	// Parse Maven dependencies (multi-module)
	if hasPom {
		deps, err := d.parseMultiModulePom(root)
		if err != nil {
			return nil, err
		}
		d.deps = deps
	}

	// Parse Gradle dependencies
	if hasGradle {
		gradleDeps, err := d.parseGradle(d.gradlePath)
		if err != nil {
			return nil, err
		}
		d.gradleDeps = gradleDeps
	}

	// Collect imports from source files (shared for Maven + Gradle)
	if len(d.deps) > 0 || len(d.gradleDeps) > 0 {
		if err := d.collectImports(); err != nil {
			return nil, err
		}
	}

	return d, nil
}

// Detect returns all unused dependency findings.
func (d *L5Detector) Detect() []L5Finding {
	if d.pomPath == "" && d.gradlePath == "" {
		return nil
	}

	var findings []L5Finding

	// Reset detector-level state for idempotent repeated calls.
	d.seen = make(map[string]bool)
	d.unmapped = nil

	// Process Maven dependencies
	for _, dep := range d.deps {
		key := dedupKey(dep.GroupID, dep.ArtifactID, dep.Scope)
		if d.seen[key] {
			continue
		}
		d.seen[key] = true

		confidence, reason, modifiers, ok := d.evaluateDependency(dep)
		if !ok || confidence < 50 {
			continue
		}
		findings = append(findings, L5Finding{
			Dependency: dep.GroupID + ":" + dep.ArtifactID,
			GroupID:    dep.GroupID,
			ArtifactID: dep.ArtifactID,
			Confidence: confidence,
			Reason:     reason,
			Modifiers:  modifiers,
		})
	}

	// Process Gradle dependencies
	for _, gdep := range d.gradleDeps {
		scope := gradleScope(gdep.Configuration)
		dep := mavenDependency{
			GroupID:    gdep.GroupID,
			ArtifactID: gdep.ArtifactID,
			Scope:      scope,
		}

		key := dedupKey(dep.GroupID, dep.ArtifactID, dep.Scope)
		if d.seen[key] {
			continue
		}
		d.seen[key] = true

		confidence, reason, modifiers, ok := d.evaluateDependency(dep)
		if !ok || confidence < 50 {
			continue
		}
		findings = append(findings, L5Finding{
			Dependency: dep.GroupID + ":" + dep.ArtifactID,
			GroupID:    dep.GroupID,
			ArtifactID: dep.ArtifactID,
			Confidence: confidence,
			Reason:     reason,
			Modifiers:  modifiers,
		})
	}

	return findings
}

// Unmapped returns dependencies that could not be mapped to package prefixes.
// These are recorded per REQ-L5-005 but are not scored.
func (d *L5Detector) Unmapped() []L5Finding {
	return d.unmapped
}

// dedupKey returns a deduplication key for a dependency.
func dedupKey(groupID, artifactID, scope string) string {
	// Normalize scope: unset / compile-only scopes map to "" (compile)
	normalized := strings.TrimSpace(strings.ToLower(scope))
	// Treat empty, "compile", and compile-like scopes the same
	if normalized == "" || normalized == "compile" || normalized == "compileonly" || normalized == "compile-only" || normalized == "api" || normalized == "implementation" {
		normalized = ""
	}
	return groupID + ":" + artifactID + ":" + normalized
}

// evaluateDependency returns (confidence, reason, modifiers, keepFinding).
func (d *L5Detector) evaluateDependency(dep mavenDependency) (int, string, []string, bool) {
	scope := strings.TrimSpace(strings.ToLower(dep.Scope))
	optional := strings.TrimSpace(strings.ToLower(dep.Optional)) == "true"

	// Skip BOM-only dependencies (those only in dependencyManagement)
	// REQ-L5-004: BOM → skip
	// We detect BOM deps as those with empty scope and not in regular dependencies
	// For simplicity, we skip dependencyManagement entries that don't appear in regular deps

	// Skip optional dependencies
	if optional {
		return 0, "", nil, false
	}

	// Skip runtime scopes (both runtimeOnly and runtime)
	if scope == "runtime" || scope == "runtimeonly" {
		return 0, "", nil, false
	}

	// Determine the package prefix to look for
	pkgPrefix, ok := knownMappings[dep.GroupID]
	if !ok && d.mavenCache != nil {
		// REQ-L5-005: try offline local cache before declaring unmapped
		pkgPrefix, ok = d.mavenCache[dep.GroupID]
	}
	if !ok {
		// Unmapped → skip + "unmapped" record per REQ-L5-005
		d.unmapped = append(d.unmapped, L5Finding{
			Dependency: dep.GroupID + ":" + dep.ArtifactID,
			GroupID:    dep.GroupID,
			ArtifactID: dep.ArtifactID,
			Confidence: 0,
			Reason:     "Unmapped groupId.",
			Modifiers:  []string{"unmapped"},
		})
		return 0, "", nil, false
	}

	// Check if it's a Spring Boot starter
	isStarter := strings.HasPrefix(dep.ArtifactID, "spring-boot-starter-")

	// Determine which import set to use based on scope
	isTestScope := scope == "test" || scope == "testimplementation" || scope == "testcompileonly"
	imports := d.srcImports
	if isTestScope {
		imports = d.testImports
	}

	importCount := d.countImports(pkgPrefix, imports)

	// REQ-L5-003: testImplementation/testCompileOnly → only check src/test/ imports
	// Already handled by using testImports for test-scoped deps

	// REQ-L5-004 confidence table
	switch {
	case isStarter:
		// Spring Boot starter → 50%
		if importCount == 0 {
			return 50, "Spring Boot starter with zero imports.", []string{"spring_boot_starter:50"}, true
		}
		return 0, "", nil, false

	case scope == "provided":
		// provided → 70%
		if importCount == 0 {
			return 70, "Provided scope dependency with zero imports.", []string{"provided:70"}, true
		}
		return 0, "", nil, false

	case scope == "annotationprocessor" || scope == "annotation-processor":
		// annotationProcessor → 70%
		if importCount == 0 {
			return 70, "Annotation processor with zero imports.", []string{"annotation_processor:70"}, true
		}
		return 0, "", nil, false

	case scope == "compileonly" || scope == "compile-only" || scope == "api" || scope == "":
		// implementation / compileOnly / api with 0 imports → 100%
		if importCount == 0 {
			return 100, "Dependency with zero imports.", nil, true
		}
		return 0, "", nil, false

	case scope == "test" || scope == "testimplementation" || scope == "testcompileonly":
		// testImplementation / testCompileOnly with 0 imports → 100% (test-only check)
		if importCount == 0 {
			return 100, "Test dependency with zero imports in test sources.", nil, true
		}
		return 0, "", nil, false

	default:
		// Unknown scope → skip
		return 0, "", nil, false
	}
}

// countImports returns the number of import prefixes matching pkgPrefix.
func (d *L5Detector) countImports(pkgPrefix string, importSet map[string]bool) int {
	count := 0
	for imp := range importSet {
		if strings.HasPrefix(imp, pkgPrefix) {
			count++
		}
	}
	return count
}

// parsePom parses a Maven pom.xml and returns dependencies.
// Only <dependencies> are analyzed; <dependencyManagement> (BOM) entries are skipped per REQ-L5-004.
func (d *L5Detector) parsePom(pomPath string) ([]mavenDependency, error) {
	data, err := os.ReadFile(pomPath)
	if err != nil {
		return nil, err
	}

	// Strip XML namespace so struct tags match elements in default-ns POM files.
	data = stripXMLNamespace(data)

	var pom pomXML
	if err := xml.Unmarshal(data, &pom); err != nil {
		return nil, err
	}

	// Return only regular dependencies; skip dependencyManagement (BOM-only)
	return pom.Dependencies, nil
}

// parseMultiModulePom parses the root pom.xml and all child module pom.xml files.
// Collects all regular dependencies (not dependencyManagement) from every module.
func (d *L5Detector) parseMultiModulePom(root string) ([]mavenDependency, error) {
	var allDeps []mavenDependency

	// Parse root pom.xml
	rootPom := filepath.Join(root, "pom.xml")
	rootDeps, modulePaths, err := d.parsePomWithModules(rootPom)
	if err != nil {
		return nil, err
	}
	allDeps = append(allDeps, rootDeps...)

	// Process each child module
	for _, modPath := range modulePaths {
		modPom := filepath.Join(root, modPath, "pom.xml")
		if _, err := os.Stat(modPom); os.IsNotExist(err) {
			continue
		}
		modDeps, err := d.parsePom(modPom)
		if err != nil {
			continue // skip unparseable child poms
		}
		allDeps = append(allDeps, modDeps...)
	}

	return allDeps, nil
}

// parsePomWithModules parses a pom.xml and returns dependencies plus module paths.
func (d *L5Detector) parsePomWithModules(pomPath string) ([]mavenDependency, []string, error) {
	data, err := os.ReadFile(pomPath)
	if err != nil {
		return nil, nil, err
	}

	data = stripXMLNamespace(data)

	var pom pomXML
	if err := xml.Unmarshal(data, &pom); err != nil {
		return nil, nil, err
	}

	// Collect module paths from <modules> and profile <modules>
	modulePaths := make([]string, 0, len(pom.Modules))
	for _, m := range pom.Modules {
		m = strings.TrimSpace(m)
		if m != "" {
			modulePaths = append(modulePaths, m)
		}
	}
	for _, profile := range pom.Profiles {
		for _, m := range profile.Modules {
			m = strings.TrimSpace(m)
			if m != "" {
				modulePaths = append(modulePaths, m)
			}
		}
	}

	return pom.Dependencies, modulePaths, nil
}

// stripXMLNamespace removes the default namespace declaration from pom.xml content
// so Go's encoding/xml can match struct tags without namespace qualification.
func stripXMLNamespace(data []byte) []byte {
	s := string(data)
	// Remove xmlns="http://maven.apache.org/POM/4.0.0"
	s = strings.ReplaceAll(s, `xmlns="http://maven.apache.org/POM/4.0.0"`, "")
	return []byte(s)
}

// ---------------------------------------------------------------------------
// Gradle build file parsing
// ---------------------------------------------------------------------------

// gradleStringRe matches dependency declarations in the form:
//
//	config 'group:artifact:version'
//	config "group:artifact:version"
//	config("group:artifact:version")         (Kotlin DSL)
//
// Group 1: configuration name, Group 2: groupId, Group 3: artifactId.
var gradleStringRe = regexp.MustCompile(
	`\b(implementation|api|compileOnly|runtimeOnly|testImplementation|testCompileOnly|annotationProcessor)\b[\s(]*['"]([a-zA-Z0-9._-]+):([a-zA-Z0-9._-]+):`,
)

// gradleMapRe matches dependency declarations in map format:
//
//	config group: 'group', name: 'artifact'
//	config group: "group", name: "artifact"
//
// Group 1: configuration name, Group 2: groupId, Group 3: artifactId.
var gradleMapRe = regexp.MustCompile(
	`\b(implementation|api|compileOnly|runtimeOnly|testImplementation|testCompileOnly|annotationProcessor)\b[^)\n]*group:\s*['"]([a-zA-Z0-9._-]+)['"][^)\n]*name:\s*['"]([a-zA-Z0-9._-]+)['"]`,
)

// parseGradle reads a Gradle build file and extracts dependency declarations.
func (d *L5Detector) parseGradle(path string) ([]gradleDependency, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	content := stripComments(string(data))
	return extractGradleDeps(content), nil
}

// stripComments removes // line comments and /* */ block comments from Gradle source.
func stripComments(src string) string {
	// Remove block comments first
	for {
		start := strings.Index(src, "/*")
		if start == -1 {
			break
		}
		end := strings.Index(src[start+2:], "*/")
		if end == -1 {
			break
		}
		src = src[:start] + src[start+2+end+2:]
	}

	// Remove line comments (// until end of line)
	var lines []string
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		// Remove inline // comments (but not :// in URLs)
		if idx := strings.Index(line, "//"); idx >= 0 && idx > 0 && line[idx-1] != ':' && line[idx-1] != '/' {
			line = line[:idx]
		}
		lines = append(lines, line)
	}

	return strings.Join(lines, "\n")
}

// extractGradleDeps extracts dependency declarations from cleaned Gradle source.
func extractGradleDeps(content string) []gradleDependency {
	seenCfg := make(map[string]bool) // dedup by groupId:artifactId:config within single build file
	var deps []gradleDependency

	// Pattern 1: string/function-call format
	matches := gradleStringRe.FindAllStringSubmatch(content, -1)
	for _, m := range matches {
		config := m[1]
		groupID := m[2]
		artifactID := m[3]

		if !gradleConfigs[config] {
			continue
		}
		key := groupID + ":" + artifactID + ":" + config
		if seenCfg[key] {
			continue
		}
		seenCfg[key] = true

		deps = append(deps, gradleDependency{
			GroupID:       groupID,
			ArtifactID:    artifactID,
			Configuration: config,
		})
	}

	// Pattern 2: map format
	mapMatches := gradleMapRe.FindAllStringSubmatch(content, -1)
	for _, m := range mapMatches {
		config := m[1]
		groupID := m[2]
		artifactID := m[3]

		if !gradleConfigs[config] {
			continue
		}
		key := groupID + ":" + artifactID + ":" + config
		if seenCfg[key] {
			continue
		}
		seenCfg[key] = true

		deps = append(deps, gradleDependency{
			GroupID:       groupID,
			ArtifactID:    artifactID,
			Configuration: config,
		})
	}

	return deps
}

// collectImports scans all .java files and populates srcImports and testImports.
func (d *L5Detector) collectImports() error {
	files, err := discovery.FindJavaFilesWithGit(d.root, d.useGit) // REQ-L1-001: respect useGit setting
	if err != nil {
		return err
	}

	for _, path := range files {
		pf, err := parser.ParseFile(path)
		if err != nil {
			continue
		}

		isTest := isTestFile(path)
		importMap := d.srcImports
		if isTest {
			importMap = d.testImports
		}

		for _, imp := range pf.Imports {
			imp = strings.TrimSpace(imp)
			if imp == "" {
				continue
			}
			// Remove trailing .* or class name
			if strings.HasSuffix(imp, ".*") {
				imp = strings.TrimSuffix(imp, ".*")
			} else {
				// Get package part (everything before the last .)
				lastDot := strings.LastIndex(imp, ".")
				if lastDot > 0 {
					imp = imp[:lastDot]
				}
			}
			importMap[imp] = true
		}
	}

	return nil
}
