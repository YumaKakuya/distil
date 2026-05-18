package config

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config represents the .distil.yml configuration.
type Config struct {
	Version         int             `yaml:"version"`
	Include         []string        `yaml:"include"`
	Exclude         []string        `yaml:"exclude"`
	MinConfidence   int             `yaml:"min_confidence"`
	EntryPoints     []string        `yaml:"entry_points"`
	Frameworks      FrameworkConfig `yaml:"frameworks"`
	FrameworksSet   bool            `yaml:"-"`
	SkipAnnotations []string        `yaml:"skip_annotations"`
	SkipPaths       []string        `yaml:"skip_paths"`
}

// FrameworkConfig holds framework detection settings.
type FrameworkConfig struct {
	Spring bool `yaml:"spring"`
	Lombok bool `yaml:"lombok"`
	JPA    bool `yaml:"jpa"`
}

// Default returns a Config with default values.
func Default() *Config {
	return &Config{
		Version: 1,
		Include: []string{"**/*.java"},
		Exclude: []string{
			"**/generated/**",
			"**/build/**",
			"**/target/**",
		},
		MinConfidence: 50,
		EntryPoints:   []string{},
		Frameworks: FrameworkConfig{
			Spring: true,
			Lombok: true,
			JPA:    true,
		},
		SkipAnnotations: []string{"Generated", "SuppressWarnings"},
		SkipPaths:       []string{},
	}
}

// Load reads and parses a .distil.yml configuration file.
// If the file does not exist, returns default configuration.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Default(), nil
		}
		return nil, err
	}

	return Parse(data)
}

// Parse parses YAML content into a Config struct.
func Parse(data []byte) (*Config, error) {
	cfg := &Config{}

	// Check if frameworks key is explicitly set in raw YAML
	var raw map[string]interface{}
	_ = yaml.Unmarshal(data, &raw)
	if _, ok := raw["frameworks"]; ok {
		cfg.FrameworksSet = true
	}

	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, err
	}

	// Validate version is present and set to 1
	if cfg.Version != 1 {
		return nil, &ConfigError{
			Message: "version must be 1",
		}
	}

	// Apply defaults for unset fields
	if cfg.Include == nil {
		cfg.Include = []string{"**/*.java"}
	}
	if cfg.Exclude == nil {
		cfg.Exclude = []string{
			"**/generated/**",
			"**/build/**",
			"**/target/**",
		}
	}
	if cfg.MinConfidence == 0 {
		cfg.MinConfidence = 50
	}

	// Clamp min_confidence to [0, 100]
	if cfg.MinConfidence < 0 {
		cfg.MinConfidence = 0
	}
	if cfg.MinConfidence > 100 {
		cfg.MinConfidence = 100
	}

	return cfg, nil
}

// pomDep represents a Maven dependency groupId for framework detection.
type pomDep struct {
	GroupID string `xml:"groupId"`
}

// AutoDetectFrameworks reads build files from projectRoot and detects frameworks.
// For multi-module projects, it also scans submodule pom.xml / build.gradle files
// to conservatively detect Spring, Lombok, and JPA dependencies.
func AutoDetectFrameworks(projectRoot string) FrameworkConfig {
	fc := FrameworkConfig{}
	pomPath := filepath.Join(projectRoot, "pom.xml")
	data, err := os.ReadFile(pomPath)
	if err != nil {
		if !os.IsNotExist(err) {
			// Permission error or other IO error — conservative fallback
			return FrameworkConfig{Spring: true, Lombok: true, JPA: true}
		}
		// No pom.xml — try Gradle (with multi-module support)
		return detectFrameworksFromGradle(projectRoot)
	}

	// Parse pom.xml structurally
	type pomProfile struct {
		Modules []string `xml:"modules>module"`
	}
	type pomXML struct {
		Modules  []string     `xml:"modules>module"`
		Profiles []pomProfile `xml:"profiles>profile"`
		Deps     []pomDep     `xml:"dependencies>dependency"`
		MgmtDeps []pomDep     `xml:"dependencyManagement>dependencies>dependency"`
	}
	var pom pomXML
	// Strip XML namespace so struct tags match elements in default-ns POM files.
	cleaned := stripXMLNamespace(string(data))
	if err := xml.Unmarshal([]byte(cleaned), &pom); err != nil {
		// Malformed XML — fall back to conservative
		return FrameworkConfig{Spring: true, Lombok: true, JPA: true}
	}

	// Check root pom deps first
	checkPomDepsInto(append(pom.Deps, pom.MgmtDeps...), &fc)

	// Gather module names from top-level <modules> and <profiles> sections
	moduleNames := append([]string{}, pom.Modules...)
	for _, profile := range pom.Profiles {
		moduleNames = append(moduleNames, profile.Modules...)
	}
	// Use a set to deduplicate module names (Maven allows duplicates in profiles)
	seen := make(map[string]bool, len(moduleNames))
	for _, mod := range moduleNames {
		if seen[mod] {
			continue
		}
		seen[mod] = true
		modulePomPath := filepath.Join(projectRoot, mod, "pom.xml")
		md, mErr := os.ReadFile(modulePomPath)
		if mErr != nil {
			continue // skip modules we can't read (e.g. virtual / missing)
		}
		cleanedMod := stripXMLNamespace(string(md))
		var mp pomXML
		if uErr := xml.Unmarshal([]byte(cleanedMod), &mp); uErr != nil {
			continue // skip malformed submodule poms
		}
		checkPomDepsInto(append(mp.Deps, mp.MgmtDeps...), &fc)
	}

	return fc
}

// checkPomDepsInto scans a slice of pomDep for known Spring/Lombok/JPA groupIds
// and sets the corresponding flags on fc.
func checkPomDepsInto(deps []pomDep, fc *FrameworkConfig) {
	for _, dep := range deps {
		if strings.Contains(dep.GroupID, "org.springframework") {
			fc.Spring = true
		}
		if dep.GroupID == "org.projectlombok" {
			fc.Lombok = true
		}
		if strings.Contains(dep.GroupID, "javax.persistence") ||
			strings.Contains(dep.GroupID, "jakarta.persistence") ||
			strings.Contains(dep.GroupID, "org.hibernate") {
			fc.JPA = true
		}
	}
}

// detectFrameworksFromGradle detects frameworks from Gradle build files,
// including multi-project builds declared in settings.gradle / settings.gradle.kts.
func detectFrameworksFromGradle(projectRoot string) FrameworkConfig {
	fc := FrameworkConfig{}

	// Check root build.gradle first
	gradlePath := filepath.Join(projectRoot, "build.gradle")
	data, err := os.ReadFile(gradlePath)
	if err != nil {
		if !os.IsNotExist(err) {
			return FrameworkConfig{Spring: true, Lombok: true, JPA: true}
		}
		// Also try build.gradle.kts
		gradlePath = filepath.Join(projectRoot, "build.gradle.kts")
		data, err = os.ReadFile(gradlePath)
		if err != nil {
			if !os.IsNotExist(err) {
				return FrameworkConfig{Spring: true, Lombok: true, JPA: true}
			}
			// No build files found — default all true (conservative, P1)
			return FrameworkConfig{Spring: true, Lombok: true, JPA: true}
		}
	}
	checkGradleContentInto(string(data), &fc)

	// Check settings.gradle / settings.gradle.kts for multi-project includes
	for _, settingsFile := range []string{"settings.gradle", "settings.gradle.kts"} {
		sd, sErr := os.ReadFile(filepath.Join(projectRoot, settingsFile))
		if sErr != nil {
			continue
		}
		modules := parseGradleIncludes(string(sd))
		for _, mod := range modules {
			// Skip non-directory module names (e.g. with :prefix used for virtual projects)
			subDir := filepath.Join(projectRoot, mod)
			info, stErr := os.Stat(subDir)
			if stErr != nil || !info.IsDir() {
				continue
			}
			for _, gf := range []string{"build.gradle", "build.gradle.kts"} {
				gd, gErr := os.ReadFile(filepath.Join(subDir, gf))
				if gErr != nil {
					continue
				}
				checkGradleContentInto(string(gd), &fc)
				break // only read first matching build file per submodule
			}
		}
		break // only read first matching settings file
	}

	return fc
}

// parseGradleIncludes extracts subproject directory names from a settings.gradle file.
// Handles both quote styles and comma-separated includes.
// Example: include 'sub1', 'sub2' ; include ':sub:deep'
func parseGradleIncludes(content string) []string {
	var modules []string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "include ") && !strings.HasPrefix(trimmed, "include(") {
			continue
		}
		// Remove "include " or "include(" prefix and trailing ")"
		body := trimmed
		if strings.HasPrefix(body, "include ") {
			body = strings.TrimPrefix(body, "include ")
		} else {
			body = strings.TrimPrefix(body, "include(")
			body = strings.TrimSuffix(body, ")")
		}
		// Split by comma, extract quoted strings
		for _, part := range strings.Split(body, ",") {
			part = strings.TrimSpace(part)
			// Strip quotes (single or double)
			if len(part) >= 2 {
				q := part[0]
				if q == '\'' || q == '"' {
					part = part[1 : len(part)-1]
				}
			}
			// Handle Gradle project paths like ':sub:child' → 'sub/child'
			part = strings.TrimLeft(part, ":")
			part = strings.ReplaceAll(part, ":", "/")
			if part != "" {
				modules = append(modules, part)
			}
		}
	}
	return modules
}

// checkGradleContentInto scans a Gradle build file's raw text for framework markers.
func checkGradleContentInto(content string, fc *FrameworkConfig) {
	fc.Spring = fc.Spring || strings.Contains(content, "org.springframework")
	fc.Lombok = fc.Lombok || strings.Contains(content, "org.projectlombok") || strings.Contains(content, "'lombok'")
	fc.JPA = fc.JPA || strings.Contains(content, "javax.persistence") || strings.Contains(content, "jakarta.persistence") || strings.Contains(content, "org.hibernate")
}

// ShouldScan determines if a file path should be scanned based on skip_paths,
// include, and exclude patterns (REQ-CONFIG-002).
func (c *Config) ShouldScan(path string) bool {
	// Check skip_paths first (REQ-CONFIG-002)
	for _, pattern := range c.SkipPaths {
		if matchSkipPath(pattern, path) {
			return false
		}
	}

	// Check exclude patterns
	for _, pattern := range c.Exclude {
		if globMatch(pattern, path) {
			return false
		}
	}

	// Then check include patterns
	for _, pattern := range c.Include {
		if globMatch(pattern, path) {
			return true
		}
	}

	// If include is empty or nil, default to scanning all .java files
	if len(c.Include) == 0 {
		return strings.HasSuffix(path, ".java")
	}

	return false
}

// globMatch implements glob pattern matching with * and ** wildcards.
// ** matches any number of directory levels.
// * matches any characters except /.
func globMatch(pattern, path string) bool {
	// Handle ** patterns
	if strings.Contains(pattern, "**") {
		return matchDoubleStar(pattern, path)
	}

	// Simple single * glob matching
	return matchSingleStar(pattern, path)
}

// matchDoubleStar handles patterns containing **.
// Examples:
//   - "**/*.java" matches any .java file at any depth
//   - "src/main/java/**/*.java" matches any .java under src/main/java/
//   - "**/generated/**" matches anything inside a generated directory
func matchDoubleStar(pattern, path string) bool {
	// Split pattern by **
	parts := strings.Split(pattern, "**")

	// Handle pattern starting with **
	if strings.HasPrefix(pattern, "**") {
		// For patterns like **/foo or **/*.java
		// Find the first non-** part and check if it's a segment in the path
		remaining := strings.Join(parts[1:], "**")
		// For **/*.java, remaining would be "/*.java"
		// We need to check if path ends with .java
		if remaining == "/*.java" {
			return strings.HasSuffix(path, ".java")
		}
		// For **/generated/**, remaining is "/generated/**"
		// Check if path contains /generated/ as a segment
		if strings.HasPrefix(remaining, "/") {
			target := remaining[1:] // Remove leading /
			target = strings.TrimSuffix(target, "/**")
			return hasPathSegment(path, target)
		}
		// For **/foo, just check if /foo/ is in path as segment
		return hasPathSegment(path, strings.Trim(remaining, "/"))
	}

	// Pattern doesn't start with ** - must match from start
	// e.g., "src/main/java/**/*.java"
	firstPart := parts[0]
	if !strings.HasPrefix(path, firstPart) {
		return false
	}

	// For "src/main/java/**/*.java", after matching "src/main/java/",
	// we need to match "/*.java" anywhere in remaining path
	remainingPath := path[len(firstPart):]
	remainingPattern := strings.Join(parts[1:], "**")

	// The remaining pattern should appear as a suffix (with ** matching the middle)
	if remainingPattern == "/*.java" {
		return strings.HasSuffix(remainingPath, ".java")
	}

	// Check if remaining pattern segment exists in path
	segment := strings.TrimSuffix(remainingPattern, "/**")
	segment = strings.TrimPrefix(segment, "/")
	return hasPathSegment(remainingPath, segment)
}

// hasPathSegment checks if path contains target as a complete path segment.
// A segment is surrounded by / on both sides (or at start/end of path).
func hasPathSegment(path, target string) bool {
	if target == "" {
		return true
	}

	// Try to find target at different positions
	for i := 0; i <= len(path)-len(target); i++ {
		// Check if segment matches at position i
		match := true
		for j := 0; j < len(target); j++ {
			if path[i+j] != target[j] {
				match = false
				break
			}
		}
		if !match {
			continue
		}

		// Verify it's a complete segment (bounded by / or path boundaries)
		beforeOK := i == 0 || path[i-1] == '/'
		afterPos := i + len(target)
		afterOK := afterPos >= len(path) || path[afterPos] == '/'

		if beforeOK && afterOK {
			return true
		}
	}
	return false
}

// matchSingleStar implements simple glob matching with single * wildcard.
// * matches any characters except /.
func matchSingleStar(pattern, path string) bool {
	pi := 0
	ni := 0

	for ni < len(path) && pi < len(pattern) {
		p := pattern[pi]

		switch p {
		case '*':
			// * matches everything except /
			// Try matching zero characters first
			if matchSingleStar(pattern[pi+1:], path[ni:]) {
				return true
			}
			// Try matching one character (but not /)
			if ni < len(path) && path[ni] != '/' {
				return matchSingleStar(pattern, path[ni+1:])
			}
			return false
		default:
			if p != path[ni] {
				return false
			}
			ni++
			pi++
		}
	}

	// Handle trailing * in pattern
	if pi < len(pattern) {
		for pi < len(pattern) {
			if pattern[pi] != '*' {
				return false
			}
			pi++
		}
	}

	return ni == len(path)
}

// ConfigError represents a configuration parsing error.
type ConfigError struct {
	Message string
}

func (e *ConfigError) Error() string {
	return e.Message
}

// matchSkipPath tests whether a relative path matches a skip_paths pattern.
// Patterns without wildcards are matched as path prefixes (directory or file).
// Patterns containing wildcards (* or **) are matched using glob rules.
func matchSkipPath(pattern, path string) bool {
	if strings.Contains(pattern, "*") {
		return globMatch(pattern, path)
	}
	// Exact match or directory/file prefix match
	if path == pattern {
		return true
	}
	if strings.HasPrefix(path, pattern) && len(path) > len(pattern) && path[len(pattern)] == '/' {
		return true
	}
	return false
}

// stripXMLNamespace removes the default namespace declaration from pom.xml content
// so Go's encoding/xml can match struct tags without namespace qualification.
func stripXMLNamespace(s string) string {
	return strings.ReplaceAll(s, `xmlns="http://maven.apache.org/POM/4.0.0"`, "")
}
