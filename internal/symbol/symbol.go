package symbol

import (
	"fmt"

	"github.com/YumaKakuya/distil/internal/parser"
)

// SymbolTable maps fully-qualified symbols to their defining file paths.
type SymbolTable struct {
	// Maps fully-qualified class name (package.ClassName) to file path.
	Classes map[string]string
	// Maps file path to its imports.
	Imports map[string][]string
	// Maps fully-qualified method name (package.ClassName#methodName) to file path.
	Methods map[string]string
}

// Build creates a symbol table from parsed files.
func Build(files []*parser.ParsedFile) *SymbolTable {
	st := &SymbolTable{
		Classes: make(map[string]string),
		Imports: make(map[string][]string),
		Methods: make(map[string]string),
	}

	for _, pf := range files {
		st.IndexFile(pf)
	}

	return st
}

// IndexFile indexes a single parsed file into the symbol table.
func (st *SymbolTable) IndexFile(pf *parser.ParsedFile) {
	// Index imports by file path
	st.Imports[pf.Path] = pf.Imports

	// Index classes
	for _, cls := range pf.Classes {
		fqn := fullyQualifiedClass(pf.Package, cls.Name)
		st.Classes[fqn] = pf.Path
	}

	// Index methods
	for _, meth := range pf.Methods {
		fqn := fullyQualifiedMethod(pf.Package, meth.ClassName, meth.Name)
		st.Methods[fqn] = pf.Path
	}
}

func fullyQualifiedClass(pkg, className string) string {
	if pkg == "" {
		return className
	}
	return fmt.Sprintf("%s.%s", pkg, className)
}

func fullyQualifiedMethod(pkg, className, methodName string) string {
	if pkg == "" {
		return fmt.Sprintf("%s#%s", className, methodName)
	}
	return fmt.Sprintf("%s.%s#%s", pkg, className, methodName)
}
