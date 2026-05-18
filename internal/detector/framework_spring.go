package detector

import (
	"os"
	"strings"

	"github.com/YumaKakuya/distil/internal/parser"
)

// SpringDetector identifies Spring Framework patterns and calculates confidence adjustments.
type SpringDetector struct{}

// IsSpringComponent returns true if the class has @Component, @Service, @Repository, or @Configuration.
func (sd *SpringDetector) IsSpringComponent(class parser.ClassInfo) bool {
	for _, ann := range class.Annotations {
		if ann == "Component" || ann == "Service" || ann == "Repository" ||
			ann == "Configuration" || ann == "AutoConfiguration" {
			return true
		}
	}
	return false
}

// IsSpringConfiguration returns true if the class has @Configuration or @AutoConfiguration.
// Spring Boot's @AutoConfiguration is a specialized form of @Configuration used for
// auto-configuration classes and should be treated identically for dead-code analysis.
func (sd *SpringDetector) IsSpringConfiguration(class parser.ClassInfo) bool {
	return hasAnnotation(class.Annotations, "Configuration") ||
		hasAnnotation(class.Annotations, "AutoConfiguration")
}

// IsSpringBean returns true if the method has @Bean.
func (sd *SpringDetector) IsSpringBean(method parser.MethodInfo) bool {
	return hasAnnotation(method.Annotations, "Bean")
}

// IsSpringConditional returns true if the class or method has @ConditionalOn*.
func (sd *SpringDetector) IsSpringConditional(class parser.ClassInfo, method parser.MethodInfo) bool {
	for _, ann := range class.Annotations {
		if strings.HasPrefix(ann, "ConditionalOn") {
			return true
		}
	}
	for _, ann := range method.Annotations {
		if strings.HasPrefix(ann, "ConditionalOn") {
			return true
		}
	}
	return false
}

// IsSpringAspect returns true if the class has @Aspect.
func (sd *SpringDetector) IsSpringAspect(class parser.ClassInfo) bool {
	return hasAnnotation(class.Annotations, "Aspect")
}

// springBootCallbackInterfaceNames lists known Spring Boot framework callback/actuator
// interface simple names. These are auto-discovered by Spring Boot via component
// scanning. Recognition is narrowed by checking that the interface is credibly
// from org.springframework.boot.actuate.{health,info,endpoint} packages.
var springBootCallbackInterfaceNames = map[string]bool{
	"HealthIndicator":   true,
	"HealthContributor": true,
	"InfoContributor":   true,
}

// springBootActuatorPackages lists the Spring Boot actuator package prefixes
// that contain callback/actuator interfaces.
var springBootActuatorPackages = []string{
	"org.springframework.boot.actuate.health",
	"org.springframework.boot.actuate.info",
	"org.springframework.boot.actuate.endpoint",
}

// isSpringBootActuatorImport checks if an import path resolves a simple interface
// name to a known Spring Boot actuator interface.
func isSpringBootActuatorImport(importPath, simpleName string) bool {
	for _, pkg := range springBootActuatorPackages {
		// Exact import: import org.springframework.boot.actuate.health.HealthIndicator;
		if importPath == pkg+"."+simpleName {
			return true
		}
		// Wildcard import: import org.springframework.boot.actuate.health.*;
		if strings.HasSuffix(importPath, ".*") && strings.TrimSuffix(importPath, ".*") == pkg {
			return true
		}
	}
	return false
}

// isSpringBootActuatorFQN checks if a fully-qualified interface name belongs to
// a Spring Boot actuator package.
func isSpringBootActuatorFQN(fqn string) bool {
	for _, pkg := range springBootActuatorPackages {
		if strings.HasPrefix(fqn, pkg+".") {
			return true
		}
	}
	return false
}

// IsSpringBootCallback returns true if the class implements a Spring Boot
// actuator callback interface (HealthIndicator, HealthContributor, InfoContributor)
// that is credibly from org.springframework.boot.actuate.{health,info,endpoint}.
// The pf parameter provides import context to resolve simple interface names to
// their originating packages. If pf is nil, only fully-qualified interface names
// are recognized.
func (sd *SpringDetector) IsSpringBootCallback(class parser.ClassInfo, pf *parser.ParsedFile) bool {
	for _, iface := range class.Implements {
		// If the interface name is fully-qualified (contains dots),
		// check directly against known actuator package prefixes.
		if strings.Contains(iface, ".") {
			if isSpringBootActuatorFQN(iface) {
				return true
			}
			continue
		}
		// Simple name: must be a known callback name AND imported from
		// a Spring Boot actuator package.
		if springBootCallbackInterfaceNames[iface] && pf != nil {
			for _, imp := range pf.Imports {
				if isSpringBootActuatorImport(strings.TrimSpace(imp), iface) {
					return true
				}
			}
		}
	}
	return false
}

// IsSpringAspectMethod returns true if the method has @Around, @Before, @After, etc.
func (sd *SpringDetector) IsSpringAspectMethod(method parser.MethodInfo) bool {
	for _, ann := range method.Annotations {
		if ann == "Around" || ann == "Before" || ann == "After" ||
			ann == "AfterReturning" || ann == "AfterThrowing" {
			return true
		}
	}
	return false
}

// GetSpringConfidenceAdjustment returns the target confidence and skip flag for a parsed file.
// For Spring components, returns confidence=50. Returns skip=true for classes that should be ignored.
func (sd *SpringDetector) GetSpringConfidenceAdjustment(file *parser.ParsedFile) (confidence int, skip bool) {
	for _, c := range file.Classes {
		if sd.IsSpringAspect(c) {
			return 0, true
		}
		if hasAnnotation(c.Annotations, "ConfigurationProperties") ||
			sd.IsSpringConfiguration(c) {
			return 0, true
		}
		if sd.IsSpringConditional(c, parser.MethodInfo{}) {
			return 0, true
		}
		if sd.IsSpringComponent(c) && sd.IsSpringBootCallback(c, file) {
			return 0, true
		}
		if sd.IsSpringComponent(c) {
			confidence = 50
		}
	}
	return confidence, false
}

// IsAutowiredAnywhere checks if the given class name is autowired anywhere in the project.
// It checks both method-level @Autowired (constructors/setters) and field-level @Autowired.
// If the project contains no @Autowired annotations at all, returns true (indeterminate)
// because we cannot prove the class is unused via Spring DI.
func (sd *SpringDetector) IsAutowiredAnywhere(files []*parser.ParsedFile, className string) bool {
	hasAnyAutowired := false
	for _, pf := range files {
		// Check method-level @Autowired (constructors, setters)
		for _, m := range pf.Methods {
			if hasAnnotation(m.Annotations, "Autowired") {
				hasAnyAutowired = true
				for _, p := range m.Params {
					if p.Type == className || strings.HasSuffix(p.Type, "."+className) {
						return true
					}
				}
			}
		}
		// Check field-level @Autowired via raw content
		var contentStr string
		if len(pf.Source) > 0 {
			contentStr = string(pf.Source)
		} else {
			content, err := os.ReadFile(pf.Path)
			if err != nil {
				continue
			}
			contentStr = string(content)
		}
		if strings.Contains(contentStr, "@Autowired") {
			hasAnyAutowired = true
			if strings.Contains(contentStr, className) {
				return true
			}
		}
	}
	// If project has no @Autowired usage at all, we cannot determine autowired status.
	// Treat as "possibly autowired" to maintain conservative confidence (50%).
	if !hasAnyAutowired {
		return true
	}
	return false
}
