package detector

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/discovery"
	"github.com/YumaKakuya/distil/internal/parser"
)

// createTestDetector creates an L1Detector from a map of file paths to contents.
func createTestDetector(t *testing.T, files map[string]string) *L1Detector {
	t.Helper()
	dir := t.TempDir()
	for path, content := range files {
		fullPath := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
			t.Fatalf("failed to create dir for %s: %v", path, err)
		}
		if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
			t.Fatalf("failed to write %s: %v", path, err)
		}
	}

	javaFiles, err := discovery.FindJavaFiles(dir)
	if err != nil {
		t.Fatalf("discovery failed: %v", err)
	}

	var parsedFiles []*parser.ParsedFile
	for _, path := range javaFiles {
		pf, err := parser.ParseFile(path)
		if err != nil {
			t.Fatalf("parse failed for %s: %v", path, err)
		}
		parsedFiles = append(parsedFiles, pf)
	}

	g := BuildFileGraph(parsedFiles)
	ep := NewEntryPointDetector(config.Default())
	detector := NewL1Detector(g, ep, config.Default().Frameworks)
	detector.files = parsedFiles

	return detector
}

// findingForFile returns the finding for a file path, or nil if not found.
func findingForFile(findings []L1Finding, path string) *L1Finding {
	for _, f := range findings {
		if filepath.Base(f.File) == filepath.Base(path) {
			return &f
		}
	}
	return nil
}

func TestL1_SimpleOrphan(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
import com.a.A;
public class Main {
    public static void main(String[] args) {}
}
`,
		"com/a/A.java": `package com.a;
import com.b.B;
public class A {}
`,
		"com/b/B.java": `package com.b;
public class B {}
`,
		"com/c/C.java": `package com.c;
public class C {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()

	// C should be orphan
	cFinding := findingForFile(findings, "C.java")
	if cFinding == nil {
		t.Fatalf("expected C.java to be detected as orphan")
	}
	if cFinding.Confidence != 100 {
		t.Errorf("expected C confidence 100, got %d", cFinding.Confidence)
	}

	// B should not be orphan (imported by A, and A is not orphan because Main imports A)
	if findingForFile(findings, "B.java") != nil {
		t.Errorf("expected B.java to NOT be an orphan")
	}

	// A should not be orphan (imported by Main, which is entry point)
	if findingForFile(findings, "A.java") != nil {
		t.Errorf("expected A.java to NOT be an orphan")
	}
}

func TestL1_EntryPointNotOrphan(t *testing.T) {
	files := map[string]string{
		"com/app/Main.java": `package com.app;
import org.springframework.boot.autoconfigure.SpringBootApplication;
@SpringBootApplication
public class Main {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()

	if len(findings) != 0 {
		t.Errorf("expected 0 findings for entry point file, got %d", len(findings))
	}
}

func TestL1_ChainOrphan(t *testing.T) {
	files := map[string]string{
		"com/a/A.java": `package com.a;
import com.b.B;
public class A {}
`,
		"com/b/B.java": `package com.b;
public class B {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()

	// A should be orphan (100%)
	aFinding := findingForFile(findings, "A.java")
	if aFinding == nil {
		t.Fatalf("expected A.java to be detected as orphan")
	}
	if aFinding.Confidence != 100 {
		t.Errorf("expected A confidence 100, got %d", aFinding.Confidence)
	}

	// B should be chain orphan (90%)
	bFinding := findingForFile(findings, "B.java")
	if bFinding == nil {
		t.Fatalf("expected B.java to be detected as chain orphan")
	}
	if bFinding.Confidence != 90 {
		t.Errorf("expected B confidence 90, got %d", bFinding.Confidence)
	}
	if bFinding.Reason != "Chain orphan. Only referenced by orphan file." {
		t.Errorf("unexpected B reason: %s", bFinding.Reason)
	}
}

func TestL1_WildcardImport(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
import com.main.A;
public class Main {
    public static void main(String[] args) {}
}
`,
		"com/main/A.java": `package com.main;
import com.app.util.*;
public class A {}
`,
		"com/app/util/B.java": `package com.app.util;
public class B {}
`,
		"com/app/util/C.java": `package com.app.util;
public class C {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()

	// B and C should not be orphans because A references them via wildcard
	if findingForFile(findings, "B.java") != nil {
		t.Errorf("expected B.java to NOT be an orphan (referenced by A via wildcard)")
	}
	if findingForFile(findings, "C.java") != nil {
		t.Errorf("expected C.java to NOT be an orphan (referenced by A via wildcard)")
	}
}

func TestL1_SamePackageReference(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
import com.app.A;
public class Main {
    public static void main(String[] args) {}
}
`,
		"com/app/A.java": `package com.app;
public class A {
    private B b;
}
`,
		"com/app/B.java": `package com.app;
public class B {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()

	// B should not be orphan because A references it (same package)
	if findingForFile(findings, "B.java") != nil {
		t.Errorf("expected B.java to NOT be an orphan (referenced by A in same package)")
	}

	// A should not be orphan because Main references it
	if findingForFile(findings, "A.java") != nil {
		t.Errorf("expected A.java to NOT be an orphan (referenced by Main)")
	}
}

func TestL1_ReflectionReducesConfidence(t *testing.T) {
	files := map[string]string{
		"com/app/Reflective.java": `package com.app;
public class Reflective {
    public void run() throws Exception {
        Class.forName("com.app.Something");
    }
}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()

	f := findingForFile(findings, "Reflective.java")
	if f == nil {
		t.Fatalf("expected Reflective.java to be detected as orphan")
	}
	if f.Confidence != 70 {
		t.Errorf("expected confidence 70, got %d", f.Confidence)
	}
}

func TestL1_SpringComponentReducesConfidence(t *testing.T) {
	files := map[string]string{
		"com/app/ComponentClass.java": `package com.app;
import org.springframework.stereotype.Component;
@Component
public class ComponentClass {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()

	f := findingForFile(findings, "ComponentClass.java")
	if f == nil {
		t.Fatalf("expected ComponentClass.java to be detected as orphan")
	}
	if f.Confidence != 50 {
		t.Errorf("expected confidence 50, got %d", f.Confidence)
	}
}

func TestL1_SpringConfigurationPropertiesSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/Props.java": `package com.app;
import org.springframework.boot.context.properties.ConfigurationProperties;
@ConfigurationProperties(prefix = "app")
public class Props {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()
	if findingForFile(findings, "Props.java") != nil {
		t.Errorf("expected @ConfigurationProperties class to be skipped")
	}
}

func TestL1_SpringAspectSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/LoggingAspect.java": `package com.app;
import org.aspectj.lang.annotation.Aspect;
@Aspect
public class LoggingAspect {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()
	if findingForFile(findings, "LoggingAspect.java") != nil {
		t.Errorf("expected @Aspect class to be skipped")
	}
}

// REQ-SPRING-002: @Component not autowired anywhere in a project that DOES use @Autowired → 70%
func TestL1_SpringComponentNotAutowired70(t *testing.T) {
	files := map[string]string{
		"com/app/OrphanComponent.java": `package com.app;
import org.springframework.stereotype.Component;
@Component
public class OrphanComponent {}
`,
		"com/app/Consumer.java": `package com.app;
import org.springframework.beans.factory.annotation.Autowired;
public class Consumer {
    @Autowired
    private OtherService svc;
}
`,
		"com/app/OtherService.java": `package com.app;
public class OtherService {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()
	f := findingForFile(findings, "OrphanComponent.java")
	if f == nil {
		t.Fatalf("expected OrphanComponent.java to be detected")
	}
	if f.Confidence != 70 {
		t.Errorf("expected confidence 70, got %d", f.Confidence)
	}
}

// REQ-GRAPH-004: cyclic orphans (files in cycle with no external references)
func TestL1_CyclicOrphan(t *testing.T) {
	files := map[string]string{
		"com/app/A.java": `package com.app;
import com.app.B;
public class A {}
`,
		"com/app/B.java": `package com.app;
import com.app.A;
public class B {}
`,
	}
	detector := createTestDetector(t, files)
	findings := detector.Detect()
	fA := findingForFile(findings, "A.java")
	fB := findingForFile(findings, "B.java")
	if fA == nil {
		t.Errorf("expected A.java to be detected as cyclic orphan")
	}
	if fB == nil {
		t.Errorf("expected B.java to be detected as cyclic orphan")
	}
	if fA != nil && !strings.Contains(fA.Reason, "Cyclic") {
		t.Errorf("expected cyclic orphan reason, got: %s", fA.Reason)
	}
}
