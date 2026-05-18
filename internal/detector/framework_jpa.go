package detector

import (
	"strings"

	"github.com/YumaKakuya/distil/internal/parser"
)

// JPADetector identifies JPA entity classes and decides which framework-required
// methods should be excluded from dead-code detection.
type JPADetector struct{}

// IsJPAEntity reports whether the class carries a JPA mapping annotation.
func (jd *JPADetector) IsJPAEntity(class parser.ClassInfo) bool {
	anns := []string{"Entity", "Table", "Embeddable", "MappedSuperclass"}
	for _, a := range anns {
		if hasAnnotation(class.Annotations, a) {
			return true
		}
	}
	return false
}

// ShouldSkipMethod reports whether a method on a JPA entity is required by the
// framework (no-args constructor or getter/setter) and should be skipped.
func (jd *JPADetector) ShouldSkipMethod(class parser.ClassInfo, method parser.MethodInfo) bool {
	if method.IsConstructor && len(method.Params) == 0 {
		return true
	}
	if method.IsConstructor {
		return false
	}
	if len(method.Params) == 0 && (strings.HasPrefix(method.Name, "get") || strings.HasPrefix(method.Name, "is")) {
		return true
	}
	if len(method.Params) == 1 && strings.HasPrefix(method.Name, "set") {
		return true
	}
	return false
}
