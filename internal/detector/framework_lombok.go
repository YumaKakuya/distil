package detector

import (
	"unicode"

	"github.com/YumaKakuya/distil/internal/parser"
)

// LombokDetector identifies Lombok annotations and generates synthetic methods.
type LombokDetector struct{}

// DetectGeneratedMethods returns Lombok-generated methods for a class.
func (ld *LombokDetector) DetectGeneratedMethods(class parser.ClassInfo, fields []parser.FieldInfo) []parser.MethodInfo {
	var methods []parser.MethodInfo
	hasGetter := hasAnnotation(class.Annotations, "Getter")
	hasSetter := hasAnnotation(class.Annotations, "Setter")
	hasData := hasAnnotation(class.Annotations, "Data")
	hasBuilder := hasAnnotation(class.Annotations, "Builder")
	hasAllArgs := hasAnnotation(class.Annotations, "AllArgsConstructor")
	hasNoArgs := hasAnnotation(class.Annotations, "NoArgsConstructor")
	hasToString := hasAnnotation(class.Annotations, "ToString")
	hasEqualsAndHashCode := hasAnnotation(class.Annotations, "EqualsAndHashCode")
	if hasData {
		hasGetter, hasSetter, hasToString, hasEqualsAndHashCode = true, true, true, true
	}
	if hasGetter {
		for _, f := range fields {
			methods = append(methods, parser.MethodInfo{Name: "get" + capitalize(f.Name), ClassName: class.Name, Modifiers: []string{"public"}, Params: []parser.ParamInfo{}, Line: class.Line})
		}
	}
	if hasSetter {
		for _, f := range fields {
			// Lombok @Setter / @Data does not generate setters for final fields.
			if hasModifier(f.Modifiers, "final") {
				continue
			}
			methods = append(methods, parser.MethodInfo{Name: "set" + capitalize(f.Name), ClassName: class.Name, Modifiers: []string{"public"}, Params: []parser.ParamInfo{{Name: "value", Type: f.Type}}, Line: class.Line})
		}
	}
	if hasToString {
		methods = append(methods, parser.MethodInfo{Name: "toString", ClassName: class.Name, Modifiers: []string{"public"}, Params: []parser.ParamInfo{}, Line: class.Line})
	}
	if hasEqualsAndHashCode {
		methods = append(methods, parser.MethodInfo{Name: "equals", ClassName: class.Name, Modifiers: []string{"public"}, Params: []parser.ParamInfo{{Name: "obj", Type: "Object"}}, Line: class.Line})
		methods = append(methods, parser.MethodInfo{Name: "hashCode", ClassName: class.Name, Modifiers: []string{"public"}, Params: []parser.ParamInfo{}, Line: class.Line})
	}
	if hasAllArgs {
		var params []parser.ParamInfo
		for _, f := range fields {
			params = append(params, parser.ParamInfo{Name: f.Name, Type: f.Type})
		}
		methods = append(methods, parser.MethodInfo{Name: class.Name, ClassName: class.Name, Modifiers: []string{"public"}, Params: params, IsConstructor: true, Line: class.Line})
	}
	if hasNoArgs {
		methods = append(methods, parser.MethodInfo{Name: class.Name, ClassName: class.Name, Modifiers: []string{"public"}, Params: []parser.ParamInfo{}, IsConstructor: true, Line: class.Line})
	}
	if hasBuilder {
		methods = append(methods, parser.MethodInfo{Name: "builder", ClassName: class.Name, Modifiers: []string{"public", "static"}, Params: []parser.ParamInfo{}, Line: class.Line})
		// Simplification: build() attached to outer class (sufficient for name/arity call matching).
		methods = append(methods, parser.MethodInfo{Name: "build", ClassName: class.Name, Modifiers: []string{"public"}, Params: []parser.ParamInfo{}, Line: class.Line})
	}
	return methods
}

func capitalize(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
