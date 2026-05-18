package scorer

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/YumaKakuya/distil/internal/detector"
)

// Finding is a unified input type for all detector layers.
type Finding struct {
	Layer      string // "L1", "L2", "L3", "L5"
	Confidence int
	Reason     string
	Modifiers  []string
	File       string
	Line       *int
	Symbol     string
	Kind       string // "file", "class", "method", "dependency"
	TestOnly   bool
}

// ScoredFinding is the output of the scoring engine.
type ScoredFinding struct {
	Confidence int
	Reason     string
	Modifiers  []string
	File       string
	Line       *int
	Symbol     string
	Kind       string
	LastCommit string
	Layer      string
}

// Context provides scoring context.
type Context struct {
	NoGit       bool
	ProjectRoot string
}

// Scorer computes final confidence scores.
type Scorer struct{}

// NewScorer creates a new Scorer.
func NewScorer() *Scorer {
	return &Scorer{}
}

// Score computes the final score for a finding.
// Returns nil if the finding should be excluded (confidence < 50).
func (s *Scorer) Score(f Finding, ctx Context) *ScoredFinding {
	confidence := f.Confidence
	modifiers := make([]string, len(f.Modifiers))
	copy(modifiers, f.Modifiers)

	// Git age bonus.
	lastCommit := ""
	if !ctx.NoGit && f.File != "" {
		date := s.queryGitLastCommit(f.File, ctx.ProjectRoot)
		if date != "" {
			lastCommit = date
			bonus := gitAgeBonus(date)
			if bonus > 0 {
				confidence += bonus
				modifiers = append(modifiers, fmt.Sprintf("git_age_bonus:+%d", bonus))
			}
		}
	}

	// Test-only annotation (does not change confidence).
	if f.TestOnly {
		modifiers = append(modifiers, "test_only_reference")
	}

	// Clamp to [0, 100].
	if confidence > 100 {
		confidence = 100
	}
	if confidence < 0 {
		confidence = 0
	}

	// Exclude if below threshold (REQ-SCORE-004).
	if confidence < 50 {
		return nil
	}

	return &ScoredFinding{
		Confidence: confidence,
		Reason:     f.Reason,
		Modifiers:  modifiers,
		File:       f.File,
		Line:       f.Line,
		Symbol:     f.Symbol,
		Kind:       f.Kind,
		LastCommit: formatLastCommit(lastCommit),
		Layer:      f.Layer,
	}
}

// queryGitLastCommit returns the ISO-8601 committer date of the last change
// to filePath, or empty string if git is unavailable or the file is untracked.
func (s *Scorer) queryGitLastCommit(filePath, projectRoot string) string {
	dir := projectRoot
	if dir == "" {
		dir = filepath.Dir(filePath)
	}

	// Use a path relative to the repo root so git can resolve it.
	gitPath := filePath
	if filepath.IsAbs(filePath) && projectRoot != "" {
		rel, err := filepath.Rel(projectRoot, filePath)
		if err == nil {
			gitPath = rel
		}
	}

	cmd := exec.Command("git", "log", "-1", "--format=%cI", "--", gitPath)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// gitAgeBonus returns the confidence bonus based on commit age.
// >24 months → +10, >12 months → +5.
func gitAgeBonus(commitDate string) int {
	t, err := time.Parse(time.RFC3339, commitDate)
	if err != nil {
		return 0
	}
	months := monthsSince(t)
	if months > 24 {
		return 10
	}
	if months > 12 {
		return 5
	}
	return 0
}

// monthsSince returns the number of whole months between t and now.
func monthsSince(t time.Time) int {
	now := time.Now()
	months := (now.Year()-t.Year())*12 + int(now.Month()) - int(t.Month())
	if now.Day() < t.Day() {
		months--
	}
	return months
}

// formatLastCommit converts an ISO-8601 timestamp to YYYY-MM-DD.
func formatLastCommit(isoDate string) string {
	if isoDate == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, isoDate)
	if err != nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// FromL1 converts an L1 finding to a generic Finding.
func FromL1(f detector.L1Finding) Finding {
	return Finding{
		Layer:      "L1",
		Confidence: f.Confidence,
		Reason:     f.Reason,
		Modifiers:  f.Modifiers,
		File:       f.File,
		Symbol:     f.File,
		Kind:       "file",
	}
}

// FromL2 converts an L2 finding to a generic Finding.
func FromL2(f detector.L2Finding) Finding {
	return Finding{
		Layer:      "L2",
		Confidence: f.Confidence,
		Reason:     f.Reason,
		Modifiers:  f.Modifiers,
		File:       f.File,
		Line:       &f.Line,
		Symbol:     f.Symbol,
		Kind:       "class",
	}
}

// FromL3 converts an L3 finding to a generic Finding.
func FromL3(f detector.L3Finding) Finding {
	testOnly := strings.Contains(strings.ToLower(f.Reason), "test-only")
	return Finding{
		Layer:      "L3",
		Confidence: f.Confidence,
		Reason:     f.Reason,
		Modifiers:  f.Modifiers,
		File:       f.File,
		Line:       &f.Line,
		Symbol:     f.Symbol,
		Kind:       "method",
		TestOnly:   testOnly,
	}
}

// FromL5 converts an L5 finding to a generic Finding.
func FromL5(f detector.L5Finding) Finding {
	return Finding{
		Layer:      "L5",
		Confidence: f.Confidence,
		Reason:     f.Reason,
		Modifiers:  f.Modifiers,
		Symbol:     f.Dependency,
		Kind:       "dependency",
	}
}
