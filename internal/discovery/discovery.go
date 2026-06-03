package discovery

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// FindJavaFiles finds all .java files under root using filesystem walk.
// It is the legacy single-argument signature preserved for compatibility.
// Internally it delegates to FindJavaFilesWithGit with useGit=false.
func FindJavaFiles(root string) ([]string, error) {
	return FindJavaFilesWithGit(root, false)
}

// FindJavaFilesWithGit finds all .java files under root.
//
// If useGit is true and root is inside a git worktree, it uses
// git ls-files to discover only git-tracked .java files.
// If git discovery succeeds (even with zero results), those results are
// authoritative, so untracked files are excluded.
// If useGit is false, or root is not a git worktree, or git discovery
// fails (command error), it falls back to recursive filesystem walk.
func FindJavaFilesWithGit(root string, useGit bool) ([]string, error) {
	if useGit && isGitWorktree(root) {
		files, err := findJavaFilesGit(root)
		if err == nil {
			return files, nil
		}
		// Git discovery failed; fall through to walk.
	}
	return findJavaFilesWalk(root)
}

// isGitWorktree returns true if dir is inside a git worktree.
func isGitWorktree(dir string) bool {
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	cmd.Dir = dir
	return cmd.Run() == nil
}

// findJavaFilesGit discovers Java files via git ls-files.
//
// It resolves the git top-level directory, runs git ls-files there to
// list all tracked .java files, and filters results to those under
// the target root. This is robust for scan targets that are
// subdirectories inside a larger git repo.
//
// Output paths are absolute.
func findJavaFilesGit(root string) ([]string, error) {
	// Resolve git top-level for reliable path construction.
	topCmd := exec.Command("git", "rev-parse", "--show-toplevel")
	topCmd.Dir = root
	topOut, err := topCmd.Output()
	if err != nil {
		return nil, err
	}
	gitRoot := strings.TrimSpace(string(topOut))

	// List all tracked .java files from the git root.
	cmd := exec.Command("git", "ls-files", "--", "*.java")
	cmd.Dir = gitRoot
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	// Normalize target root for prefix comparison.
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}

	var files []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if isExcludedInfraPath(line) {
			continue
		}

		// ls-files output is relative to git root.
		absPath := filepath.Join(gitRoot, line)
		// Keep only files under target root (avoids picking up
		// sibling directories when root is a subdirectory).
		if strings.HasPrefix(absPath, absRoot) &&
			(len(absPath) == len(absRoot) || absPath[len(absRoot)] == filepath.Separator) {
			files = append(files, absPath)
		}
	}

	return files, nil
}

func isExcludedInfraPath(path string) bool {
	parts := strings.FieldsFunc(filepath.Clean(path), func(r rune) bool {
		return r == '/' || r == filepath.Separator
	})
	for i, part := range parts {
		if part == "vendor" || part == "node_modules" || part == ".git" || part == ".mvn" || part == ".gradle" {
			return true
		}
		if part == "wrapper" && i > 0 && parts[i-1] == "gradle" {
			return true
		}
	}
	return false
}

// findJavaFilesWalk is the recursive filesystem walk fallback.
// It skips vendor/, node_modules/, .git/, .mvn/, .gradle/,
// and gradle/wrapper/ (build-wrapper/infrastructure directories).
func findJavaFilesWalk(root string) ([]string, error) {
	var files []string
	rootParent := filepath.Dir(filepath.Clean(root))

	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if info.IsDir() {
			relPath, err := filepath.Rel(rootParent, path)
			if err != nil {
				return err
			}
			if isExcludedInfraPath(relPath) {
				return filepath.SkipDir
			}
			return nil
		}

		if strings.HasSuffix(path, ".java") {
			files = append(files, path)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	return files, nil
}
