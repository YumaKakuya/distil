package detector

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/discovery"
	"github.com/YumaKakuya/distil/internal/parser"
)

func createL2Detector(t *testing.T, files map[string]string) *L2Detector {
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

	fileGraph := BuildFileGraph(parsedFiles)
	symbolGraph := BuildSymbolGraph(parsedFiles)
	return NewL2Detector(parsedFiles, fileGraph, symbolGraph, config.Default().Frameworks)
}

func findingForSymbol(findings []L2Finding, symbol string) *L2Finding {
	for _, f := range findings {
		if f.Symbol == symbol {
			return &f
		}
	}
	return nil
}

func TestL2_PublicClassUnused(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
public class Main {
    public static void main(String[] args) {}
}
`,
		"com/app/Unused.java": `package com.app;
public class Unused {
}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()

	f := findingForSymbol(findings, "com.app.Unused")
	if f == nil {
		t.Fatalf("expected Unused to be detected")
	}
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95, got %d", f.Confidence)
	}
	if f.Line != 2 {
		t.Errorf("expected line 2, got %d", f.Line)
	}
}

func TestL2_PublicClassImported(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
import com.app.Used;
public class Main {
    public static void main(String[] args) {
        Used u = new Used();
    }
}
`,
		"com/app/Used.java": `package com.app;
public class Used {
}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()

	if findingForSymbol(findings, "com.app.Used") != nil {
		t.Errorf("expected Used to NOT be detected")
	}
}

func TestL2_PublicClassExtended(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
import com.app.Child;
public class Main {
    public static void main(String[] args) {
        Child c = new Child();
    }
}
`,
		"com/app/Parent.java": `package com.app;
public class Parent {
}
`,
		"com/app/Child.java": `package com.app;
public class Child extends Parent {
}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()

	if findingForSymbol(findings, "com.app.Parent") != nil {
		t.Errorf("expected Parent to NOT be detected (has subtype Child)")
	}

	// Child is used (imported by Main) so should not be detected either
	if findingForSymbol(findings, "com.app.Child") != nil {
		t.Errorf("expected Child to NOT be detected")
	}
}

func TestL2_NestedClassUnused(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
import com.app.Outer;
public class Main {
    public static void main(String[] args) {
        Outer o = new Outer();
    }
}
`,
		"com/app/Outer.java": `package com.app;
public class Outer {
    public static class Inner {
    }
}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()

	// Outer should not be detected (imported by Main)
	if findingForSymbol(findings, "com.app.Outer") != nil {
		t.Errorf("expected Outer to NOT be detected")
	}

	// Inner should be detected (not referenced)
	f := findingForSymbol(findings, "com.app.Outer.Inner")
	if f == nil {
		t.Fatalf("expected Inner to be detected")
	}
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95, got %d", f.Confidence)
	}
}

func TestL2_NonPublicClass(t *testing.T) {
	files := map[string]string{
		"com/app/PackagePrivate.java": `package com.app;
class PackagePrivate {
}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()

	if findingForSymbol(findings, "com.app.PackagePrivate") != nil {
		t.Errorf("expected PackagePrivate to NOT be detected")
	}
}

func TestL2_SpringServiceUnused(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
public class Main {
    public static void main(String[] args) {}
}
`,
		"com/app/MyService.java": `package com.app;
import org.springframework.stereotype.Service;
@Service
public class MyService {}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()
	f := findingForSymbol(findings, "com.app.MyService")
	if f == nil {
		t.Fatalf("expected MyService to be detected")
	}
	// Project has no @Autowired at all → indeterminate, base Spring component confidence 50%
	if f.Confidence != 50 {
		t.Errorf("expected confidence 50, got %d", f.Confidence)
	}
}

func TestL2_SpringConfigurationPropertiesSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/Props.java": `package com.app;
import org.springframework.boot.context.properties.ConfigurationProperties;
@ConfigurationProperties(prefix = "app")
public class Props {}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()
	if findingForSymbol(findings, "com.app.Props") != nil {
		t.Errorf("expected @ConfigurationProperties class to be skipped")
	}
}

func TestL2_SpringAspectSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/LoggingAspect.java": `package com.app;
import org.aspectj.lang.annotation.Aspect;
@Aspect
public class LoggingAspect {}
`,
	}
	detector := createL2Detector(t, files)
	findings := detector.Detect()
	if findingForSymbol(findings, "com.app.LoggingAspect") != nil {
		t.Errorf("expected @Aspect class to be skipped")
	}
}

// REQ-SPRING-002: @Component not autowired anywhere in a project that DOES use @Autowired → 70%
func TestL2_SpringComponentNotAutowired70(t *testing.T) {
	files := map[string]string{
		"com/main/Main.java": `package com.main;
public class Main {
    public static void main(String[] args) {}
}
`,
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
	detector := createL2Detector(t, files)
	findings := detector.Detect()
	f := findingForSymbol(findings, "com.app.OrphanComponent")
	if f == nil {
		t.Fatalf("expected OrphanComponent to be detected")
	}
	if f.Confidence != 70 {
		t.Errorf("expected confidence 70, got %d", f.Confidence)
	}
}
