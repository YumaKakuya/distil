package scorer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YumaKakuya/distil/internal/detector"
)

// setupGitRepo initialises a temporary git repository, writes a single file,
// and commits it with a date offset by years/months from now.
// It returns the repository root and the absolute path to the committed file.
func setupGitRepo(t *testing.T, years, months int) (string, string) {
	t.Helper()
	tmpDir := t.TempDir()

	if err := exec.Command("git", "-C", tmpDir, "init").Run(); err != nil {
		t.Fatalf("git init failed: %v", err)
	}
	if err := exec.Command("git", "-C", tmpDir, "config", "user.email", "test@test.com").Run(); err != nil {
		t.Fatalf("git config email failed: %v", err)
	}
	if err := exec.Command("git", "-C", tmpDir, "config", "user.name", "Test").Run(); err != nil {
		t.Fatalf("git config name failed: %v", err)
	}

	filePath := filepath.Join(tmpDir, "Test.java")
	if err := os.WriteFile(filePath, []byte("class Test {}"), 0644); err != nil {
		t.Fatalf("write file failed: %v", err)
	}

	commitDate := gitAgeBonusAnchor(years, months)
	env := append(os.Environ(),
		"GIT_AUTHOR_DATE="+commitDate,
		"GIT_COMMITTER_DATE="+commitDate,
	)

	if err := exec.Command("git", "-C", tmpDir, "add", ".").Run(); err != nil {
		t.Fatalf("git add failed: %v", err)
	}

	cmd := exec.Command("git", "-C", tmpDir, "commit", "-m", "test")
	cmd.Env = env
	if err := cmd.Run(); err != nil {
		t.Fatalf("git commit failed: %v", err)
	}

	return tmpDir, filePath
}

// 1. L1 orphan (100%) + git age 24mo → 110% clamped to 100%
func TestL1OrphanWithGitAge24Months(t *testing.T) {
	tmpDir, filePath := setupGitRepo(t, -2, -2) // 26 months ago

	finding := Finding{
		Layer:      "L1",
		Confidence: 100,
		Reason:     "Orphan file. No imports found anywhere in project.",
		File:       filePath,
		Symbol:     filePath,
		Kind:       "file",
	}

	scorer := NewScorer()
	ctx := Context{ProjectRoot: tmpDir}
	result := scorer.Score(finding, ctx)

	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Confidence != 100 {
		t.Errorf("expected confidence 100, got %d", result.Confidence)
	}
	if result.LastCommit == "" {
		t.Error("expected LastCommit to be set")
	}
	hasGitBonus := false
	for _, m := range result.Modifiers {
		if m == "git_age_bonus:+10" {
			hasGitBonus = true
		}
	}
	if !hasGitBonus {
		t.Errorf("expected git_age_bonus:+10 modifier, got %v", result.Modifiers)
	}
}

// 2. L2 unused type (95%) + git age 12mo → 100%
func TestL2UnusedTypeWithGitAge12Months(t *testing.T) {
	tmpDir, filePath := setupGitRepo(t, -1, -2) // 14 months ago

	line := 10
	finding := Finding{
		Layer:      "L2",
		Confidence: 95,
		Reason:     "Public type with zero cross-file references.",
		File:       filePath,
		Line:       &line,
		Symbol:     "com.example.OldType",
		Kind:       "class",
	}

	scorer := NewScorer()
	ctx := Context{ProjectRoot: tmpDir}
	result := scorer.Score(finding, ctx)

	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Confidence != 100 {
		t.Errorf("expected confidence 100, got %d", result.Confidence)
	}
	hasGitBonus := false
	for _, m := range result.Modifiers {
		if m == "git_age_bonus:+5" {
			hasGitBonus = true
		}
	}
	if !hasGitBonus {
		t.Errorf("expected git_age_bonus:+5 modifier, got %v", result.Modifiers)
	}
}

// 3. L3 private method (100%) + reflection → 70% (detector applies -30, scorer passes through)
func TestL3PrivateMethodWithReflection(t *testing.T) {
	line := 42
	finding := Finding{
		Layer:      "L3",
		Confidence: 70, // detector already applied reflection -30 (100-30=70)
		Reason:     "Private method with zero calls in same file.",
		Modifiers:  []string{"reflection:-30"},
		File:       "src/main/java/Example.java",
		Line:       &line,
		Symbol:     "com.example.Example#privateMethod()",
		Kind:       "method",
	}

	scorer := NewScorer()
	ctx := Context{NoGit: true}
	result := scorer.Score(finding, ctx)

	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Confidence != 70 {
		t.Errorf("expected confidence 70, got %d", result.Confidence)
	}
	hasReflection := false
	for _, m := range result.Modifiers {
		if m == "reflection:-30" {
			hasReflection = true
		}
	}
	if !hasReflection {
		t.Errorf("expected reflection:-30 modifier, got %v", result.Modifiers)
	}
}

// 4. Score <50% → excluded (detector already applied modifiers)
func TestScoreBelow50Excluded(t *testing.T) {
	line := 1
	finding := Finding{
		Layer:      "L3",
		Confidence: 35, // detector applied reflection -30 to base 65, resulting in 35
		Reason:     "Public method with zero project-wide calls.",
		Modifiers:  []string{"reflection:-30"},
		File:       "src/main/java/Example.java",
		Line:       &line,
		Symbol:     "com.example.Example#reflectedMethod()",
		Kind:       "method",
	}

	scorer := NewScorer()
	ctx := Context{NoGit: true}
	result := scorer.Score(finding, ctx)

	if result != nil {
		t.Errorf("expected nil (excluded), got %+v", result)
	}
}

// 5. No git info → LastCommit empty
func TestNoGitInfo(t *testing.T) {
	finding := Finding{
		Layer:      "L1",
		Confidence: 100,
		Reason:     "Orphan file.",
		File:       "/tmp/not-a-git-repo/Orphan.java",
		Symbol:     "/tmp/not-a-git-repo/Orphan.java",
		Kind:       "file",
	}

	scorer := NewScorer()
	ctx := Context{NoGit: true}
	result := scorer.Score(finding, ctx)

	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.LastCommit != "" {
		t.Errorf("expected empty LastCommit, got %q", result.LastCommit)
	}
	for _, m := range result.Modifiers {
		if strings.HasPrefix(m, "git_age_bonus") {
			t.Errorf("expected no git bonus, got %s", m)
		}
	}
}

// Test-only annotation does not change confidence.
func TestTestOnlyAnnotation(t *testing.T) {
	line := 10
	finding := Finding{
		Layer:      "L3",
		Confidence: 95,
		Reason:     "Public method with test-only references.",
		File:       "src/main/java/Example.java",
		Line:       &line,
		Symbol:     "com.example.Example#testedMethod()",
		Kind:       "method",
		TestOnly:   true,
	}

	scorer := NewScorer()
	ctx := Context{NoGit: true}
	result := scorer.Score(finding, ctx)

	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.Confidence != 95 {
		t.Errorf("expected confidence 95 (unchanged), got %d", result.Confidence)
	}
	hasTestOnly := false
	for _, m := range result.Modifiers {
		if m == "test_only_reference" {
			hasTestOnly = true
		}
	}
	if !hasTestOnly {
		t.Errorf("expected test_only_reference modifier, got %v", result.Modifiers)
	}
}

// Confidence above 100 is clamped (uses real git age to test clamp).
func TestClampAbove100(t *testing.T) {
	tmpDir, filePath := setupGitRepo(t, -2, -2) // 26 months ago → +10 bonus

	finding := Finding{
		Layer:      "L2",
		Confidence: 95,
		File:       filePath,
		Kind:       "class",
	}

	scorer := NewScorer()
	ctx := Context{ProjectRoot: tmpDir}
	result := scorer.Score(finding, ctx)

	if result == nil {
		t.Fatal("expected result, got nil")
	}
	// 95 + 10 (git_age) = 105, clamped to 100
	if result.Confidence != 100 {
		t.Errorf("expected confidence clamped to 100, got %d", result.Confidence)
	}
}

// Conversion helpers correctly map detector findings.
func TestFromL3DetectsTestOnly(t *testing.T) {
	l3 := detector.L3Finding{
		File:       "src/main/java/Example.java",
		Line:       10,
		Symbol:     "com.example.Example#foo()",
		Confidence: 90,
		Reason:     "Public method with test-only references.",
		Modifiers:  []string{},
	}
	f := FromL3(l3)
	if !f.TestOnly {
		t.Error("expected TestOnly=true for test-only reason")
	}
	if f.Line == nil || *f.Line != 10 {
		t.Errorf("expected line 10, got %v", f.Line)
	}
	if f.Layer != "L3" {
		t.Errorf("expected layer L3, got %s", f.Layer)
	}
	if f.Kind != "method" {
		t.Errorf("expected kind method, got %s", f.Kind)
	}
}

func TestScore_ReflectionNotDoubleApplied(t *testing.T) {
	s := NewScorer()
	f := Finding{
		Layer:      "L3",
		Confidence: 65, // detector already applied -30 (95-30=65)
		Reason:     "Public method with zero project-wide calls.",
		Modifiers:  []string{"reflection:-30"},
		Symbol:     "com.app.Foo#bar()",
		Kind:       "method",
	}
	ctx := Context{NoGit: true}
	scored := s.Score(f, ctx)
	if scored == nil {
		t.Fatalf("expected finding to not be excluded (confidence 65 >= 50)")
	}
	if scored.Confidence != 65 {
		t.Errorf("expected confidence 65, got %d", scored.Confidence)
	}
}

func TestScore_L1ReflectionNotDoubleApplied(t *testing.T) {
	s := NewScorer()
	f := Finding{
		Layer:      "L1",
		Confidence: 70, // detector already applied -30 (100-30=70)
		Reason:     "Orphan file.",
		Modifiers:  []string{"reflection:-30"},
		File:       "test.java",
		Symbol:     "test.java",
		Kind:       "file",
	}
	ctx := Context{NoGit: true}
	scored := s.Score(f, ctx)
	if scored == nil {
		t.Fatalf("expected finding to not be excluded")
	}
	if scored.Confidence != 70 {
		t.Errorf("expected confidence 70, got %d", scored.Confidence)
	}
}

func TestFromL1Conversion(t *testing.T) {
	l1 := detector.L1Finding{
		File:       "src/main/java/Orphan.java",
		Confidence: 100,
		Reason:     "Orphan file.",
		Modifiers:  []string{"reflection:-30"},
	}
	f := FromL1(l1)
	if f.Layer != "L1" {
		t.Errorf("expected layer L1, got %s", f.Layer)
	}
	if f.Kind != "file" {
		t.Errorf("expected kind file, got %s", f.Kind)
	}
	if f.Line != nil {
		t.Errorf("expected nil line for L1, got %v", f.Line)
	}
}

func TestFromL2Conversion(t *testing.T) {
	l2 := detector.L2Finding{
		File:       "src/main/java/Unused.java",
		Line:       5,
		Symbol:     "com.example.Unused",
		Confidence: 95,
		Reason:     "Public type with zero cross-file references.",
	}
	f := FromL2(l2)
	if f.Layer != "L2" {
		t.Errorf("expected layer L2, got %s", f.Layer)
	}
	if f.Kind != "class" {
		t.Errorf("expected kind class, got %s", f.Kind)
	}
	if f.Line == nil || *f.Line != 5 {
		t.Errorf("expected line 5, got %v", f.Line)
	}
}

func TestFromL5Conversion(t *testing.T) {
	l5 := detector.L5Finding{
		Dependency: "org.example:unused",
		GroupID:    "org.example",
		ArtifactID: "unused",
		Confidence: 100,
		Reason:     "Dependency with zero imports.",
	}
	f := FromL5(l5)
	if f.Layer != "L5" {
		t.Errorf("expected layer L5, got %s", f.Layer)
	}
	if f.Kind != "dependency" {
		t.Errorf("expected kind dependency, got %s", f.Kind)
	}
	if f.Symbol != "org.example:unused" {
		t.Errorf("expected symbol org.example:unused, got %s", f.Symbol)
	}
}

// Git age bonus helper edge cases.
// The anchor day exists in every month and is never later than today's day.
func gitAgeBonusAnchor(years, months int) string {
	now := time.Now()
	safeDay := now.Day()
	if safeDay > 28 {
		safeDay = 28
	}
	anchor := time.Date(now.Year(), now.Month(), safeDay, 0, 0, 0, 0, now.Location())
	return anchor.AddDate(years, months, 0).Format(time.RFC3339)
}

func TestGitAgeBonusExact24Months(t *testing.T) {
	// Spec says >24 months for +10. Exactly 24 months qualifies for +5 (>12).
	bonus := gitAgeBonus(gitAgeBonusAnchor(-2, 0))
	if bonus != 5 {
		t.Errorf("expected bonus 5 for exactly 24 months, got %d", bonus)
	}
}

func TestGitAgeBonusExact12Months(t *testing.T) {
	// Spec says >12 months for +5. Exactly 12 months gets 0.
	bonus := gitAgeBonus(gitAgeBonusAnchor(-1, 0))
	if bonus != 0 {
		t.Errorf("expected bonus 0 for exactly 12 months, got %d", bonus)
	}
}

func TestGitAgeBonus11Months(t *testing.T) {
	bonus := gitAgeBonus(gitAgeBonusAnchor(0, -11))
	if bonus != 0 {
		t.Errorf("expected bonus 0 for 11 months, got %d", bonus)
	}
}

func TestGitAgeBonus13Months(t *testing.T) {
	bonus := gitAgeBonus(gitAgeBonusAnchor(-1, -1))
	if bonus != 5 {
		t.Errorf("expected bonus 5 for 13 months, got %d", bonus)
	}
}
