package output

import (
	"fmt"
	"sort"
	"strings"

	"github.com/YumaKakuya/distil/internal/scorer"
)

// TerminalFormatter implements Formatter for human-readable terminal output.
// It groups findings by layer and sorts each group by confidence descending.
type TerminalFormatter struct{}

// NewTerminalFormatter creates a new TerminalFormatter.
func NewTerminalFormatter() *TerminalFormatter {
	return &TerminalFormatter{}
}

// Format formats findings into a human-readable terminal output string.
func (f *TerminalFormatter) Format(findings []scorer.ScoredFinding, scannedFiles int) string {
	if findings == nil {
		findings = []scorer.ScoredFinding{}
	}

	// Group findings by layer.
	groups := groupByLayer(findings)

	// Determine layer order (L1, L2, L3, L5).
	layerOrder := []string{"L1", "L2", "L3", "L5"}
	layerTitles := map[string]string{
		"L1": "Orphan Files",
		"L2": "Unused Public Types",
		"L3": "Unused Methods",
		"L5": "Unused Dependencies",
	}

	var b strings.Builder

	for _, layer := range layerOrder {
		groupFindings := groups[layer]
		if len(groupFindings) == 0 {
			continue
		}

		// Sort by confidence descending within each group.
		sort.Slice(groupFindings, func(i, j int) bool {
			return groupFindings[i].Confidence > groupFindings[j].Confidence
		})

		title := layerTitles[layer]
		b.WriteString(fmt.Sprintf("%s — %s (%d finding%s)\n", layer, title, len(groupFindings), plural(len(groupFindings))))
		b.WriteString(strings.Repeat("=", len(layer)+len(" — ")+len(title)) + "\n")
		b.WriteString("\n")

		for _, finding := range groupFindings {
			f.writeFinding(&b, finding)
		}
		b.WriteString("\n")
	}

	// Summary section.
	f.writeSummary(&b, findings, scannedFiles)

	return b.String()
}

// writeFinding writes a single finding in terminal format.
func (f *TerminalFormatter) writeFinding(b *strings.Builder, finding scorer.ScoredFinding) {
	// Confidence score with 3-char width.
	// Compute display target: prefer File, then Symbol, then Kind, then fallback.
	target := finding.File
	if target == "" {
		target = finding.Symbol
	}
	if target == "" {
		target = finding.Kind
	}
	if target == "" {
		target = "(unknown)"
	}
	fmt.Fprintf(b, "[%3d%%] %s", finding.Confidence, target)

	// Line number if present.
	if finding.Line != nil {
		fmt.Fprintf(b, ":%d", *finding.Line)
	}
	b.WriteString("\n")

	// Reason.
	b.WriteString("       ")
	b.WriteString(finding.Reason)
	b.WriteString("\n")

	// Last commit date if present.
	if finding.LastCommit != "" {
		b.WriteString("       Last commit: ")
		b.WriteString(finding.LastCommit)
		b.WriteString("\n")
	}

	b.WriteString("\n")
}

// writeSummary writes the summary section.
func (f *TerminalFormatter) writeSummary(b *strings.Builder, findings []scorer.ScoredFinding, scannedFiles int) {
	b.WriteString("Summary\n")
	b.WriteString(strings.Repeat("=", 7) + "\n")

	total := len(findings)
	b.WriteString(fmt.Sprintf("Total findings: %d\n", total))

	// Count by layer.
	counts := map[string]int{"L1": 0, "L2": 0, "L3": 0, "L5": 0}
	for _, f := range findings {
		if _, ok := counts[f.Layer]; ok {
			counts[f.Layer]++
		}
	}

	b.WriteString(fmt.Sprintf("  L1: %d  L2: %d  L3: %d  L5: %d\n", counts["L1"], counts["L2"], counts["L3"], counts["L5"]))

	// Estimated removable lines (placeholder heuristic for Phase 1).
	estimatedLines := estimateRemovableLines(findings)
	b.WriteString(fmt.Sprintf("Estimated removable lines: %d\n", estimatedLines))

	b.WriteString(fmt.Sprintf("Scanned files: %d\n", scannedFiles))
}

// groupByLayer groups findings by their layer field.
func groupByLayer(findings []scorer.ScoredFinding) map[string][]scorer.ScoredFinding {
	groups := make(map[string][]scorer.ScoredFinding)
	for _, finding := range findings {
		groups[finding.Layer] = append(groups[finding.Layer], finding)
	}
	return groups
}

// estimateRemovableLines provides a placeholder heuristic for Phase 1.
func estimateRemovableLines(findings []scorer.ScoredFinding) int {
	// Placeholder values for Phase 1.
	// L1 = file-level (placeholder 50 lines per orphan file)
	// L2 = class-level (placeholder 30 lines per unused type)
	// L3 = method-level (placeholder 10 lines per unused method)
	// L5 = dependency-level (placeholder 1 line per unused dependency)
	const (
		l1Lines = 50
		l2Lines = 30
		l3Lines = 10
		l5Lines = 1
	)

	total := 0
	for _, f := range findings {
		switch f.Layer {
		case "L1":
			total += l1Lines
		case "L2":
			total += l2Lines
		case "L3":
			total += l3Lines
		case "L5":
			total += l5Lines
		}
	}
	return total
}

// plural returns "s" for count != 1, empty string otherwise.
func plural(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}
