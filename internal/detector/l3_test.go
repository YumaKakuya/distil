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

func createL3Detector(t *testing.T, files map[string]string) *L3Detector {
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

	symbolGraph := BuildSymbolGraph(parsedFiles)
	ep := NewEntryPointDetector(config.Default())
	return NewL3Detector(parsedFiles, symbolGraph, ep, config.Default().Frameworks)
}

func findingForL3Symbol(findings []L3Finding, symbol string) *L3Finding {
	for _, f := range findings {
		if f.Symbol == symbol {
			return &f
		}
	}
	return nil
}

// 1. Private method with zero calls → 100%
func TestL3_PrivateMethodZeroCalls(t *testing.T) {
	files := map[string]string{
		"com/app/Foo.java": `package com.app;
public class Foo {
    private void unused() {}
    public void used() {}
}
`,
		"com/main/Main.java": `package com.main;
import com.app.Foo;
public class Main {
    public static void main(String[] args) {
        Foo f = new Foo();
        f.used();
    }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()

	f := findingForL3Symbol(findings, "com.app.Foo#unused()")
	if f == nil {
		t.Fatalf("expected unused() to be detected")
	}
	if f.Confidence != 100 {
		t.Errorf("expected confidence 100, got %d", f.Confidence)
	}
}

// 2. Public method called elsewhere → NOT detected
func TestL3_PublicMethodCalled(t *testing.T) {
	files := map[string]string{
		"com/app/Foo.java": `package com.app;
public class Foo {
    private void unused() {}
    public void used() {}
}
`,
		"com/main/Main.java": `package com.main;
import com.app.Foo;
public class Main {
    public static void main(String[] args) {
        Foo f = new Foo();
        f.used();
    }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()

	if findingForL3Symbol(findings, "com.app.Foo#used()") != nil {
		t.Errorf("expected used() to NOT be detected")
	}
}

// 3. @Override method → skipped
func TestL3_OverrideMethodSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/Parent.java": `package com.app;
public interface Parent {
    void someMethod();
}
`,
		"com/app/Child.java": `package com.app;
public class Child implements Parent {
    @Override
    public void someMethod() {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()

	if findingForL3Symbol(findings, "com.app.Child#someMethod()") != nil {
		t.Errorf("expected @Override someMethod() to NOT be detected")
	}
}

// 4. main(String[]) → skipped
func TestL3_MainMethodSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()

	if findingForL3Symbol(findings, "com.app.Main#main(String[])") != nil {
		t.Errorf("expected main(String[]) to NOT be detected")
	}
}

// 5. Reflection reduces confidence (95% → 65%)
func TestL3_ReflectionReducesConfidence(t *testing.T) {
	files := map[string]string{
		"com/app/Service.java": `package com.app;
public class Service {
    public void reflectedMethod() {}
}
`,
		"com/app/Caller.java": `package com.app;
public class Caller {
    public void call() throws Exception {
        Service.class.getMethod("reflectedMethod");
    }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()

	f := findingForL3Symbol(findings, "com.app.Service#reflectedMethod()")
	if f == nil {
		t.Fatalf("expected reflectedMethod() to be detected")
	}
	if f.Confidence != 65 {
		t.Errorf("expected confidence 65, got %d", f.Confidence)
	}
}

// 6. Object method (toString) with no calls → detected (not skipped)
func TestL3_ObjectMethodDetected(t *testing.T) {
	files := map[string]string{
		"com/app/Foo.java": `package com.app;
public class Foo {
    @Override
    public String toString() {
        return "foo";
    }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()

	f := findingForL3Symbol(findings, "com.app.Foo#toString()")
	if f == nil {
		t.Fatalf("expected toString() to be detected")
	}
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95, got %d", f.Confidence)
	}
}

// 7. Spring @Bean method → skipped
func TestL3_SpringBeanSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/Config.java": `package com.app;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;
@Configuration
public class Config {
    @Bean
    public String myBean() {
        return "bean";
    }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.Config#myBean()") != nil {
		t.Errorf("expected @Bean method to be skipped")
	}
}

// 8. Spring @Autowired constructor → not detected (referenced by Spring DI)
func TestL3_SpringAutowiredNotDetected(t *testing.T) {
	files := map[string]string{
		"com/app/Service.java": `package com.app;
import org.springframework.beans.factory.annotation.Autowired;
public class Service {
    private final Dep dep;
    @Autowired
    public Service(Dep dep) {
        this.dep = dep;
    }
}
`,
		"com/app/Dep.java": `package com.app;
public class Dep {}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.Service#Service(Dep)") != nil {
		t.Errorf("expected @Autowired constructor to NOT be detected")
	}
}

// 9. Spring @Aspect @Before method → skipped
func TestL3_SpringAspectMethodSkipped(t *testing.T) {
	files := map[string]string{
		"com/app/LoggingAspect.java": `package com.app;
import org.aspectj.lang.annotation.Aspect;
import org.aspectj.lang.annotation.Before;
@Aspect
public class LoggingAspect {
    @Before("execution(* *(..))")
    public void logBefore() {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.LoggingAspect#logBefore()") != nil {
		t.Errorf("expected @Before method to be skipped")
	}
}

// 10. Lombok @Data generates toString() with no callers → detected
func TestL3_LombokData_ToString_Detected(t *testing.T) {
	files := map[string]string{
		"com/app/User.java": `package com.app;
import lombok.Data;
@Data
public class User {
    private String name;
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	f := findingForL3Symbol(findings, "com.app.User#toString()")
	if f == nil {
		t.Fatalf("expected toString() to be detected")
	}
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95, got %d", f.Confidence)
	}
}

// 11. Lombok @Getter generates getName() called elsewhere → NOT detected
func TestL3_LombokGetter_Called_NotDetected(t *testing.T) {
	files := map[string]string{
		"com/app/User.java": `package com.app;
import lombok.Getter;
@Getter
public class User {
    private String name;
}
`,
		"com/main/Main.java": `package com.main;
import com.app.User;
public class Main {
    public static void main(String[] args) {
        User u = new User();
        u.getName();
    }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.User#getName()") != nil {
		t.Errorf("expected getName() to NOT be detected")
	}
}

// 12. JPA @Entity no-args constructor → skipped
func TestL3_JPAEntity_NoArgsConstructor_Skipped(t *testing.T) {
	files := map[string]string{
		"com/app/User.java": `package com.app;
import javax.persistence.Entity;
@Entity
public class User {
    public User() {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.User#User()") != nil {
		t.Errorf("expected no-args constructor to be skipped")
	}
}

// 13. JPA @Entity getter/setter → skipped
func TestL3_JPAEntity_GetterSetter_Skipped(t *testing.T) {
	files := map[string]string{
		"com/app/User.java": `package com.app;
import javax.persistence.Entity;
@Entity
public class User {
    private String name;
    public String getName() { return name; }
    public void setName(String name) { this.name = name; }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.User#getName()") != nil {
		t.Errorf("expected getter to be skipped")
	}
	if findingForL3Symbol(findings, "com.app.User#setName(String)") != nil {
		t.Errorf("expected setter to be skipped")
	}
}

// 14. @Data + @Entity combination → generated methods evaluated, JPA-required ones skipped
func TestL3_LombokData_JPAEntity_Combination(t *testing.T) {
	files := map[string]string{
		"com/app/User.java": `package com.app;
import lombok.Data;
import javax.persistence.Entity;
@Data
@Entity
public class User {
    private String name;
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.User#getName()") != nil {
		t.Errorf("expected getter to be skipped for @Entity")
	}
	if findingForL3Symbol(findings, "com.app.User#setName(String)") != nil {
		t.Errorf("expected setter to be skipped for @Entity")
	}
	f := findingForL3Symbol(findings, "com.app.User#toString()")
	if f == nil {
		t.Fatalf("expected toString() to be detected")
	}
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95, got %d", f.Confidence)
	}
}

// 15. Lombok @Builder generates builder() with no callers → detected
func TestL3_LombokBuilder_Detected(t *testing.T) {
	files := map[string]string{
		"com/app/User.java": `package com.app;
import lombok.Builder;
@Builder
public class User {
    private String name;
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	f := findingForL3Symbol(findings, "com.app.User#builder()")
	if f == nil {
		t.Fatalf("expected builder() to be detected")
	}
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95, got %d", f.Confidence)
	}
}

func TestL3_PackagePrivateMethodZeroCalls(t *testing.T) {
	files := map[string]string{
		"com/app/Service.java": `package com.app;
public class Service {
    void helper() {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	f := findingForL3Symbol(findings, "com.app.Service#helper()")
	if f == nil {
		t.Fatalf("expected package-private helper() to be detected")
	}
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95, got %d", f.Confidence)
	}
}

func TestL3_PackagePrivateMethodCalled(t *testing.T) {
	files := map[string]string{
		"com/app/Service.java": `package com.app;
public class Service {
    void helper() {}
    public void doWork() { helper(); }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	f := findingForL3Symbol(findings, "com.app.Service#helper()")
	if f != nil {
		t.Errorf("expected package-private helper() to NOT be detected when called in same file, got %+v", f)
	}
}

// H-003: Narrow interface implementation skip
func TestL3_InterfaceImpl_MethodNotInInterface(t *testing.T) {
	files := map[string]string{
		"com/app/Runnable.java": `package com.app;
public interface Runnable {
    void run();
}
`,
		"com/app/Worker.java": `package com.app;
public class Worker implements Runnable {
    public void run() {}
    public void helper() {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.Worker#run()") != nil {
		t.Errorf("expected run() to NOT be detected (interface implementation)")
	}
	f := findingForL3Symbol(findings, "com.app.Worker#helper()")
	if f == nil {
		t.Fatalf("expected helper() to be detected")
	}
}

func TestL3_InterfaceImpl_MethodInInterface(t *testing.T) {
	files := map[string]string{
		"com/app/Runnable.java": `package com.app;
public interface Runnable {
    void run();
}
`,
		"com/app/Worker.java": `package com.app;
public class Worker implements Runnable {
    public void run() {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.Worker#run()") != nil {
		t.Errorf("expected run() to NOT be detected (interface implementation without @Override)")
	}
}

func TestL3_InterfaceImpl_ExternalInterface(t *testing.T) {
	files := map[string]string{
		"com/app/Worker.java": `package com.app;
public class Worker implements SomeExternalInterface {
    public void someMethod() {}
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.Worker#someMethod()") != nil {
		t.Errorf("expected someMethod() to NOT be detected (external interface, conservative skip)")
	}
}

// H-004: Add receiver resolution to call matching
func TestL3_ReceiverResolution_DifferentClasses(t *testing.T) {
	files := map[string]string{
		"com/app/ClassA.java": `package com.app;
public class ClassA {
    public void process() {}
}
`,
		"com/app/ClassB.java": `package com.app;
public class ClassB {
    public void process() {}
}
`,
		"com/app/Main.java": `package com.app;
public class Main {
    public static void main(String[] args) {
        new ClassA().process();
    }
}
`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	if findingForL3Symbol(findings, "com.app.ClassA#process()") != nil {
		t.Errorf("expected ClassA.process() to NOT be detected (called via new ClassA().process())")
	}
	f := findingForL3Symbol(findings, "com.app.ClassB#process()")
	if f == nil {
		t.Fatalf("expected ClassB.process() to be detected")
	}
}

// Interface defines process(), class has process() and process(String) — only process() is skipped
func TestL3_InterfaceImpl_OverloadedMethod(t *testing.T) {
	files := map[string]string{
		"com/app/Processor.java": `package com.app;
public interface Processor {
    void process();
}`,
		"com/app/MyProcessor.java": `package com.app;
public class MyProcessor implements Processor {
    public void process() {}
    public void process(String data) {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// process() is in interface → skipped
	if findingForL3Symbol(findings, "com.app.MyProcessor#process()") != nil {
		t.Errorf("expected process() to be skipped (interface method)")
	}
	// process(String) is NOT in interface → should be detected
	f := findingForL3Symbol(findings, "com.app.MyProcessor#process(String)")
	if f == nil {
		t.Fatalf("expected process(String) to be detected (not in interface)")
	}
}

// Chained call: getService().process() should NOT prevent ClassB.process() from being detected
func TestL3_ReceiverResolution_ChainedCall(t *testing.T) {
	files := map[string]string{
		"com/app/ClassA.java": `package com.app;
public class ClassA {
    public ClassB getService() { return new ClassB(); }
    public void doWork() {
        getService().process();
    }
}`,
		"com/app/ClassB.java": `package com.app;
public class ClassB {
    public void process() {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// getService().process() — receiver is unknown (chained), so conservative match
	// process() should NOT be detected as dead (conservative: might be called)
	if findingForL3Symbol(findings, "com.app.ClassB#process()") != nil {
		t.Errorf("expected ClassB.process() to NOT be detected (conservative match for chained call)")
	}
}

// When frameworks.Spring is false, @Bean method is NOT skipped
func TestL3_SuperCall_ConstrainedToSuperclass(t *testing.T) {
	files := map[string]string{
		"com/app/Base.java": `package com.app;
public class Base {
    public void process() {}
}`,
		"com/app/Child.java": `package com.app;
public class Child extends Base {
    @Override
    public void process() {
        super.process();
    }
}`,
		"com/app/Unrelated.java": `package com.app;
public class Unrelated {
    public void process() {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// Base.process() is called via super → NOT detected
	if findingForL3Symbol(findings, "com.app.Base#process()") != nil {
		t.Errorf("expected Base.process() to NOT be detected (called via super)")
	}
	// Unrelated.process() should be detected (super.process() should NOT match it)
	f := findingForL3Symbol(findings, "com.app.Unrelated#process()")
	if f == nil {
		t.Fatalf("expected Unrelated.process() to be detected")
	}
}

func TestL3_SuperCall_MultiLevelInheritance(t *testing.T) {
	files := map[string]string{
		"com/app/Base.java": `package com.app;
public class Base {
    public void process() {}
}`,
		"com/app/Mid.java": `package com.app;
public class Mid extends Base {
}`,
		"com/app/Child.java": `package com.app;
public class Child extends Mid {
    @Override
    public void process() {
        super.process();
    }
}`,
		"com/app/Unrelated.java": `package com.app;
public class Unrelated {
    public void process() {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// Base.process() is in superclass chain of Child → should NOT be detected
	if findingForL3Symbol(findings, "com.app.Base#process()") != nil {
		t.Errorf("expected Base.process() to NOT be detected (called via super in grandchild)")
	}
	// Unrelated.process() has no calls → SHOULD be detected
	f := findingForL3Symbol(findings, "com.app.Unrelated#process()")
	if f == nil {
		t.Fatalf("expected Unrelated.process() to be detected")
	}
}

func TestL3_SuperCall_NoExtends_DoesNotMatchArbitraryMethods(t *testing.T) {
	files := map[string]string{
		"com/app/Foo.java": `package com.app;
public class Foo {
    public void doSomething() {
        super.toString();
    }
}`,
		"com/app/Bar.java": `package com.app;
public class Bar {
    public void toString() {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// Bar.toString() should be detected — super.toString() in Foo (no extends) should NOT match Bar
	f := findingForL3Symbol(findings, "com.app.Bar#toString()")
	if f == nil {
		t.Fatalf("expected Bar.toString() to be detected")
	}
}

func TestL3_FrameworkDisabled_SpringBeanDetected(t *testing.T) {
	files := map[string]string{
		"com/app/Config.java": `package com.app;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Configuration;
@Configuration
public class Config {
    @Bean
    public String myBean() {
        return "bean";
    }
}
`,
	}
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

	symbolGraph := BuildSymbolGraph(parsedFiles)
	ep := NewEntryPointDetector(config.Default())
	fw := config.FrameworkConfig{Spring: false, Lombok: true, JPA: true}
	detector := NewL3Detector(parsedFiles, symbolGraph, ep, fw)
	findings := detector.Detect()
	f := findingForL3Symbol(findings, "com.app.Config#myBean()")
	if f == nil {
		t.Fatalf("expected @Bean method to be detected when Spring framework is disabled")
	}
}

func TestL3_FileReflection_CommentIgnored(t *testing.T) {
	files := map[string]string{
		"com/app/Service.java": `package com.app;
public class Service {
    // TODO: Class.forName usage needs cleanup
    public void normalMethod() {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	f := findingForL3Symbol(findings, "com.app.Service#normalMethod()")
	if f == nil {
		t.Fatalf("expected normalMethod to be detected")
	}
	// Should NOT have reflection penalty (comment doesn't count)
	if f.Confidence != 95 {
		t.Errorf("expected confidence 95 (no reflection penalty), got %d", f.Confidence)
	}
}

func TestL3_FileReflection_AllMethodsPenalized(t *testing.T) {
	files := map[string]string{
		"com/app/Service.java": `package com.app;
import java.lang.reflect.Method;
public class Service {
    public void normalMethod() {}
    public void anotherMethod() {
        Class.forName("com.app.Foo");
    }
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// normalMethod() should have reflection penalty even though it's not name-matched
	f := findingForL3Symbol(findings, "com.app.Service#normalMethod()")
	if f == nil {
		t.Fatalf("expected normalMethod() to be detected")
	}
	if f.Confidence != 65 { // 95 - 30 = 65
		t.Errorf("expected confidence 65, got %d", f.Confidence)
	}
}

func TestL3_FileReflection_NoDuplicatePenalty(t *testing.T) {
	// Method is both name-matched AND in a reflection file → only -30 once
	files := map[string]string{
		"com/app/Service.java": `package com.app;
public class Service {
    public void targetMethod() {}
    public void caller() throws Exception {
        Service.class.getMethod("targetMethod");
    }
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	f := findingForL3Symbol(findings, "com.app.Service#targetMethod()")
	if f == nil {
		t.Fatalf("expected targetMethod() to be detected")
	}
	// Both name match and file-level apply, but only -30 once: 95 - 30 = 65
	if f.Confidence != 65 {
		t.Errorf("expected confidence 65 (single deduction), got %d", f.Confidence)
	}
}

func TestL3_InterfaceImpl_MixedExternalInternal(t *testing.T) {
	files := map[string]string{
		"com/app/InternalIface.java": `package com.app;
public interface InternalIface {
    void internalMethod();
}`,
		"com/app/Impl.java": `package com.app;
public class Impl implements InternalIface, ExternalIface {
    public void internalMethod() {}
    public void ownMethod() {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// ExternalIface is unknown → conservative skip for all methods
	if findingForL3Symbol(findings, "com.app.Impl#internalMethod()") != nil {
		t.Errorf("expected internalMethod() to be skipped (external interface, conservative)")
	}
	if findingForL3Symbol(findings, "com.app.Impl#ownMethod()") != nil {
		t.Errorf("expected ownMethod() to be skipped (external interface, conservative)")
	}
}

func TestL3_InterfaceImpl_AllInternalInterfaces(t *testing.T) {
	files := map[string]string{
		"com/app/IfaceA.java": `package com.app;
public interface IfaceA {
    void methodA();
}`,
		"com/app/IfaceB.java": `package com.app;
public interface IfaceB {
    void methodB();
}`,
		"com/app/Impl.java": `package com.app;
public class Impl implements IfaceA, IfaceB {
    public void methodA() {}
    public void methodB() {}
    public void ownMethod() {}
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// methodA is in IfaceA → skipped
	if findingForL3Symbol(findings, "com.app.Impl#methodA()") != nil {
		t.Errorf("expected methodA() to be skipped")
	}
	// methodB is in IfaceB → skipped
	if findingForL3Symbol(findings, "com.app.Impl#methodB()") != nil {
		t.Errorf("expected methodB() to be skipped")
	}
	// ownMethod is NOT in any interface → detected
	f := findingForL3Symbol(findings, "com.app.Impl#ownMethod()")
	if f == nil {
		t.Fatalf("expected ownMethod() to be detected (not in any interface)")
	}
}

func TestL3_MainVarArgs_ParseIntegration(t *testing.T) {
	files := map[string]string{
		"com/app/Main.java": `package com.app;
public class Main {
    public static void main(String... args) {
        System.out.println("hello");
    }
}`,
	}
	detector := createL3Detector(t, files)
	findings := detector.Detect()
	// main(String...) should be skipped as entry point
	for _, f := range findings {
		if strings.Contains(f.Symbol, "main") {
			t.Errorf("expected main(String...) to be skipped, but found: %s", f.Symbol)
		}
	}
}
