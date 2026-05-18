package parser

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParser_MethodReturnType(t *testing.T) {
	dir := t.TempDir()
	javaFile := filepath.Join(dir, "TestClass.java")
	content := `package com.test;
public class TestClass {
    public static void main(String[] args) {}
    public int getCount() { return 0; }
    private String getName() { return ""; }
    public boolean isActive() { return true; }
    public double getValue() { return 0.0; }
    public TestClass() {}
    public java.util.List<String> getList() { return null; }
    public String[] getArray() { return null; }
}
`
	if err := os.WriteFile(javaFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	pf, err := ParseFile(javaFile)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}

	if len(pf.Methods) != 8 {
		t.Fatalf("expected 8 methods, got %d", len(pf.Methods))
	}

	cases := []struct {
		name       string
		returnType string
	}{
		{"main", "void"},
		{"getCount", "int"},
		{"getName", "String"},
		{"isActive", "boolean"},
		{"getValue", "double"},
		{"TestClass", ""}, // constructor
		{"getList", "java.util.List<String>"},
		{"getArray", "String[]"},
	}

	for _, c := range cases {
		found := false
		for _, m := range pf.Methods {
			if m.Name == c.name {
				found = true
				if m.ReturnType != c.returnType {
					t.Errorf("method %s: expected return type %q, got %q", c.name, c.returnType, m.ReturnType)
				}
				break
			}
		}
		if !found {
			t.Errorf("method %s not found", c.name)
		}
	}
}

func TestParser_AnnotatedReturnType(t *testing.T) {
	dir := t.TempDir()
	javaFile := filepath.Join(dir, "AnnotatedClass.java")
	content := `package com.test;
public class AnnotatedClass {
    @Nullable
    public String annotatedReturn() { return null; }
}
`
	if err := os.WriteFile(javaFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	pf, err := ParseFile(javaFile)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}

	var found bool
	for _, m := range pf.Methods {
		if m.Name == "annotatedReturn" {
			found = true
			if m.ReturnType != "String" {
				t.Errorf("expected return type 'String', got %q", m.ReturnType)
			}
			if !hasAnnotationInList(m.Annotations, "Nullable") {
				t.Errorf("expected annotation 'Nullable', got %v", m.Annotations)
			}
			break
		}
	}
	if !found {
		t.Errorf("method annotatedReturn not found")
	}
}

func hasAnnotationInList(anns []string, name string) bool {
	for _, a := range anns {
		if a == name {
			return true
		}
	}
	return false
}

func TestParser_HasReflection_InCode(t *testing.T) {
	dir := t.TempDir()
	javaFile := filepath.Join(dir, "Reflective.java")
	content := `package com.app;
public class Reflective {
    public void bar() throws Exception {
        Class.forName("com.app.Bar");
    }
}`
	if err := os.WriteFile(javaFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	pf, err := ParseFile(javaFile)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if !pf.HasReflection {
		t.Errorf("expected HasReflection=true for actual reflection call")
	}
}

func TestParser_HasReflection_InComment(t *testing.T) {
	dir := t.TempDir()
	javaFile := filepath.Join(dir, "Commented.java")
	content := `package com.app;
public class Commented {
    // Class.forName is used elsewhere
    public void bar() {}
}`
	if err := os.WriteFile(javaFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	pf, err := ParseFile(javaFile)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if pf.HasReflection {
		t.Errorf("expected HasReflection=false for reflection in comment")
	}
}

func TestParser_HasReflection_InString(t *testing.T) {
	dir := t.TempDir()
	javaFile := filepath.Join(dir, "StringLiteral.java")
	content := `package com.app;
public class StringLiteral {
    public void bar() {
        String s = "Class.forName";
    }
}`
	if err := os.WriteFile(javaFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	pf, err := ParseFile(javaFile)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if pf.HasReflection {
		t.Errorf("expected HasReflection=false for reflection in string literal")
	}
}

func TestParser_HasReflection_GetMethod(t *testing.T) {
	dir := t.TempDir()
	javaFile := filepath.Join(dir, "GetMethod.java")
	content := `package com.app;
public class GetMethod {
    public void bar() throws Exception {
        this.getClass().getMethod("test");
    }
}`
	if err := os.WriteFile(javaFile, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	pf, err := ParseFile(javaFile)
	if err != nil {
		t.Fatalf("ParseFile failed: %v", err)
	}
	if !pf.HasReflection {
		t.Errorf("expected HasReflection=true for getMethod call")
	}
}
