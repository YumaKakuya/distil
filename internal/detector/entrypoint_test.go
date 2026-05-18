package detector

import (
	"testing"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/parser"
)

func TestEntryPointClass_SpringBoot(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	class := parser.ClassInfo{
		Name:        "MyApplication",
		Annotations: []string{"SpringBootApplication"},
	}

	if !detector.IsEntryPointClass(class) {
		t.Errorf("Expected class with @SpringBootApplication to be an entry point")
	}
}

func TestEntryPointClass_Controller(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	class := parser.ClassInfo{
		Name:        "MyController",
		Annotations: []string{"Controller"},
	}

	if !detector.IsEntryPointClass(class) {
		t.Errorf("Expected class with @Controller to be an entry point")
	}
}

func TestEntryPointClass_Plain(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	class := parser.ClassInfo{
		Name:        "PlainClass",
		Annotations: []string{},
	}

	if detector.IsEntryPointClass(class) {
		t.Errorf("Expected plain class to NOT be an entry point")
	}
}

func TestEntryPointMethod_Main(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:       "main",
		Modifiers:  []string{"public", "static"},
		ReturnType: "void",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String[]"},
		},
	}

	class := parser.ClassInfo{Name: "MainClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected main(String[]) to be an entry point")
	}
}

func TestEntryPointMethod_MainWrongParams(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	// main() without args should NOT be an entry point
	method := parser.MethodInfo{
		Name:   "main",
		Params: []parser.ParamInfo{},
	}

	class := parser.ClassInfo{Name: "MainClass"}

	if detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected main() without args to NOT be an entry point")
	}
}

func TestEntryPointMethod_MainVarArgs(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	// main(String... args) should also be an entry point
	method := parser.MethodInfo{
		Name:       "main",
		Modifiers:  []string{"public", "static"},
		ReturnType: "void",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String..."},
		},
	}

	class := parser.ClassInfo{Name: "MainClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected main(String...) to be an entry point")
	}
}

func TestEntryPointMethod_MainNonPublic(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	// private static void main(String[] args) → NOT entry point
	method := parser.MethodInfo{
		Name:       "main",
		Modifiers:  []string{"private", "static"},
		ReturnType: "void",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String[]"},
		},
	}

	class := parser.ClassInfo{Name: "MainClass"}

	if detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected private static main(String[]) to NOT be an entry point")
	}
}

func TestEntryPointMethod_MainNonStatic(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	// public void main(String[] args) → NOT entry point
	method := parser.MethodInfo{
		Name:       "main",
		Modifiers:  []string{"public"},
		ReturnType: "void",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String[]"},
		},
	}

	class := parser.ClassInfo{Name: "MainClass"}

	if detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected public non-static main(String[]) to NOT be an entry point")
	}
}

func TestEntryPointMethod_MainPublicStatic(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	// public static void main(String[] args) → IS entry point
	method := parser.MethodInfo{
		Name:       "main",
		Modifiers:  []string{"public", "static"},
		ReturnType: "void",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String[]"},
		},
	}

	class := parser.ClassInfo{Name: "MainClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected public static main(String[]) to be an entry point")
	}
}

func TestEntryPointMethod_MainNonVoid(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	// public static int main(String[] args) → NOT entry point
	method := parser.MethodInfo{
		Name:       "main",
		Modifiers:  []string{"public", "static"},
		ReturnType: "int",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String[]"},
		},
	}

	class := parser.ClassInfo{Name: "MainClass"}

	if detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected non-void main to NOT be an entry point")
	}
}

func TestEntryPointMethod_TestAnnotation(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "testMethod",
		Annotations: []string{"Test"},
	}

	class := parser.ClassInfo{Name: "TestClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @Test method to be an entry point")
	}
}

func TestEntryPointMethod_Scheduled(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "scheduledTask",
		Annotations: []string{"Scheduled"},
	}

	class := parser.ClassInfo{Name: "ScheduledClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @Scheduled method to be an entry point")
	}
}

func TestEntryPointMethod_Servlet(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name: "doGet",
	}

	class := parser.ClassInfo{
		Name:    "MyServlet",
		Extends: "HttpServlet",
	}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected doGet in class extending HttpServlet to be an entry point")
	}
}

func TestEntryPointMethod_ServletNoExtends(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name: "doGet",
	}

	class := parser.ClassInfo{
		Name: "PlainClass",
	}

	if detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected doGet in plain class (no extends HttpServlet) to NOT be an entry point")
	}
}

func TestEntryPointMethod_GetMapping(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "getUser",
		Annotations: []string{"GetMapping"},
	}

	class := parser.ClassInfo{Name: "UserController"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @GetMapping method to be an entry point")
	}
}

func TestUserDefined_Annotation(t *testing.T) {
	cfg := &config.Config{
		EntryPoints: []string{"@CustomAnnotation"},
	}
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "customMethod",
		Annotations: []string{"CustomAnnotation"},
	}

	class := parser.ClassInfo{Name: "CustomClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected method with user-defined @CustomAnnotation to be an entry point")
	}
}

func TestUserDefined_MethodSignature(t *testing.T) {
	cfg := &config.Config{
		EntryPoints: []string{"customMain"},
	}
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name: "customMain",
	}

	class := parser.ClassInfo{Name: "CustomClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected user-defined customMain method to be an entry point")
	}
}

func TestUserDefined_MethodSignatureWithParams(t *testing.T) {
	cfg := &config.Config{
		EntryPoints: []string{"*.main(String[])"},
	}
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name: "main",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String[]"},
		},
	}

	class := parser.ClassInfo{Name: "AnyClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected *.main(String[]) pattern to match main method")
	}
}

func TestEntryPointMethod_PostMapping(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "createUser",
		Annotations: []string{"PostMapping"},
	}

	class := parser.ClassInfo{Name: "UserController"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @PostMapping method to be an entry point")
	}
}

func TestEntryPointMethod_EventListener(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "handleEvent",
		Annotations: []string{"EventListener"},
	}

	class := parser.ClassInfo{Name: "EventHandler"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @EventListener method to be an entry point")
	}
}

func TestEntryPointMethod_ParameterizedTest(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "parameterizedTest",
		Annotations: []string{"ParameterizedTest"},
	}

	class := parser.ClassInfo{Name: "TestClass"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @ParameterizedTest method to be an entry point")
	}
}

func TestEntryPointClass_RestController(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	class := parser.ClassInfo{
		Name:        "MyRestController",
		Annotations: []string{"RestController"},
	}

	if !detector.IsEntryPointClass(class) {
		t.Errorf("Expected class with @RestController to be an entry point")
	}
}

func TestEntryPointMethod_DeleteMapping(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "deleteUser",
		Annotations: []string{"DeleteMapping"},
	}

	class := parser.ClassInfo{Name: "UserController"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @DeleteMapping method to be an entry point")
	}
}

func TestEntryPointMethod_PatchMapping(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "patchUser",
		Annotations: []string{"PatchMapping"},
	}

	class := parser.ClassInfo{Name: "UserController"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @PatchMapping method to be an entry point")
	}
}

func TestEntryPointMethod_RequestMapping(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name:        "handleRequest",
		Annotations: []string{"RequestMapping"},
	}

	class := parser.ClassInfo{Name: "UserController"}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected @RequestMapping method to be an entry point")
	}
}

func TestEntryPointMethod_Servlet_doPost(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name: "doPost",
	}

	class := parser.ClassInfo{
		Name:    "MyServlet",
		Extends: "javax.servlet.http.HttpServlet",
	}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected doPost in class extending javax.servlet.http.HttpServlet to be an entry point")
	}
}

func TestEntryPointMethod_Servlet_service(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	method := parser.MethodInfo{
		Name: "service",
	}

	class := parser.ClassInfo{
		Name:    "MyServlet",
		Extends: "HttpServlet",
	}

	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected service in class extending HttpServlet to be an entry point")
	}
}

func TestUserDefined_MultiplePatterns(t *testing.T) {
	cfg := &config.Config{
		EntryPoints: []string{
			"@CustomAnnotation",
			"customMain",
			"*.main(String[])",
		},
	}
	detector := NewEntryPointDetector(cfg)

	// Test custom annotation
	method1 := parser.MethodInfo{
		Name:        "annotatedMethod",
		Annotations: []string{"CustomAnnotation"},
	}
	class1 := parser.ClassInfo{Name: "Class1"}
	if !detector.IsEntryPointMethod(class1, method1) {
		t.Errorf("Expected method with @CustomAnnotation to be entry point")
	}

	// Test custom method name
	method2 := parser.MethodInfo{Name: "customMain"}
	class2 := parser.ClassInfo{Name: "Class2"}
	if !detector.IsEntryPointMethod(class2, method2) {
		t.Errorf("Expected customMain method to be entry point")
	}

	// Test wildcard signature
	method3 := parser.MethodInfo{
		Name: "main",
		Params: []parser.ParamInfo{
			{Name: "args", Type: "String[]"},
		},
	}
	class3 := parser.ClassInfo{Name: "Class3"}
	if !detector.IsEntryPointMethod(class3, method3) {
		t.Errorf("Expected *.main(String[]) pattern to match")
	}
}

func TestEntryPointMethod_AnnotationWithFullQualifiedName(t *testing.T) {
	cfg := config.Default()
	detector := NewEntryPointDetector(cfg)

	// Annotation with full qualified name should still match by suffix
	method := parser.MethodInfo{
		Name:        "testMethod",
		Annotations: []string{"org.junit.jupiter.api.Test"},
	}

	class := parser.ClassInfo{Name: "TestClass"}

	// The built-in pattern is "Test", and the annotation ends with "Test"
	if !detector.IsEntryPointMethod(class, method) {
		t.Errorf("Expected method with @org.junit.jupiter.api.Test to be an entry point (suffix match)")
	}
}
