package output

import (
	"encoding/json"
	"sort"

	"github.com/YumaKakuya/distil/internal/scorer"
)

// jsonOutput is the top-level JSON output structure per REQ-OUT-006.
type jsonOutput struct {
	Version        string        `json:"version"`
	ScannedFiles   int           `json:"scanned_files"`
	ScanDurationMs int64         `json:"scan_duration_ms"`
	Findings       []jsonFinding `json:"findings"`
	Summary        jsonSummary   `json:"summary"`
}

// jsonFinding represents a single dead-code finding in JSON format.
type jsonFinding struct {
	Kind       string   `json:"kind"`
	Confidence int      `json:"confidence"`
	File       string   `json:"file"`
	Line       *int     `json:"line"`
	Symbol     string   `json:"symbol"`
	Reason     string   `json:"reason"`
	Modifiers  []string `json:"modifiers"`
	LastCommit string   `json:"last_commit"`
	Layer      string   `json:"layer"`
}

// jsonSummary represents the summary section of JSON output.
type jsonSummary struct {
	Total                   int            `json:"total"`
	ByLayer                 map[string]int `json:"by_layer"`
	EstimatedRemovableLines int            `json:"estimated_removable_lines"`
}

// FormatJSON returns findings as a JSON string per Spec REQ-OUT-005 / REQ-OUT-006.
// Machine-readable: no terminal-only notes or unmapped-dependency informational text.
func FormatJSON(findings []scorer.ScoredFinding, scannedFiles int, toolVersion string, durationMs int64) string {
	if findings == nil {
		findings = []scorer.ScoredFinding{}
	}

	// Sort by layer then confidence descending for deterministic output.
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Layer != findings[j].Layer {
			return findings[i].Layer < findings[j].Layer
		}
		return findings[i].Confidence > findings[j].Confidence
	})

	jfindings := make([]jsonFinding, len(findings))
	for i, f := range findings {
		modifiers := f.Modifiers
		if modifiers == nil {
			modifiers = []string{}
		}
		jfindings[i] = jsonFinding{
			Kind:       f.Kind,
			Confidence: f.Confidence,
			File:       f.File,
			Line:       f.Line,
			Symbol:     f.Symbol,
			Reason:     f.Reason,
			Modifiers:  modifiers,
			LastCommit: f.LastCommit,
			Layer:      f.Layer,
		}
	}

	byLayer := map[string]int{"L1": 0, "L2": 0, "L3": 0, "L5": 0}
	for _, f := range findings {
		byLayer[f.Layer]++
	}

	out := jsonOutput{
		Version:        toolVersion,
		ScannedFiles:   scannedFiles,
		ScanDurationMs: durationMs,
		Findings:       jfindings,
		Summary: jsonSummary{
			Total:                   len(findings),
			ByLayer:                 byLayer,
			EstimatedRemovableLines: estimateRemovableLines(findings),
		},
	}

	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "{}\n"
	}
	return string(b) + "\n"
}
