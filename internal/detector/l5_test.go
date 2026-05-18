package detector

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
)

// createTestL5Detector creates an L5Detector from a map of file paths to contents.
func createTestL5Detector(t *testing.T, files map[string]string, pomXML string) *L5Detector {
	t.Helper()
	dir := t.TempDir()

	// Write Java files
	for path, content := range files {
		fullPath := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			t.Fatalf("failed to create dir for %s: %v", path, err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("failed to write %s: %v", path, err)
		}
	}

	// Write pom.xml
	if pomXML != "" {
		pomPath := filepath.Join(dir, "pom.xml")
		if err := os.WriteFile(pomPath, []byte(pomXML), 0644); err != nil {
			t.Fatalf("failed to write pom.xml: %v", err)
		}
	}

	detector, err := NewL5Detector(dir)
	if err != nil {
		t.Fatalf("NewL5Detector failed: %v", err)
	}
	return detector
}

// findingForDep returns the finding for a groupId:artifactId, or nil if not found.
func findingForDep(findings []L5Finding, groupID, artifactID string) *L5Finding {
	for _, f := range findings {
		if f.GroupID == groupID && f.ArtifactID == artifactID {
			return &f
		}
	}
	return nil
}

// hasUnmapped returns true if any finding has "unmapped" modifier.
func hasUnmapped(findings []L5Finding) bool {
	for _, f := range findings {
		for _, m := range f.Modifiers {
			if m == "unmapped" {
				return true
			}
		}
	}
	return false
}

func TestL5_UnusedDependency_100Percent(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>org.springframework</groupId>
    <artifactId>spring-core</artifactId>
    <version>6.0.0</version>
  </dependency>
</dependencies>
</project>`

	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	findings := detector.Detect()

	// spring-core should be detected with 100% confidence
	f := findingForDep(findings, "org.springframework", "spring-core")
	if f == nil {
		t.Fatalf("expected spring-core to be detected as unused")
	}
	if f.Confidence != 100 {
		t.Errorf("expected confidence 100, got %d", f.Confidence)
	}
}

func TestL5_UsedDependency_NotDetected(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>org.springframework</groupId>
    <artifactId>spring-core</artifactId>
    <version>6.0.0</version>
  </dependency>
</dependencies>
</project>`

	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
import org.springframework.core.SpringCore;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	findings := detector.Detect()

	// spring-core should NOT be detected (imported)
	f := findingForDep(findings, "org.springframework", "spring-core")
	if f != nil {
		t.Errorf("expected spring-core to NOT be detected (imports found)")
	}
}

func TestL5_RuntimeScope_Skipped(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>org.springframework</groupId>
    <artifactId>spring-jdbc</artifactId>
    <version>6.0.0</version>
    <scope>runtime</scope>
  </dependency>
</dependencies>
</project>`

	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	findings := detector.Detect()

	// runtime scoped deps should be skipped
	f := findingForDep(findings, "org.springframework", "spring-jdbc")
	if f != nil {
		t.Errorf("expected runtime scoped dep to be skipped, got confidence %d", f.Confidence)
	}
}

func TestL5_ProvidedScope_70Percent(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>javax.servlet</groupId>
    <artifactId>javax.servlet-api</artifactId>
    <version>4.0.0</version>
    <scope>provided</scope>
  </dependency>
</dependencies>
</project>`

	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	findings := detector.Detect()

	// provided scope with 0 imports → 70%
	// javax.servlet-api maps to javax.servlet
	f := findingForDep(findings, "javax.servlet", "javax.servlet-api")
	if f == nil {
		t.Fatalf("expected javax.servlet-api to be detected (provided scope, 0 imports)")
	}
	if f.Confidence != 70 {
		t.Errorf("expected confidence 70 for provided scope, got %d", f.Confidence)
	}
}

func TestL5_SpringBootStarter_50Percent(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>org.springframework.boot</groupId>
    <artifactId>spring-boot-starter-web</artifactId>
    <version>3.0.0</version>
  </dependency>
</dependencies>
</project>`

	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	findings := detector.Detect()

	// Spring Boot starter → 50%
	f := findingForDep(findings, "org.springframework.boot", "spring-boot-starter-web")
	if f == nil {
		t.Fatalf("expected spring-boot-starter-web to be detected")
	}
	if f.Confidence != 50 {
		t.Errorf("expected confidence 50 for Spring Boot starter, got %d", f.Confidence)
	}
}

func TestL5_UnknownGroupId_Unmapped(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>com.unknown.lib</groupId>
    <artifactId>unknown-artifact</artifactId>
    <version>1.0.0</version>
  </dependency>
</dependencies>
</project>`

	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	_ = detector.Detect()

	// Unknown groupId → skipped with "unmapped" record
	if !hasUnmapped(detector.Unmapped()) {
		t.Errorf("expected unmapped modifier for unknown groupId")
	}
}

func TestL5_TestImplementation_OnlyChecksTestSources(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>org.junit.jupiter</groupId>
    <artifactId>junit-jupiter-api</artifactId>
    <version>5.9.0</version>
    <scope>test</scope>
  </dependency>
</dependencies>
</project>`

	// No test files, only main
	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	findings := detector.Detect()

	// test scope dep with 0 test imports → should be detected
	f := findingForDep(findings, "org.junit.jupiter", "junit-jupiter-api")
	if f == nil {
		t.Fatalf("expected junit-jupiter-api to be detected (no test imports)")
	}
	if f.Confidence != 100 {
		t.Errorf("expected confidence 100 for unused test dep, got %d", f.Confidence)
	}
}

func TestL5_TestImplementation_DetectedWhenNoTestImports(t *testing.T) {
	pom := `<project>
<dependencies>
  <dependency>
    <groupId>org.junit.jupiter</groupId>
    <artifactId>junit-jupiter-api</artifactId>
    <version>5.9.0</version>
    <scope>test</scope>
  </dependency>
</dependencies>
</project>`

	// Only main file, no test file
	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, pom)
	findings := detector.Detect()

	// No test imports exist → dep should be detected
	f := findingForDep(findings, "org.junit.jupiter", "junit-jupiter-api")
	if f == nil {
		t.Fatalf("expected junit-jupiter-api to be detected (no test imports)")
	}
}

func TestL5_NoPom(t *testing.T) {
	files := map[string]string{
		"src/main/java/com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}

	detector := createTestL5Detector(t, files, "")
	findings := detector.Detect()

	if len(findings) != 0 {
		t.Errorf("expected 0 findings when no pom.xml exists, got %d", len(findings))
	}
}

// Test XML parsing correctness
func TestL5_PomXML_Parsing(t *testing.T) {
	pom := `<project>
<groupId>com.test</groupId>
<artifactId>test-artifact</artifactId>
<version>1.0.0</version>
<dependencies>
  <dependency>
    <groupId>org.springframework</groupId>
    <artifactId>spring-core</artifactId>
    <scope>compile</scope>
  </dependency>
  <dependency>
    <groupId>com.google.guava</groupId>
    <artifactId>guava</artifactId>
    <optional>true</optional>
  </dependency>
</dependencies>
<dependencyManagement>
<dependencies>
  <dependency>
    <groupId>org.apache.commons</groupId>
    <artifactId>commons-lang3</artifactId>
    <version>3.12.0</version>
  </dependency>
</dependencies>
</dependencyManagement>
</project>`

	var parsed pomXML
	err := xml.Unmarshal([]byte(pom), &parsed)
	if err != nil {
		t.Fatalf("xml.Unmarshal failed: %v", err)
	}

	if len(parsed.Dependencies) != 2 {
		t.Errorf("expected 2 regular dependencies, got %d", len(parsed.Dependencies))
	}

	if len(parsed.DependencyMgmt) != 1 {
		t.Errorf("expected 1 dependencyManagement entry, got %d", len(parsed.DependencyMgmt))
	}

	// Check spring-core
	found := false
	for _, dep := range parsed.Dependencies {
		if dep.GroupID == "org.springframework" && dep.ArtifactID == "spring-core" {
			found = true
			if dep.Scope != "compile" {
				t.Errorf("expected scope 'compile', got %q", dep.Scope)
			}
		}
		if dep.GroupID == "com.google.guava" && dep.ArtifactID == "guava" {
			if dep.Optional != "true" {
				t.Errorf("expected optional 'true', got %q", dep.Optional)
			}
		}
	}
	if !found {
		t.Error("spring-core dependency not found")
	}
}
