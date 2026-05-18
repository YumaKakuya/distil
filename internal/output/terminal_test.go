package output

import (
	"strings"
	"testing"

	"github.com/YumaKakuya/distil/internal/scorer"
)

func ptr(i int) *int {
	return &i
}

func TestTerminalFormatter_Format_EmptyFindings(t *testing.T) {
	formatter := NewTerminalFormatter()
	output := formatter.Format([]scorer.ScoredFinding{}, 0)

	// Should only have header + summary.
	if !strings.Contains(output, "Summary") {
		t.Error("expected Summary section in output")
	}
	if !strings.Contains(output, "Total findings: 0") {
		t.Error("expected zero findings count in summary")
	}
	if !strings.Contains(output, "Scanned files: 0") {
		t.Error("expected scanned files count in summary")
	}
}

func TestTerminalFormatter_Format_SingleL1Finding(t *testing.T) {
	formatter := NewTerminalFormatter()
	findings := []scorer.ScoredFinding{
		{
			Confidence: 100,
			Reason:     "Orphan file. No imports found anywhere in project.",
			File:       "src/main/java/com/app/legacy/OldParser.java",
			Layer:      "L1",
			Kind:       "file",
		},
	}
	output := formatter.Format(findings, 100)

	// Check layer header.
	if !strings.Contains(output, "L1 — Orphan Files (1 finding)") {
		t.Error("expected L1 header in output")
	}

	// Check finding output.
	if !strings.Contains(output, "[100%] src/main/java/com/app/legacy/OldParser.java") {
		t.Error("expected finding with confidence and file path")
	}
	if !strings.Contains(output, "Orphan file. No imports found anywhere in project.") {
		t.Error("expected reason in output")
	}

	// Check summary.
	if !strings.Contains(output, "L1: 1") {
		t.Error("expected L1 count of 1 in summary")
	}
}

func TestTerminalFormatter_Format_MultipleLayers(t *testing.T) {
	formatter := NewTerminalFormatter()
	findings := []scorer.ScoredFinding{
		{
			Confidence: 95,
			Reason:     "Public class with zero cross-file references.",
			File:       "src/main/java/com/app/util/UnusedHelper.java",
			Line:       ptr(14),
			Layer:      "L2",
			Kind:       "class",
		},
		{
			Confidence: 100,
			Reason:     "Orphan file. No imports found anywhere in project.",
			File:       "src/main/java/com/app/legacy/OldParser.java",
			Layer:      "L1",
			Kind:       "file",
		},
		{
			Confidence: 70,
			Reason:     "Private method with zero calls in same file.",
			File:       "src/main/java/com/app/service/UserService.java",
			Line:       ptr(42),
			Layer:      "L3",
			Kind:       "method",
		},
	}
	output := formatter.Format(findings, 100)

	// Check L1 section.
	if !strings.Contains(output, "L1 — Orphan Files (1 finding)") {
		t.Error("expected L1 header")
	}

	// Check L2 section.
	if !strings.Contains(output, "L2 — Unused Public Types (1 finding)") {
		t.Error("expected L2 header")
	}

	// Check L3 section.
	if !strings.Contains(output, "L3 — Unused Methods (1 finding)") {
		t.Error("expected L3 header")
	}

	// Verify ordering within layer groups - L1 should come first, then L2, then L3.
	l1Pos := strings.Index(output, "L1 —")
	l2Pos := strings.Index(output, "L2 —")
	l3Pos := strings.Index(output, "L3 —")
	if l1Pos > l2Pos || l2Pos > l3Pos {
		t.Error("expected L1, L2, L3 ordering by layer")
	}

	// Verify descending confidence within L1 group.
	l1Section := output[l1Pos:]
	l1ConfPos100 := strings.Index(l1Section, "[100%]")
	if l1ConfPos100 == -1 {
		t.Error("expected [100%] confidence marker in L1 section")
	}
}

func TestTerminalFormatter_Format_WithLineNumbers(t *testing.T) {
	formatter := NewTerminalFormatter()
	findings := []scorer.ScoredFinding{
		{
			Confidence: 95,
			Reason:     "Public class with zero cross-file references.",
			File:       "src/main/java/com/app/util/UnusedHelper.java",
			Line:       ptr(14),
			Layer:      "L2",
			Kind:       "class",
		},
	}
	output := formatter.Format(findings, 10)

	// Check file:line format.
	if !strings.Contains(output, "src/main/java/com/app/util/UnusedHelper.java:14") {
		t.Error("expected file:line format in output")
	}
}

func TestTerminalFormatter_Format_WithoutGit(t *testing.T) {
	formatter := NewTerminalFormatter()
	findings := []scorer.ScoredFinding{
		{
			Confidence: 100,
			Reason:     "Orphan file. No imports found anywhere in project.",
			File:       "src/main/java/com/app/legacy/OldParser.java",
			LastCommit: "", // Empty = no git info
			Layer:      "L1",
			Kind:       "file",
		},
	}
	output := formatter.Format(findings, 10)

	// Should not contain "Last commit" line.
	if strings.Contains(output, "Last commit:") {
		t.Error("expected no Last commit line when LastCommit is empty")
	}
}

func TestTerminalFormatter_Format_WithGitLastCommit(t *testing.T) {
	formatter := NewTerminalFormatter()
	findings := []scorer.ScoredFinding{
		{
			Confidence: 100,
			Reason:     "Orphan file. No imports found anywhere in project.",
			File:       "src/main/java/com/app/legacy/OldParser.java",
			LastCommit: "2024-03-12",
			Layer:      "L1",
			Kind:       "file",
		},
	}
	output := formatter.Format(findings, 10)

	// Should contain "Last commit:" line.
	if !strings.Contains(output, "Last commit: 2024-03-12") {
		t.Error("expected Last commit line with date")
	}
}

func TestTerminalFormatter_Format_L5SymbolFallback(t *testing.T) {
	formatter := NewTerminalFormatter()
	findings := []scorer.ScoredFinding{
		{
			Confidence: 70,
			Reason:     "Maven dependency not referenced in source code.",
			File:       "", // L5 findings have empty File; display should fall back to Symbol
			Symbol:     "com.google.guava:guava:31.1-jre",
			Layer:      "L5",
			Kind:       "dependency",
		},
	}
	output := formatter.Format(findings, 100)

	// REQ-OUTPUT-002: When File is empty, display Symbol (dependency coordinate).
	if !strings.Contains(output, "com.google.guava:guava:31.1-jre") {
		t.Error("expected Symbol (dependency coordinate) to be displayed when File is empty")
	}
	if !strings.Contains(output, "L5 — Unused Dependencies") {
		t.Error("expected L5 header in output")
	}
}

func TestTerminalFormatter_Format_SummaryCounts(t *testing.T) {
	formatter := NewTerminalFormatter()
	findings := []scorer.ScoredFinding{
		{
			Confidence: 100,
			Reason:     "Orphan file.",
			File:       "file1.java",
			Layer:      "L1",
			Kind:       "file",
		},
		{
			Confidence: 100,
			Reason:     "Orphan file.",
			File:       "file2.java",
			Layer:      "L1",
			Kind:       "file",
		},
		{
			Confidence: 95,
			Reason:     "Unused type.",
			File:       "UnusedHelper.java",
			Line:       ptr(10),
			Layer:      "L2",
			Kind:       "class",
		},
	}
	output := formatter.Format(findings, 1247)

	// Check total.
	if !strings.Contains(output, "Total findings: 3") {
		t.Error("expected Total findings: 3")
	}

	// Check layer counts.
	if !strings.Contains(output, "L1: 2  L2: 1  L3: 0  L5: 0") {
		t.Error("expected correct layer counts in summary")
	}

	// Check removable lines estimate.
	// L1: 2 * 50 = 100, L2: 1 * 30 = 30, L3: 0, L5: 0 => 130
	if !strings.Contains(output, "Estimated removable lines: 130") {
		t.Error("expected Estimated removable lines: 130")
	}

	// Check scanned files.
	if !strings.Contains(output, "Scanned files: 1247") {
		t.Error("expected Scanned files: 1247")
	}
}
