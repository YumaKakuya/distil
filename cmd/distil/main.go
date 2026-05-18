package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/YumaKakuya/distil/internal/config"
	"github.com/YumaKakuya/distil/internal/detector"
	"github.com/YumaKakuya/distil/internal/discovery"
	"github.com/YumaKakuya/distil/internal/output"
	"github.com/YumaKakuya/distil/internal/parser"
	"github.com/YumaKakuya/distil/internal/scorer"
	"github.com/spf13/cobra"
)

const version = "0.1.0-dev"

// findingsError signals that dead code was found so main exits with code 1.
type findingsError struct{ count int }

func (e *findingsError) Error() string {
	return fmt.Sprintf("found %d dead code issue(s)", e.count)
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		if _, ok := err.(*findingsError); ok {
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

var rootCmd = &cobra.Command{
	Use:   "distil",
	Short: "Distil — CLI static analysis tool for dead code detection in Java",
	Long: `Distil is a CLI static analysis tool that detects dead code in Java projects
with confidence scoring and framework awareness (Spring, Lombok, JPA).`,
}

func init() {
	rootCmd.AddCommand(scanCmd)
	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(versionCmd)
	rootCmd.SetVersionTemplate("distil version {{.Version}}\n")
	rootCmd.Version = version

	scanCmd.Flags().IntVar(&aboveFlag, "above", 50, "Show only findings with confidence >= N")
	scanCmd.Flags().StringVar(&layerFlag, "layer", "all", "Filter by layer (L1, L2, L3, L5)")
	scanCmd.Flags().StringVar(&formatFlag, "format", "terminal", "Output format (terminal, json, or sarif)")
	scanCmd.Flags().StringVar(&configFlag, "config", ".distil.yml", "Config file path")
	scanCmd.Flags().BoolVar(&noGitFlag, "no-git", false, "Don't use git info")
	scanCmd.Flags().BoolVar(&verboseFlag, "verbose", false, "Verbose logging")
	scanCmd.Flags().BoolVar(&quietFlag, "quiet", false, "Summary only")
}

var (
	aboveFlag   int
	layerFlag   string
	formatFlag  string
	configFlag  string
	noGitFlag   bool
	verboseFlag bool
	quietFlag   bool
)

var scanCmd = &cobra.Command{
	Use:          "scan [path]",
	Short:        "Scan project for dead code",
	Long:         `Scan a Java project directory for dead code. If no path is provided, scans the current directory.`,
	Args:         cobra.MaximumNArgs(1),
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		path := "."
		if len(args) > 0 {
			path = args[0]
		}

		configPath := configFlag
		if !cmd.Flags().Changed("config") {
			// Default config: resolve relative to scan target path, not cwd
			configPath = filepath.Join(path, ".distil.yml")
		}
		cfg, err := config.Load(configPath)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}
		if !cfg.FrameworksSet {
			cfg.Frameworks = config.AutoDetectFrameworks(path)
		}
		validFormats := map[string]bool{"terminal": true, "json": true, "sarif": true}
		if !validFormats[formatFlag] {
			return fmt.Errorf("unsupported format %q (must be terminal, json, or sarif)", formatFlag)
		}
		validLayers := map[string]bool{"all": true, "L1": true, "L2": true, "L3": true, "L5": true}
		if !validLayers[layerFlag] {
			return fmt.Errorf("invalid layer %q (must be all, L1, L2, L3, or L5)", layerFlag)
		}
		minConfidence := aboveFlag
		if !cmd.Flags().Changed("above") {
			minConfidence = cfg.MinConfidence
		}

		startTime := time.Now()
		entryPoints := detector.NewEntryPointDetector(cfg)

		// Discovery + parse (shared for all layers)
		javaFiles, err := discovery.FindJavaFilesWithGit(path, !noGitFlag)
		if err != nil {
			return fmt.Errorf("discovering files: %w", err)
		}
		// Pre-filter files to process.
		// Normalize discovered paths relative to scan root so that
		// include/exclude glob patterns (e.g. src/main/java/**/*.java)
		// match regardless of whether the user passed an absolute target.
		var toProcess []string
		for _, f := range javaFiles {
			relPath, rerr := filepath.Rel(path, f)
			if rerr != nil {
				relPath = f
			}
			if !cfg.ShouldScan(relPath) {
				continue
			}
			toProcess = append(toProcess, f)
		}

		// Bounded parallel parse via chunk-partitioned worker pool.
		// Each worker processes a contiguous chunk; results written to
		// pre-allocated slice by index, preserving input file order.
		numWorkers := runtime.GOMAXPROCS(0)
		if numWorkers < 1 {
			numWorkers = 1
		}
		if len(toProcess) < numWorkers {
			numWorkers = len(toProcess)
		}

		var parsedFiles []*parser.ParsedFile
		if len(toProcess) > 0 {
			parsedFiles = make([]*parser.ParsedFile, len(toProcess))

			var (
				parseErrOnce sync.Once
				parseErrVal  error
				parseAborted atomic.Bool
			)

			var wg sync.WaitGroup
			chunkSize := (len(toProcess) + numWorkers - 1) / numWorkers
			for w := 0; w < numWorkers; w++ {
				start := w * chunkSize
				if start >= len(toProcess) {
					break
				}
				end := start + chunkSize
				if end > len(toProcess) {
					end = len(toProcess)
				}
				wg.Add(1)
				go func(start, end int) {
					defer wg.Done()
					for i := start; i < end; i++ {
						if parseAborted.Load() {
							return
						}
						if verboseFlag {
							fmt.Fprintf(os.Stderr, "Parsing %s\n", toProcess[i])
						}
						pf, err := parser.ParseFile(toProcess[i])
						if err != nil {
							parseErrOnce.Do(func() {
								parseErrVal = fmt.Errorf("parse error in %s: %w", toProcess[i], err)
							})
							parseAborted.Store(true)
							return
						}
						parsedFiles[i] = pf
					}
				}(start, end)
			}
			wg.Wait()

			if parseErrVal != nil {
				return parseErrVal
			}
		}

		// L1 detection (from parsed files, respecting config filters)
		fileGraph := detector.BuildFileGraph(parsedFiles)

		// Enrich with Spring auto-configuration metadata references so that
		// classes registered via spring.factories / AutoConfiguration.imports
		// are not falsely flagged as L1 orphans.
		detector.EnrichFileGraphWithSpringAutoConfig(fileGraph, path, parsedFiles)

		l1Detector := detector.NewL1Detector(fileGraph, entryPoints, cfg.Frameworks)
		l1Detector.SetSkipAnnotations(cfg.SkipAnnotations)
		l1Detector.SetParsedFiles(parsedFiles)
		l1Findings := l1Detector.Detect()

		// Build graphs and run remaining detectors
		symbolGraph := detector.BuildSymbolGraph(parsedFiles)
		l2Detector := detector.NewL2Detector(parsedFiles, nil, symbolGraph, cfg.Frameworks)
		l2Detector.SetSkipAnnotations(cfg.SkipAnnotations)
		l2Detector.SetEntryPoints(entryPoints)
		l2Findings := l2Detector.Detect()
		l3Detector := detector.NewL3Detector(parsedFiles, symbolGraph, entryPoints, cfg.Frameworks)
		l3Detector.SetSkipAnnotations(cfg.SkipAnnotations)
		l3Findings := l3Detector.Detect()
		l5Detector, err := detector.NewL5DetectorWithGit(path, !noGitFlag)
		if err != nil {
			return fmt.Errorf("L5 detection: %w", err)
		}
		l5Findings := l5Detector.Detect()

		// Score
		s := scorer.NewScorer()
		ctx := scorer.Context{NoGit: noGitFlag, ProjectRoot: path}
		var allFindings []scorer.ScoredFinding
		for _, f := range l1Findings {
			if scored := s.Score(scorer.FromL1(f), ctx); scored != nil {
				allFindings = append(allFindings, *scored)
			}
		}
		for _, f := range l2Findings {
			if scored := s.Score(scorer.FromL2(f), ctx); scored != nil {
				allFindings = append(allFindings, *scored)
			}
		}
		for _, f := range l3Findings {
			if scored := s.Score(scorer.FromL3(f), ctx); scored != nil {
				allFindings = append(allFindings, *scored)
			}
		}
		for _, f := range l5Findings {
			if scored := s.Score(scorer.FromL5(f), ctx); scored != nil {
				allFindings = append(allFindings, *scored)
			}
		}
		// Collect unmapped dependencies for informational reporting only.
		// They are NOT scored findings and do NOT trigger exit code 1.
		unmappedDeps := l5Detector.Unmapped()

		// Filter
		if layerFlag != "all" {
			filtered := make([]scorer.ScoredFinding, 0, len(allFindings))
			for _, f := range allFindings {
				if f.Layer == layerFlag {
					filtered = append(filtered, f)
				}
			}
			allFindings = filtered
		}
		filtered := make([]scorer.ScoredFinding, 0, len(allFindings))
		for _, f := range allFindings {
			if f.Confidence >= minConfidence {
				filtered = append(filtered, f)
			}
		}
		allFindings = filtered

		// Output
		scannedCount := len(parsedFiles)
		scanDurationMs := time.Since(startTime).Milliseconds()

		switch formatFlag {
		case "json":
			fmt.Print(output.FormatJSON(allFindings, scannedCount, version, scanDurationMs))
		case "sarif":
			fmt.Print(output.FormatSARIF(allFindings, scannedCount, version, scanDurationMs))
		default: // terminal
			if quietFlag {
				counts := map[string]int{"L1": 0, "L2": 0, "L3": 0, "L5": 0}
				for _, f := range allFindings {
					counts[f.Layer]++
				}
				fmt.Printf("Summary\n=======\nTotal findings: %d\n  L1: %d  L2: %d  L3: %d  L5: %d\nScanned files: %d\n",
					len(allFindings), counts["L1"], counts["L2"], counts["L3"], counts["L5"], scannedCount)
			} else {
				fmt.Print(output.NewTerminalFormatter().Format(allFindings, scannedCount))
			}
		}

		// Informational: unmapped L5 dependencies (REQ-L5-005).
		// Terminal-only: notes would corrupt JSON/SARIF machine-readable output.
		if formatFlag == "terminal" && (layerFlag == "all" || layerFlag == "L5") {
			if len(unmappedDeps) > 0 {
				fmt.Printf("\nNote: %d unmapped Maven dependenc%s (not scored):\n",
					len(unmappedDeps),
					map[bool]string{true: "y", false: "ies"}[len(unmappedDeps) == 1])
				for _, d := range unmappedDeps {
					fmt.Printf("  %s  — %s\n", d.Dependency, d.Reason)
				}
			}
		}

		if len(allFindings) > 0 {
			return &findingsError{count: len(allFindings)}
		}
		return nil
	},
}

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Generate a .distil.yml template",
	Long:  `Generate a .distil.yml configuration template in the current directory.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		outputPath := ".distil.yml"
		if _, err := os.Stat(outputPath); err == nil {
			return fmt.Errorf("%s already exists", outputPath)
		}

		template := `# Distil configuration
# See: https://github.com/YumaKakuya/distil
version: 1

# File patterns to scan
include:
  - "src/main/java/**/*.java"

# File patterns to exclude
exclude:
  - "**/generated/**"

# Minimum confidence threshold (0-100)
min_confidence: 50

# Additional entry points (annotations with @, method signatures)
entry_points: []

# Framework detection (auto-detected from pom.xml/build.gradle if omitted)
# frameworks:
#   spring: true
#   lombok: true
#   jpa: true

# Annotations that suppress dead code detection
skip_annotations:
  - "Generated"
  - "SuppressWarnings"
`
		if err := os.WriteFile(outputPath, []byte(template), 0644); err != nil {
			return fmt.Errorf("writing %s: %w", outputPath, err)
		}
		fmt.Printf("Created %s\n", outputPath)
		return nil
	},
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version information",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("distil version %s\n", version)
		os.Exit(0)
	},
}
