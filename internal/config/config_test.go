package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefault(t *testing.T) {
	cfg := Default()

	if cfg.Version != 1 {
		t.Errorf("Expected version 1, got %d", cfg.Version)
	}
	if len(cfg.Include) != 1 || cfg.Include[0] != "**/*.java" {
		t.Errorf("Expected include ['**/*.java'], got %v", cfg.Include)
	}
	expectedExclude := []string{"**/generated/**", "**/build/**", "**/target/**"}
	if len(cfg.Exclude) != len(expectedExclude) {
		t.Errorf("Expected exclude %v, got %v", expectedExclude, cfg.Exclude)
	}
	for i, exp := range expectedExclude {
		if cfg.Exclude[i] != exp {
			t.Errorf("Expected exclude[%d]='%s', got '%s'", i, exp, cfg.Exclude[i])
		}
	}
	if cfg.MinConfidence != 50 {
		t.Errorf("Expected MinConfidence 50, got %d", cfg.MinConfidence)
	}
	if !cfg.Frameworks.Spring || !cfg.Frameworks.Lombok || !cfg.Frameworks.JPA {
		t.Errorf("Expected all frameworks enabled, got Spring=%v Lombok=%v JPA=%v",
			cfg.Frameworks.Spring, cfg.Frameworks.Lombok, cfg.Frameworks.JPA)
	}
}

func TestParseValidConfig(t *testing.T) {
	yamlContent := `
version: 1
include:
  - "src/main/java/**/*.java"
exclude:
  - "**/generated/**"
  - "**/build/**"
min_confidence: 75
entry_points:
  - "*.main(String[])"
frameworks:
  spring: true
  lombok: false
  jpa: true
skip_annotations:
  - "javax.annotation.PostConstruct"
skip_paths:
  - "src/main/java/com/app/generated"
`
	cfg, err := Parse([]byte(yamlContent))
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if cfg.Version != 1 {
		t.Errorf("Expected version 1, got %d", cfg.Version)
	}
	if len(cfg.Include) != 1 || cfg.Include[0] != "src/main/java/**/*.java" {
		t.Errorf("Expected include ['src/main/java/**/*.java'], got %v", cfg.Include)
	}
	if len(cfg.Exclude) != 2 {
		t.Errorf("Expected 2 exclude patterns, got %d", len(cfg.Exclude))
	}
	if cfg.MinConfidence != 75 {
		t.Errorf("Expected MinConfidence 75, got %d", cfg.MinConfidence)
	}
	if len(cfg.EntryPoints) != 1 || cfg.EntryPoints[0] != "*.main(String[])" {
		t.Errorf("Expected entry_points ['*.main(String[])'], got %v", cfg.EntryPoints)
	}
	if !cfg.Frameworks.Spring || cfg.Frameworks.Lombok || !cfg.Frameworks.JPA {
		t.Errorf("Expected Spring=true, Lombok=false, JPA=true, got %+v", cfg.Frameworks)
	}
	if len(cfg.SkipAnnotations) != 1 || cfg.SkipAnnotations[0] != "javax.annotation.PostConstruct" {
		t.Errorf("Expected skip_annotations ['javax.annotation.PostConstruct'], got %v", cfg.SkipAnnotations)
	}
	if len(cfg.SkipPaths) != 1 || cfg.SkipPaths[0] != "src/main/java/com/app/generated" {
		t.Errorf("Expected skip_paths ['src/main/java/com/app/generated'], got %v", cfg.SkipPaths)
	}
}

func TestParseMissingFile(t *testing.T) {
	cfg, err := Load("/nonexistent/path/.distil.yml")
	if err != nil {
		t.Fatalf("Expected no error for missing file, got %v", err)
	}
	if cfg.Version != 1 {
		t.Errorf("Expected default version 1, got %d", cfg.Version)
	}
	if cfg.MinConfidence != 50 {
		t.Errorf("Expected default MinConfidence 50, got %d", cfg.MinConfidence)
	}
}

func TestUnsupportedVersion(t *testing.T) {
	yamlContent := `
version: 2
include:
  - "**/*.java"
`
	_, err := Parse([]byte(yamlContent))
	if err == nil {
		t.Fatal("Expected error for version != 1")
	}
	if err.Error() != "version must be 1" {
		t.Errorf("Expected 'version must be 1', got '%s'", err.Error())
	}
}

func TestMinConfidenceClamping(t *testing.T) {
	tests := []struct {
		name     string
		yaml     string
		expected int
	}{
		{
			name:     "negative clamped to 0",
			yaml:     "version: 1\nmin_confidence: -10",
			expected: 0,
		},
		{
			name:     "over 100 clamped to 100",
			yaml:     "version: 1\nmin_confidence: 150",
			expected: 100,
		},
		{
			name:     "valid 75 unchanged",
			yaml:     "version: 1\nmin_confidence: 75",
			expected: 75,
		},
		{
			name:     "zero defaults to 50",
			yaml:     "version: 1\nmin_confidence: 0",
			expected: 50,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tt.yaml))
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if cfg.MinConfidence != tt.expected {
				t.Errorf("Expected MinConfidence %d, got %d", tt.expected, cfg.MinConfidence)
			}
		})
	}
}

func TestShouldScan_ExcludePatterns(t *testing.T) {
	cfg := Default()
	cfg.Include = []string{"**/*.java"}
	cfg.Exclude = []string{"**/generated/**", "**/build/**", "**/target/**"}

	tests := []struct {
		path     string
		expected bool
		reason   string
	}{
		{"src/main/java/Foo.java", true, "normal java file should be scanned"},
		{"src/main/java/generated/Bar.java", false, "inside generated directory"},
		{"build/Foo.java", false, "inside build directory"},
		{"target/classes/Foo.java", false, "inside target directory"},
		{"src/test/java/Foo.java", true, "test file not excluded"},
	}

	for _, tt := range tests {
		result := cfg.ShouldScan(tt.path)
		if result != tt.expected {
			t.Errorf("ShouldScan(%q) = %v, want %v (%s)", tt.path, result, tt.expected, tt.reason)
		}
	}
}

func TestShouldScan_IncludePatterns(t *testing.T) {
	cfg := Default()
	cfg.Include = []string{"src/main/java/**/*.java"}
	cfg.Exclude = []string{}

	tests := []struct {
		path     string
		expected bool
		reason   string
	}{
		{"src/main/java/Foo.java", true, "matches src/main/java/**/*.java"},
		{"src/main/java/com/example/Foo.java", true, "matches nested path"},
		{"src/test/java/Foo.java", false, "not under src/main/java"},
		{"Foo.java", false, "no directory prefix"},
	}

	for _, tt := range tests {
		result := cfg.ShouldScan(tt.path)
		if result != tt.expected {
			t.Errorf("ShouldScan(%q) = %v, want %v (%s)", tt.path, result, tt.expected, tt.reason)
		}
	}
}

func TestShouldScan_DoubleStarPatterns(t *testing.T) {
	cfg := Default()
	cfg.Include = []string{"**/*.java"}
	cfg.Exclude = []string{}

	tests := []struct {
		path     string
		expected bool
		reason   string
	}{
		{"src/main/java/Foo.java", true, "any .java file at any depth"},
		{"src/main/java/com/example/Foo.java", true, "nested .java file"},
		{"Foo.java", true, "root .java file"},
		{"src/main/resources/application.properties", false, "not a .java file"},
	}

	for _, tt := range tests {
		result := cfg.ShouldScan(tt.path)
		if result != tt.expected {
			t.Errorf("ShouldScan(%q) = %v, want %v (%s)", tt.path, result, tt.expected, tt.reason)
		}
	}
}

func TestShouldScan_SingleStarPattern(t *testing.T) {
	cfg := Default()
	cfg.Include = []string{"*.java"}
	cfg.Exclude = []string{}

	tests := []struct {
		path     string
		expected bool
		reason   string
	}{
		{"Foo.java", true, "matches *.java at root"},
		{"src/main/java/Foo.java", false, "has directory prefix"},
		{"Bar.java", true, "another file at root"},
	}

	for _, tt := range tests {
		result := cfg.ShouldScan(tt.path)
		if result != tt.expected {
			t.Errorf("ShouldScan(%q) = %v, want %v (%s)", tt.path, result, tt.expected, tt.reason)
		}
	}
}

func TestShouldScan_NoIncludeDefaults(t *testing.T) {
	// When include is empty/nil, default to **/*.java
	cfg := Default()
	cfg.Include = []string{}

	result := cfg.ShouldScan("src/main/java/Foo.java")
	if !result {
		t.Errorf("Expected ShouldScan to return true for %s with default include", "src/main/java/Foo.java")
	}
}

func TestLoad_FileNotFound(t *testing.T) {
	cfg, err := Load("/path/that/does/not/exist/.distil.yml")
	if err != nil {
		t.Fatalf("Expected no error for missing file, got %v", err)
	}
	// Should return defaults
	if cfg.MinConfidence != 50 {
		t.Errorf("Expected default MinConfidence 50, got %d", cfg.MinConfidence)
	}
}

func TestLoad_ValidFile(t *testing.T) {
	// Create a temp file
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, ".distil.yml")
	err := os.WriteFile(configPath, []byte(`
version: 1
min_confidence: 80
`), 0644)
	if err != nil {
		t.Fatalf("Failed to create temp config file: %v", err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Unexpected error loading valid file: %v", err)
	}
	if cfg.MinConfidence != 80 {
		t.Errorf("Expected MinConfidence 80, got %d", cfg.MinConfidence)
	}
}

func TestParse_EmptyYAML(t *testing.T) {
	// Empty YAML should fail because version is required
	_, err := Parse([]byte(``))
	if err == nil {
		t.Fatal("Expected error for empty YAML (version is required)")
	}
	if err.Error() != "version must be 1" {
		t.Errorf("Expected 'version must be 1', got '%s'", err.Error())
	}
}

func TestParse_InvalidYAML(t *testing.T) {
	_, err := Parse([]byte("invalid: yaml: content: ["))
	if err == nil {
		t.Fatal("Expected error for invalid YAML")
	}
}

func TestConfigError(t *testing.T) {
	err := &ConfigError{Message: "test error"}
	if err.Error() != "test error" {
		t.Errorf("Expected 'test error', got '%s'", err.Error())
	}
}

func TestShouldScan_MultipleIncludePatterns(t *testing.T) {
	cfg := &Config{
		Include: []string{"src/main/**/*.java", "src/test/**/*.java"},
		Exclude: []string{},
	}

	tests := []struct {
		path     string
		expected bool
	}{
		{"src/main/java/Foo.java", true},
		{"src/test/java/BarTest.java", true},
		{"src/util/Foo.java", false},
	}

	for _, tt := range tests {
		result := cfg.ShouldScan(tt.path)
		if result != tt.expected {
			t.Errorf("ShouldScan(%q) = %v, want %v", tt.path, result, tt.expected)
		}
	}
}

func TestShouldScan_ExcludeOverridesInclude(t *testing.T) {
	cfg := &Config{
		Include: []string{"src/**/*.java"},
		Exclude: []string{"src/main/generated/**"},
	}

	// Should return false because it's excluded
	if cfg.ShouldScan("src/main/generated/Foo.java") {
		t.Errorf("Expected false for excluded path")
	}

	// Should return true because it's included but not excluded
	if !cfg.ShouldScan("src/main/java/Foo.java") {
		t.Errorf("Expected true for included path")
	}
}

func TestAutoDetectFrameworks_SpringPom(t *testing.T) {
	tmpDir := t.TempDir()
	pom := `<project>
	<dependencies>
		<dependency>
			<groupId>org.springframework.boot</groupId>
			<artifactId>spring-boot-starter-web</artifactId>
		</dependency>
	</dependencies>
</project>`
	if err := os.WriteFile(filepath.Join(tmpDir, "pom.xml"), []byte(pom), 0644); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}

	fc := AutoDetectFrameworks(tmpDir)
	if !fc.Spring {
		t.Errorf("Expected Spring=true, got false")
	}
	if fc.Lombok {
		t.Errorf("Expected Lombok=false, got true")
	}
	if fc.JPA {
		t.Errorf("Expected JPA=false, got true")
	}
}

func TestAutoDetectFrameworks_LombokPom(t *testing.T) {
	tmpDir := t.TempDir()
	pom := `<project>
	<dependencies>
		<dependency>
			<groupId>org.projectlombok</groupId>
			<artifactId>lombok</artifactId>
		</dependency>
	</dependencies>
</project>`
	if err := os.WriteFile(filepath.Join(tmpDir, "pom.xml"), []byte(pom), 0644); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}

	fc := AutoDetectFrameworks(tmpDir)
	if fc.Spring {
		t.Errorf("Expected Spring=false, got true")
	}
	if !fc.Lombok {
		t.Errorf("Expected Lombok=true, got false")
	}
	if fc.JPA {
		t.Errorf("Expected JPA=false, got true")
	}
}

func TestAutoDetectFrameworks_JPAPom(t *testing.T) {
	tmpDir := t.TempDir()
	pom := `<project>
	<dependencies>
		<dependency>
			<groupId>org.hibernate</groupId>
			<artifactId>hibernate-core</artifactId>
		</dependency>
	</dependencies>
</project>`
	if err := os.WriteFile(filepath.Join(tmpDir, "pom.xml"), []byte(pom), 0644); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}

	fc := AutoDetectFrameworks(tmpDir)
	if fc.Spring {
		t.Errorf("Expected Spring=false, got true")
	}
	if fc.Lombok {
		t.Errorf("Expected Lombok=false, got true")
	}
	if !fc.JPA {
		t.Errorf("Expected JPA=true, got false")
	}
}

func TestAutoDetectFrameworks_CommentedOutDep(t *testing.T) {
	dir := t.TempDir()
	pom := `<?xml version="1.0"?>
<project>
    <!-- org.springframework used to be here -->
    <dependencies>
        <dependency>
            <groupId>com.google.guava</groupId>
            <artifactId>guava</artifactId>
        </dependency>
    </dependencies>
</project>`
	if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte(pom), 0644); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}
	fc := AutoDetectFrameworks(dir)
	if fc.Spring {
		t.Errorf("Expected Spring=false when only in comment")
	}
}

func TestAutoDetectFrameworks_NoBuildFiles(t *testing.T) {
	tmpDir := t.TempDir()
	fc := AutoDetectFrameworks(tmpDir)
	if !fc.Spring || !fc.Lombok || !fc.JPA {
		t.Errorf("Expected all frameworks true when no build files found, got %+v", fc)
	}
}

func TestAutoDetectFrameworks_Gradle(t *testing.T) {
	tmpDir := t.TempDir()
	gradle := `dependencies {
	implementation 'org.springframework.boot:spring-boot-starter-web'
	compileOnly 'org.projectlombok:lombok'
	implementation 'javax.persistence:javax.persistence-api'
}`
	if err := os.WriteFile(filepath.Join(tmpDir, "build.gradle"), []byte(gradle), 0644); err != nil {
		t.Fatalf("failed to write build.gradle: %v", err)
	}

	fc := AutoDetectFrameworks(tmpDir)
	if !fc.Spring {
		t.Errorf("Expected Spring=true, got false")
	}
	if !fc.Lombok {
		t.Errorf("Expected Lombok=true, got false")
	}
	if !fc.JPA {
		t.Errorf("Expected JPA=true, got false")
	}
}

func TestFrameworksExplicitlySet(t *testing.T) {
	yamlContent := `
version: 1
frameworks:
  spring: true
  lombok: false
  jpa: true
`
	cfg, err := Parse([]byte(yamlContent))
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if !cfg.FrameworksSet {
		t.Errorf("Expected FrameworksSet=true when frameworks key is present")
	}
	if !cfg.Frameworks.Spring || cfg.Frameworks.Lombok || !cfg.Frameworks.JPA {
		t.Errorf("Expected Spring=true, Lombok=false, JPA=true, got %+v", cfg.Frameworks)
	}
}

func TestFrameworksNotSet(t *testing.T) {
	yamlContent := `
version: 1
`
	cfg, err := Parse([]byte(yamlContent))
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if cfg.FrameworksSet {
		t.Errorf("Expected FrameworksSet=false when frameworks key is absent")
	}
}

func TestAutoDetectFrameworks_PermissionError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("test requires non-root user")
	}
	dir := t.TempDir()
	pomPath := filepath.Join(dir, "pom.xml")
	if err := os.WriteFile(pomPath, []byte("<project><dependencies><dependency><groupId>com.example</groupId></dependency></dependencies></project>"), 0000); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}
	// Also create build.gradle with NO frameworks — if code falls through to gradle,
	// it would return all-false. If code correctly handles permission error, returns all-true.
	gradlePath := filepath.Join(dir, "build.gradle")
	if err := os.WriteFile(gradlePath, []byte("apply plugin: 'java'\n"), 0644); err != nil {
		t.Fatalf("failed to write build.gradle: %v", err)
	}

	fc := AutoDetectFrameworks(dir)
	// Permission error on pom.xml → conservative all-true (NOT fallthrough to gradle)
	if !fc.Spring || !fc.Lombok || !fc.JPA {
		t.Errorf("expected conservative all-true for permission error, got Spring=%v Lombok=%v JPA=%v", fc.Spring, fc.Lombok, fc.JPA)
	}
}

func TestAutoDetectFrameworks_NamespacedPom(t *testing.T) {
	dir := t.TempDir()
	pom := `<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0"
         xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
         xsi:schemaLocation="http://maven.apache.org/POM/4.0.0 http://maven.apache.org/xsd/maven-4.0.0.xsd">
    <modelVersion>4.0.0</modelVersion>
    <dependencies>
        <dependency>
            <groupId>org.springframework.boot</groupId>
            <artifactId>spring-boot-starter</artifactId>
        </dependency>
    </dependencies>
</project>`
	if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte(pom), 0644); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}
	fc := AutoDetectFrameworks(dir)
	if !fc.Spring {
		t.Errorf("expected Spring=true for namespaced pom.xml")
	}
}

func TestAutoDetectFrameworks_MalformedXML(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte("this is not xml"), 0644); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}
	fc := AutoDetectFrameworks(dir)
	if !fc.Spring || !fc.Lombok || !fc.JPA {
		t.Errorf("expected conservative all-true for malformed XML")
	}
}

func TestAutoDetectFrameworks_DependencyManagementOnly(t *testing.T) {
	dir := t.TempDir()
	pom := `<?xml version="1.0"?>
<project>
    <dependencyManagement>
        <dependencies>
            <dependency>
                <groupId>org.springframework.boot</groupId>
                <artifactId>spring-boot-dependencies</artifactId>
            </dependency>
        </dependencies>
    </dependencyManagement>
</project>`
	if err := os.WriteFile(filepath.Join(dir, "pom.xml"), []byte(pom), 0644); err != nil {
		t.Fatalf("failed to write pom.xml: %v", err)
	}
	fc := AutoDetectFrameworks(dir)
	if !fc.Spring {
		t.Errorf("expected Spring=true from dependencyManagement")
	}
}
