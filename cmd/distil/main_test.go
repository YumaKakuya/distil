package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

func TestScanCommandFlags(t *testing.T) {
	cmd, _, err := rootCmd.Find([]string{"scan"})
	if err != nil {
		t.Fatalf("scan command not found: %v", err)
	}
	tests := []struct{ name, want string }{
		{"above", "50"},
		{"layer", "all"},
		{"format", "terminal"},
		{"config", ".distil.yml"},
		{"no-git", "false"},
		{"verbose", "false"},
		{"quiet", "false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := cmd.Flags().Lookup(tt.name)
			if f == nil {
				t.Fatalf("flag %q not found", tt.name)
			}
			if f.DefValue != tt.want {
				t.Errorf("default = %q, want %q", f.DefValue, tt.want)
			}
		})
	}
}

func TestScanDefaultPath(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "T.java", "package p;\npublic class T{private void m(){}}\n")
	oldWd, _ := os.Getwd()
	os.Chdir(tmpDir)
	defer os.Chdir(oldWd)

	resetScanFlags()
	rootCmd.SetArgs([]string{"scan", "--no-git"})
	// Default path should scan current directory and find the unused private method
	if err := rootCmd.Execute(); err == nil {
		t.Fatal("expected findings for unused private method in default path scan")
	} else if _, ok := err.(*findingsError); !ok {
		t.Fatalf("expected findingsError, got %T", err)
	}
}

func TestScanAboveFilter(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "T.java", "package p;\npublic class T{private void m(){}}\n")

	resetScanFlags()
	rootCmd.SetArgs([]string{"scan", tmpDir, "--above", "100", "--no-git"})
	if err := rootCmd.Execute(); err == nil {
		t.Fatal("expected findings")
	} else if _, ok := err.(*findingsError); !ok {
		t.Fatalf("expected findingsError, got %T", err)
	}

	resetScanFlags()
	rootCmd.SetArgs([]string{"scan", tmpDir, "--above", "101", "--no-git"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestScanLayerFilter(t *testing.T) {
	tmpDir := t.TempDir()
	writeFile(t, tmpDir, "T.java", "package p;\npublic class T{private void m(){}}\n")

	resetScanFlags()
	rootCmd.SetArgs([]string{"scan", tmpDir, "--layer", "L3", "--no-git"})
	if err := rootCmd.Execute(); err == nil {
		t.Fatal("expected findings")
	}

	resetScanFlags()
	rootCmd.SetArgs([]string{"scan", tmpDir, "--layer", "L5", "--no-git"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func resetScanFlags() {
	aboveFlag, layerFlag, formatFlag, configFlag, noGitFlag, verboseFlag, quietFlag = 50, "all", "terminal", ".distil.yml", false, false, false
	scanCmd.Flags().VisitAll(func(f *pflag.Flag) { f.Changed = false })
}

func resetInitFlags() {
	initCmd.Flags().VisitAll(func(f *pflag.Flag) { f.Changed = false })
}

func TestInitCommand(t *testing.T) {
	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	resetInitFlags()
	rootCmd.SetArgs([]string{"init"})
	err := rootCmd.Execute()
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	data, err := os.ReadFile(".distil.yml")
	if err != nil {
		t.Fatalf("expected .distil.yml to be created: %v", err)
	}
	if !strings.Contains(string(data), "version: 1") {
		t.Errorf("expected version: 1 in template")
	}

	// Running init again should fail (file exists)
	resetInitFlags()
	rootCmd.SetArgs([]string{"init"})
	err = rootCmd.Execute()
	if err == nil {
		t.Errorf("expected error when .distil.yml already exists")
	}
}

func TestInitCommandForceFails(t *testing.T) {
	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	defer os.Chdir(origDir)

	// REQ-CLI-008: init --force must fail (flag removed; no overwrite when .distil.yml exists)
	resetInitFlags()
	rootCmd.SetArgs([]string{"init", "--force"})
	if err := rootCmd.Execute(); err == nil {
		t.Errorf("expected error for unknown flag --force")
	}
}
