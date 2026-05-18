package output

import "github.com/YumaKakuya/distil/internal/scorer"

// Formatter defines the interface for output formatters.
type Formatter interface {
	Format(findings []scorer.ScoredFinding, scannedFiles int) string
}
