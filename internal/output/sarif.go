package output

import (
	"encoding/json"
	"fmt"

	"github.com/YumaKakuya/distil/internal/scorer"
)

// --- SARIF 2.1.0 output structures ---

// sarifRoot is the top-level SARIF 2.1.0 document.
type sarifRoot struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	InformationURI string      `json:"informationUri"`
	Version        string      `json:"version"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID               string         `json:"id"`
	ShortDescription sarifMessage   `json:"shortDescription"`
	HelpURI          string         `json:"helpUri"`
	Properties       sarifRuleProps `json:"properties,omitempty"`
}

type sarifRuleProps struct {
	Layer string `json:"layer"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifResult struct {
	RuleID     string           `json:"ruleId"`
	Level      string           `json:"level"`
	Message    sarifMessage     `json:"message"`
	Locations  []sarifLocation  `json:"locations"`
	Properties sarifResultProps `json:"properties,omitempty"`
}

type sarifResultProps struct {
	Confidence int `json:"confidence"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           *sarifRegion          `json:"region,omitempty"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

// --- SARIF rule definitions ---

var sarifRules = []sarifRule{
	{
		ID:               "L1/orphan-file",
		ShortDescription: sarifMessage{Text: "Orphan file — no references from any other file in the project"},
		HelpURI:          "https://github.com/YumaKakuya/distil#l1-orphan-file-detection",
		Properties:       sarifRuleProps{Layer: "L1"},
	},
	{
		ID:               "L2/unused-type",
		ShortDescription: sarifMessage{Text: "Unused public type — class/interface/enum not referenced outside its defining file"},
		HelpURI:          "https://github.com/YumaKakuya/distil#l2-unused-public-type-detection",
		Properties:       sarifRuleProps{Layer: "L2"},
	},
	{
		ID:               "L3/unused-method",
		ShortDescription: sarifMessage{Text: "Unused method — defined but never called in the project"},
		HelpURI:          "https://github.com/YumaKakuya/distil#l3-unused-method-detection",
		Properties:       sarifRuleProps{Layer: "L3"},
	},
	{
		ID:               "L5/unused-dependency",
		ShortDescription: sarifMessage{Text: "Unused dependency — declared in build configuration but not imported"},
		HelpURI:          "https://github.com/YumaKakuya/distil#l5-unused-dependency-detection",
		Properties:       sarifRuleProps{Layer: "L5"},
	},
}

// FormatSARIF returns findings as a SARIF 2.1.0 JSON string per Spec REQ-OUT-007.
// Output is valid for GitHub Code Scanning upload.
func FormatSARIF(findings []scorer.ScoredFinding, scannedFiles int, toolVersion string, durationMs int64) string {
	if findings == nil {
		findings = []scorer.ScoredFinding{}
	}

	results := make([]sarifResult, len(findings))
	for i, f := range findings {
		ruleID := layerToRuleID(f.Layer)

		uri := f.File
		if uri == "" {
			// For dependency findings without a file path, use the symbol
			// (e.g., "com.google.guava:guava") as a reference identifier.
			uri = f.Symbol
		}

		loc := sarifLocation{
			PhysicalLocation: sarifPhysicalLocation{
				ArtifactLocation: sarifArtifactLocation{
					URI: uri,
				},
			},
		}
		if f.Line != nil {
			loc.PhysicalLocation.Region = &sarifRegion{
				StartLine: *f.Line,
			}
		}

		results[i] = sarifResult{
			RuleID:    ruleID,
			Level:     "warning",
			Message:   sarifMessage{Text: fmt.Sprintf("[%s] %s", f.Layer, f.Reason)},
			Locations: []sarifLocation{loc},
			Properties: sarifResultProps{
				Confidence: f.Confidence,
			},
		}
	}

	out := sarifRoot{
		Schema:  "https://raw.githubusercontent.com/oasis-tcs/sarif-spec/master/Schemata/sarif-schema-2.1.0.json",
		Version: "2.1.0",
		Runs: []sarifRun{
			{
				Tool: sarifTool{
					Driver: sarifDriver{
						Name:           "Distil",
						InformationURI: "https://github.com/YumaKakuya/distil",
						Version:        toolVersion,
						Rules:          sarifRules,
					},
				},
				Results: results,
			},
		},
	}

	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return "{}\n"
	}
	return string(b) + "\n"
}

// layerToRuleID maps a detection layer string to a SARIF rule ID.
func layerToRuleID(layer string) string {
	switch layer {
	case "L1":
		return "L1/orphan-file"
	case "L2":
		return "L2/unused-type"
	case "L3":
		return "L3/unused-method"
	case "L5":
		return "L5/unused-dependency"
	default:
		return "L1/orphan-file"
	}
}
