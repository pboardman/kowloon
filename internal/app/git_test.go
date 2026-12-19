package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeForRemoval(t *testing.T) {
	base, repo := t.TempDir(), t.TempDir()
	run := func(dir string, args ...string) {
		t.Helper()
		if _, err := git(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(repo, "init", "-b", "main")
	run(repo, "-c", "user.name=Test", "-c", "user.email=test@localhost", "commit", "--allow-empty", "-m", "initial")
	tree, err := createTree(base, repo, "topic/test")
	if err != nil {
		t.Fatal(err)
	}
	checkBlocked := func(path, reason string) {
		t.Helper()
		if _, err := treeForRemoval(base, path); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("expected %q for %q, got %v", reason, path, err)
		}
	}
	foreign := filepath.Join(base, "elsewhere")
	run(repo, "worktree", "add", "-b", "outside", foreign)
	checkBlocked(foreign, "Kowloon worktree")
	checkBlocked(repo, "Kowloon worktree")
	checkBlocked("topic/test", "absolute")
	sub := filepath.Join(tree.Path, "subdir")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	checkBlocked(sub, "root")
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(tree.Path, alias); err != nil {
		t.Fatal(err)
	}
	checkBlocked(alias, "root")
	run(tree.Path, "switch", "--detach")
	checkBlocked(tree.Path, "branch")
	run(tree.Path, "switch", tree.Branch)
	if c, err := treeForRemoval(base, tree.Path); err != nil || c != tree {
		t.Fatal(c, err)
	}

	file := filepath.Join(sub, ".env")
	if err := os.WriteFile(file, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	run(repo, "config", "status.showUntrackedFiles", "no")
	checkBlocked(tree.Path, "untracked")
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte(".env\n"), 0600); err != nil {
		t.Fatal(err)
	}
	checkBlocked(tree.Path, "ignored")
	run(tree.Path, "add", "-f", file)
	checkBlocked(tree.Path, "changes")
}
