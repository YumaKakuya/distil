package graph

import (
	"sort"
	"testing"
)

func sortStrings(s []string) []string {
	sort.Strings(s)
	return s
}

func TestFileGraph_Basic(t *testing.T) {
	g := NewFileGraph()
	g.AddFile("a.java")
	g.AddFile("b.java")
	g.AddEdge("a.java", "b.java")

	if !g.HasIncomingEdges("b.java") {
		t.Error("expected b.java to have incoming edges")
	}
	if g.HasIncomingEdges("a.java") {
		t.Error("expected a.java to have no incoming edges")
	}

	orphans := sortStrings(g.OrphanCandidates())
	if len(orphans) != 1 || orphans[0] != "a.java" {
		t.Errorf("expected orphan [a.java], got %v", orphans)
	}

	refs := g.ReferencedBy("b.java")
	if _, ok := refs["a.java"]; !ok {
		t.Error("expected b.java to be referenced by a.java")
	}

	files := g.Files()
	if len(files) != 2 {
		t.Errorf("expected 2 files, got %d", len(files))
	}
}

func TestFileGraph_Cycle(t *testing.T) {
	g := NewFileGraph()
	g.AddEdge("a.java", "b.java")
	g.AddEdge("b.java", "a.java")

	if !g.HasIncomingEdges("a.java") {
		t.Error("expected a.java to have incoming edges")
	}
	if !g.HasIncomingEdges("b.java") {
		t.Error("expected b.java to have incoming edges")
	}

	cycles := g.FindCycles()
	if len(cycles) == 0 {
		t.Fatal("expected at least one cycle")
	}

	// There should be exactly one unique cycle.
	if len(cycles) != 1 {
		t.Errorf("expected exactly 1 unique cycle, got %d", len(cycles))
	}
	if len(cycles[0]) != 3 {
		t.Errorf("expected cycle length 3, got %d", len(cycles[0]))
	}
}

func TestFileGraph_SelfLoop(t *testing.T) {
	g := NewFileGraph()
	g.AddEdge("a.java", "a.java")

	if !g.HasIncomingEdges("a.java") {
		t.Error("expected a.java to have incoming edges from self-loop")
	}

	cycles := g.FindCycles()
	if len(cycles) != 1 {
		t.Fatalf("expected exactly one cycle, got %d", len(cycles))
	}
	if len(cycles[0]) != 2 || cycles[0][0] != "a.java" || cycles[0][1] != "a.java" {
		t.Errorf("expected self-loop cycle [a.java a.java], got %v", cycles[0])
	}
}

func TestSymbolGraph_Basic(t *testing.T) {
	g := NewSymbolGraph()
	g.AddSymbol("com.app.Parent")
	g.AddSymbol("com.app.Child")
	g.AddEdge("com.app.Child", "com.app.Parent")

	if !g.IsUnusedType("com.app.Child") {
		t.Error("expected Child to be unused (no incoming references)")
	}
	if g.IsUnusedType("com.app.Parent") {
		t.Error("expected Parent to be used by Child")
	}

	g.AddSymbol("com.app.Orphan")
	if !g.IsUnusedType("com.app.Orphan") {
		t.Error("expected Orphan to be unused")
	}
}

func TestSymbolGraph_Subtypes(t *testing.T) {
	g := NewSymbolGraph()
	g.AddEdge("com.app.Child1", "com.app.Parent")
	g.AddEdge("com.app.Child2", "com.app.Parent")

	subtypes := g.Subtypes("com.app.Parent")
	if len(subtypes) != 2 {
		t.Fatalf("expected 2 subtypes, got %d", len(subtypes))
	}
	if _, ok := subtypes["com.app.Child1"]; !ok {
		t.Error("expected Child1 as subtype")
	}
	if _, ok := subtypes["com.app.Child2"]; !ok {
		t.Error("expected Child2 as subtype")
	}
}

func TestCallGraph_Basic(t *testing.T) {
	g := NewCallGraph()
	g.AddMethod("com.app.Foo#bar")
	g.AddMethod("com.app.Foo#baz")
	g.AddEdge("com.app.Foo#bar", "com.app.Foo#baz")

	if g.IsUnusedMethod("com.app.Foo#baz") {
		t.Error("expected baz to be used (called by bar)")
	}
	if !g.IsUnusedMethod("com.app.Foo#bar") {
		t.Error("expected bar to be unused (no callers)")
	}

	g.AddMethod("com.app.Foo#orphan")
	if !g.IsUnusedMethod("com.app.Foo#orphan") {
		t.Error("expected orphan to be unused")
	}
}

func TestCallGraph_Callers(t *testing.T) {
	g := NewCallGraph()
	g.AddEdge("com.app.A#m1", "com.app.B#m")
	g.AddEdge("com.app.A#m2", "com.app.B#m")

	callers := g.Callers("com.app.B#m")
	if len(callers) != 2 {
		t.Fatalf("expected 2 callers, got %d", len(callers))
	}
	if _, ok := callers["com.app.A#m1"]; !ok {
		t.Error("expected A#m1 as caller")
	}
	if _, ok := callers["com.app.A#m2"]; !ok {
		t.Error("expected A#m2 as caller")
	}
}

func TestFileGraph_CyclicDeadCandidate(t *testing.T) {
	g := NewFileGraph()
	g.AddEdge("a.java", "b.java")
	g.AddEdge("b.java", "a.java")

	orphans := sortStrings(g.OrphanCandidates())
	if len(orphans) != 2 {
		t.Fatalf("expected 2 cyclic dead candidates, got %d: %v", len(orphans), orphans)
	}
	if orphans[0] != "a.java" || orphans[1] != "b.java" {
		t.Errorf("expected [a.java b.java], got %v", orphans)
	}
}
