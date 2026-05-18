// Package graph provides in-memory directed graphs for dependency tracking.
//
// The three graph types (FileGraph, SymbolGraph, CallGraph) are built
// sequentially and are NOT safe for concurrent use.
package graph

import "strings"

// FileGraph tracks file-to-file references.
type FileGraph struct {
	nodes map[string]struct{}
	fwd   map[string]map[string]struct{}
	rev   map[string]map[string]struct{}
}

// NewFileGraph creates an empty FileGraph.
func NewFileGraph() *FileGraph {
	return &FileGraph{
		nodes: make(map[string]struct{}),
		fwd:   make(map[string]map[string]struct{}),
		rev:   make(map[string]map[string]struct{}),
	}
}

// AddFile registers a file path as a node.
func (g *FileGraph) AddFile(path string) {
	g.nodes[path] = struct{}{}
}

// AddEdge adds a directed edge from -> to, registering both nodes.
func (g *FileGraph) AddEdge(from, to string) {
	g.AddFile(from)
	g.AddFile(to)
	if g.fwd[from] == nil {
		g.fwd[from] = make(map[string]struct{})
	}
	g.fwd[from][to] = struct{}{}
	if g.rev[to] == nil {
		g.rev[to] = make(map[string]struct{})
	}
	g.rev[to][from] = struct{}{}
}

// HasIncomingEdges reports whether the given file is referenced by any other file.
func (g *FileGraph) HasIncomingEdges(path string) bool {
	return len(g.rev[path]) > 0
}

// ReferencedBy returns the set of files that reference the given file.
func (g *FileGraph) ReferencedBy(path string) map[string]struct{} {
	result := make(map[string]struct{})
	for k := range g.rev[path] {
		result[k] = struct{}{}
	}
	return result
}

// Files returns the set of all known files.
func (g *FileGraph) Files() map[string]struct{} {
	result := make(map[string]struct{})
	for k := range g.nodes {
		result[k] = struct{}{}
	}
	return result
}

// OrphanCandidates returns files with no incoming edges, including nodes in
// cycles that have no external references.
func (g *FileGraph) OrphanCandidates() []string {
	checked := make(map[string]struct{})
	var candidates []string

	for f := range g.nodes {
		if !g.HasIncomingEdges(f) {
			candidates = append(candidates, f)
			checked[f] = struct{}{}
		}
	}

	cycles := g.FindCycles()
	for _, cycle := range cycles {
		cycleNodes := make(map[string]struct{})
		for _, node := range cycle {
			cycleNodes[node] = struct{}{}
		}

		hasExternal := false
		for node := range cycleNodes {
			for from := range g.rev[node] {
				if _, inCycle := cycleNodes[from]; !inCycle {
					hasExternal = true
					break
				}
			}
			if hasExternal {
				break
			}
		}

		if !hasExternal {
			for node := range cycleNodes {
				if _, ok := checked[node]; !ok {
					candidates = append(candidates, node)
					checked[node] = struct{}{}
				}
			}
		}
	}

	return candidates
}

// FindCycles returns all unique cycles in the graph as closed paths.
// Each cycle includes the start node at both beginning and end
// (e.g., ["A", "B", "A"]).
//
// The implementation uses DFS from every node with a recursion stack.
// Cycle search depth is limited to 1000 to prevent infinite loops in
// degenerate cases such as self-loops or dense cyclic graphs.
func (g *FileGraph) FindCycles() [][]string {
	const maxDepth = 1000
	var cycles [][]string
	cycleKeys := make(map[string]struct{})

	var dfs func(start, node string, depth int, stack map[string]struct{}, path []string)
	dfs = func(start, node string, depth int, stack map[string]struct{}, path []string) {
		if depth > maxDepth {
			return
		}
		stack[node] = struct{}{}
		path = append(path, node)

		for next := range g.fwd[node] {
			if next == start {
				cycle := make([]string, len(path)+1)
				copy(cycle, path)
				cycle[len(cycle)-1] = start
				canon := canonicalCycle(cycle)
				key := strings.Join(canon, "|")
				if _, ok := cycleKeys[key]; !ok {
					cycleKeys[key] = struct{}{}
					cycles = append(cycles, cycle)
				}
			} else if _, inStack := stack[next]; !inStack {
				dfs(start, next, depth+1, stack, path)
			}
		}

		delete(stack, node)
	}

	for node := range g.nodes {
		dfs(node, node, 0, make(map[string]struct{}), nil)
	}

	return cycles
}

// canonicalCycle returns a canonical representation of a cycle by rotating
// it so the smallest element (lexicographically) comes first.
func canonicalCycle(cycle []string) []string {
	if len(cycle) <= 2 {
		return cycle
	}
	nodes := cycle[:len(cycle)-1]
	n := len(nodes)
	if n == 0 {
		return cycle
	}

	minIdx := 0
	for i := 1; i < n; i++ {
		if nodes[i] < nodes[minIdx] {
			minIdx = i
		}
	}

	rotated := make([]string, n+1)
	for i := 0; i < n; i++ {
		rotated[i] = nodes[(minIdx+i)%n]
	}
	rotated[n] = rotated[0]
	return rotated
}

// SymbolGraph tracks type inheritance (extends / implements).
type SymbolGraph struct {
	nodes map[string]struct{}
	fwd   map[string]map[string]struct{}
	rev   map[string]map[string]struct{}
}

// NewSymbolGraph creates an empty SymbolGraph.
func NewSymbolGraph() *SymbolGraph {
	return &SymbolGraph{
		nodes: make(map[string]struct{}),
		fwd:   make(map[string]map[string]struct{}),
		rev:   make(map[string]map[string]struct{}),
	}
}

// AddSymbol registers a fully-qualified symbol as a node.
func (g *SymbolGraph) AddSymbol(fqn string) {
	g.nodes[fqn] = struct{}{}
}

// AddEdge adds a directed edge from -> to, registering both nodes.
func (g *SymbolGraph) AddEdge(from, to string) {
	g.AddSymbol(from)
	g.AddSymbol(to)
	if g.fwd[from] == nil {
		g.fwd[from] = make(map[string]struct{})
	}
	g.fwd[from][to] = struct{}{}
	if g.rev[to] == nil {
		g.rev[to] = make(map[string]struct{})
	}
	g.rev[to][from] = struct{}{}
}

// IsUnusedType reports whether the symbol has no incoming references.
func (g *SymbolGraph) IsUnusedType(fqn string) bool {
	return len(g.rev[fqn]) == 0
}

// Subtypes returns the set of symbols that directly extend or implement fqn.
func (g *SymbolGraph) Subtypes(fqn string) map[string]struct{} {
	result := make(map[string]struct{})
	for k := range g.rev[fqn] {
		result[k] = struct{}{}
	}
	return result
}

// CallGraph tracks method calls.
type CallGraph struct {
	nodes map[string]struct{}
	fwd   map[string]map[string]struct{}
	rev   map[string]map[string]struct{}
}

// NewCallGraph creates an empty CallGraph.
func NewCallGraph() *CallGraph {
	return &CallGraph{
		nodes: make(map[string]struct{}),
		fwd:   make(map[string]map[string]struct{}),
		rev:   make(map[string]map[string]struct{}),
	}
}

// AddMethod registers a method FQN as a node.
func (g *CallGraph) AddMethod(fqn string) {
	g.nodes[fqn] = struct{}{}
}

// AddEdge adds a directed edge caller -> callee, registering both nodes.
func (g *CallGraph) AddEdge(caller, callee string) {
	g.AddMethod(caller)
	g.AddMethod(callee)
	if g.fwd[caller] == nil {
		g.fwd[caller] = make(map[string]struct{})
	}
	g.fwd[caller][callee] = struct{}{}
	if g.rev[callee] == nil {
		g.rev[callee] = make(map[string]struct{})
	}
	g.rev[callee][caller] = struct{}{}
}

// IsUnusedMethod reports whether the method has no incoming call edges.
func (g *CallGraph) IsUnusedMethod(fqn string) bool {
	return len(g.rev[fqn]) == 0
}

// Callers returns the set of methods that call the given method.
func (g *CallGraph) Callers(fqn string) map[string]struct{} {
	result := make(map[string]struct{})
	for k := range g.rev[fqn] {
		result[k] = struct{}{}
	}
	return result
}
