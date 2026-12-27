package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type inspectTreeArgs struct {
	Path               string `json:"path" jsonschema:"Exact absolute checkout.path from create_worktree or list_workspace"`
	RequireMergedInto  string `json:"require_merged_into,omitempty" jsonschema:"Require integration into this local branch. Otherwise report the primary checkout branch for information only."`
	CloseIdleTerminals bool   `json:"close_idle_terminals,omitempty" jsonschema:"Preview removal with idle shells closed. Inspection never closes them."`
	DeleteMergedBranch bool   `json:"delete_merged_branch,omitempty" jsonschema:"Preview deletion of the local branch as well. Requires ancestry and an explicit merge target."`
}

type removeTreeArgs struct {
	Path               string   `json:"path" jsonschema:"Exact absolute path from inspect_worktree"`
	ExpectedHead       string   `json:"expected_head" jsonschema:"Full head commit ID returned by inspect_worktree"`
	RequireMergedInto  string   `json:"require_merged_into,omitempty" jsonschema:"Require ancestry or matching changes on this local branch"`
	CloseIdleTerminals bool     `json:"close_idle_terminals,omitempty" jsonschema:"Close idle shells in this worktree on success. Defaults to false."`
	ExpectedTerminals  []string `json:"expected_terminals,omitempty" jsonschema:"Pass terminals from inspection to block removal if the set changes."`
	DeleteMergedBranch bool     `json:"delete_merged_branch,omitempty" jsonschema:"Also delete the local branch. Requires explicit require_merged_into and verified Git ancestry. Defaults to false."`
}

type treeInspection struct {
	Path             string   `json:"path"`
	Branch           string   `json:"branch"`
	Head             string   `json:"head"`
	MergeTarget      string   `json:"merge_target,omitempty"`
	MergedInto       string   `json:"merged_into,omitempty"`
	MergeStatus      string   `json:"merge_status" jsonschema:"ancestor, content_match (possible squash), unmerged or unknown"`
	ModifiedFiles    int      `json:"modified_files"`
	UntrackedFiles   int      `json:"untracked_files"`
	IgnoredFiles     int      `json:"ignored_files"`
	RunningAgents    int      `json:"running_agents"`
	Terminals        []string `json:"terminals"`
	BusyTerminals    []string `json:"busy_terminals"`
	SafeToRemove     bool     `json:"safe_to_remove"`
	Blockers         []string `json:"blockers"`
	repo, targetHead string
}

func (i *treeInspection) block(code string) {
	if !slices.Contains(i.Blockers, code) {
		i.Blockers = append(i.Blockers, code)
	}
	i.SafeToRemove = false
}

func inspectCheckout(base string, a inspectTreeArgs) (treeInspection, error) {
	path := a.Path
	i := treeInspection{Path: path, MergeStatus: "unknown", Terminals: []string{}, BusyTerminals: []string{}, Blockers: []string{}, SafeToRemove: true}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return i, errors.New("use the absolute checkout.path returned by create_worktree")
	}
	c, err := checkout(path)
	if err != nil {
		return i, err
	}
	if c.Path != path || !c.managedTree(base) {
		return i, errors.New("expected the root of a Kowloon worktree on its original branch")
	}
	if ref, err := git(path, "symbolic-ref", "--quiet", "HEAD"); err != nil || ref != "refs/heads/"+c.Branch {
		return i, errors.New("worktree must be on its original branch")
	}
	i.repo, i.Branch = c.Repo, c.Branch
	i.Head, err = git(path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		i.Head = ""
		i.block("missing_head")
	}
	lock, err := git(path, "rev-parse", "--git-path", "locked")
	if err != nil {
		return i, err
	}
	if _, err := os.Lstat(lock); err == nil {
		i.block("locked")
	} else if !os.IsNotExist(err) {
		return i, err
	}
	// Avoid refreshing the index on a read-only inspection. Count files, not
	// directories, and use NUL separators so unusual names stay intact.
	status, err := git(path, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored", "--ignore-submodules=none")
	if err != nil {
		return i, err
	}
	for status != "" {
		var record string
		record, status, _ = strings.Cut(status, "\x00")
		if len(record) < 3 {
			return i, errors.New("unexpected Git status record")
		}
		switch record[:2] {
		case "!!":
			i.IgnoredFiles++
			i.block("ignored_files")
		case "??":
			i.UntrackedFiles++
			i.block("untracked_files")
		default:
			i.ModifiedFiles++
			i.block("modified_files")
			if strings.ContainsAny(record[:2], "RC") {
				_, status, _ = strings.Cut(status, "\x00")
			}
		}
	}
	i.MergeTarget = a.RequireMergedInto
	if i.MergeTarget == "" {
		ref, _ := git(c.Repo, "symbolic-ref", "--quiet", "HEAD")
		i.MergeTarget = strings.TrimPrefix(ref, "refs/heads/")
	}
	if i.MergeTarget != "" && i.MergeTarget != i.Branch && i.Head != "" {
		ref := "refs/heads/" + i.MergeTarget
		if _, err := git(path, "check-ref-format", ref); err == nil {
			i.targetHead, _ = git(path, "show-ref", "--hash", "--verify", ref)
		}
		if i.targetHead != "" {
			i.MergeStatus = mergeStatus(path, i.Head, i.targetHead)
			if i.MergeStatus == "ancestor" || i.MergeStatus == "content_match" {
				i.MergedInto = i.MergeTarget
			}
		}
	}
	if a.RequireMergedInto != "" && i.MergedInto == "" {
		if i.MergeStatus == "unknown" {
			i.block("merge_unverified")
		} else {
			i.block("not_merged")
		}
	}
	if a.DeleteMergedBranch && (a.RequireMergedInto == "" || i.MergeStatus != "ancestor") {
		i.block("branch_deletion_requires_ancestry")
	}
	return i, nil
}

// A squash loses ancestry. Recognize equivalent content conservatively: every
// path changed since the common base must still match, including deletions,
// modes and both sides of renames. A content match never authorizes ref deletion.
func mergeStatus(path, head, target string) string {
	base, err := git(path, "merge-base", "--all", head, target)
	if err != nil || strings.Contains(base, "\n") {
		return "unknown"
	}
	if base == head {
		return "ancestor"
	}
	diff := func(other string) (string, error) {
		return git(path, "diff", "--no-ext-diff", "--no-renames", "--ignore-submodules=none", "--name-only", "-z", head, other, "--")
	}
	changes, err := diff(base)
	if err != nil || changes == "" {
		return "unknown"
	}
	different, err := diff(target)
	if err != nil {
		return "unknown"
	}
	paths := map[string]bool{}
	for name := range strings.SplitSeq(strings.TrimSuffix(changes, "\x00"), "\x00") {
		paths[name] = true
	}
	for name := range strings.SplitSeq(different, "\x00") {
		if paths[name] {
			return "unmerged"
		}
	}
	return "content_match"
}

// Compare both refs in one transaction. If either moved since inspection,
// preserve the branch even though Git has already removed the checkout.
func (i treeInspection) deleteBranch() error {
	list, err := git(i.repo, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	if strings.Contains(list, "\x00branch refs/heads/"+i.Branch+"\x00") {
		return errors.New("branch is checked out elsewhere")
	}
	transaction := fmt.Sprintf("verify refs/heads/%s %s\ndelete refs/heads/%s %s\n", i.MergedInto, i.targetHead, i.Branch, i.Head)
	_, err = command(i.repo, strings.NewReader(transaction), "git", "update-ref", "--no-deref", "--stdin")
	return err
}

func inTree(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func (i treeInspection) containsPendingPane(pane savedPane) bool {
	return inTree(i.Path, pane.CWD) || inTree(i.Path, pane.AgentCWD)
}

// Query tmux directly. A normal workspace refresh can move focus, resize the
// sidebar and save the session, none of which belongs in an inspection.
func (w *workspace) inspectTerminalsLocked(i *treeInspection, closeIdle bool) error {
	if slices.ContainsFunc(w.pending, i.containsPendingPane) {
		i.block("pending_terminal")
	}
	if len(w.terms) == 0 {
		return nil
	}
	panes, err := w.p.tm("list-panes", "-a", "-F", "#{pane_id}\t#{pane_dead}\t#{pane_pid}\t#{pane_current_command}\t#{pane_current_path}")
	if err != nil {
		return err
	}
	// pane_current_command alone misses background jobs and nested shells.
	processes, err := command("", nil, "ps", "-A", "-o", "pid=,ppid=,stat=")
	if err != nil {
		return err
	}
	sleeping, children := map[string]bool{}, map[string]bool{}
	for line := range strings.SplitSeq(processes, "\n") {
		if f := strings.Fields(line); len(f) == 3 {
			sleeping[f[0]] = strings.HasPrefix(f[2], "S") && strings.Contains(f[2], "+")
			// Some shells only reap completed jobs on the next prompt.
			if !strings.HasPrefix(f[2], "Z") {
				children[f[1]] = true
			}
		}
	}
	for line := range strings.SplitSeq(panes, "\n") {
		f := strings.SplitN(line, "\t", 5)
		if len(f) != 5 {
			return errors.New("could not inspect tmux pane paths")
		}
		id, pid, prog, cwd := f[0], f[2], f[3], f[4]
		t := w.terms[id]
		if t == nil || f[1] == "1" {
			continue
		}
		if cwd == "" {
			cwd = t.term.CWD
		}
		agentInTree := t.agent != nil && inTree(i.Path, t.agent.cwd)
		if !agentInTree && !inTree(i.Path, cwd) {
			continue
		}
		i.Terminals = append(i.Terminals, id)
		switch {
		case t.agent != nil || t.claudePane || t.term.hasAgent() || prog == "codex" || prog == "claude":
			i.RunningAgents++
			i.BusyTerminals = append(i.BusyTerminals, id)
			i.block("running_agents")
		case !isShell(prog) || t.term.State != "shell" || !sleeping[pid] || children[pid]:
			i.BusyTerminals = append(i.BusyTerminals, id)
			i.block("busy_terminals")
		case !closeIdle:
			i.block("open_terminals")
		}
	}
	slices.Sort(i.Terminals)
	slices.Sort(i.BusyTerminals)
	return nil
}

func (w *workspace) inspectTree(a inspectTreeArgs) (treeInspection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.inspectTreeLocked(a)
}

func (w *workspace) inspectTreeLocked(a inspectTreeArgs) (treeInspection, error) {
	i, err := inspectCheckout(w.p.data, a)
	if err != nil {
		return i, err
	}
	err = w.inspectTerminalsLocked(&i, a.CloseIdleTerminals)
	return i, err
}

type removeTreeResult struct {
	Removed       bool     `json:"removed"`
	BranchDeleted bool     `json:"branch_deleted"`
	Blockers      []string `json:"blockers"`
	Terminals     []string `json:"terminals"`
	BusyTerminals []string `json:"busy_terminals"`
}

func (w *workspace) removeTree(a removeTreeArgs) (removeTreeResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	i, err := w.inspectTreeLocked(inspectTreeArgs{
		Path: a.Path, RequireMergedInto: a.RequireMergedInto,
		CloseIdleTerminals: a.CloseIdleTerminals, DeleteMergedBranch: a.DeleteMergedBranch,
	})
	if err != nil {
		return removeTreeResult{}, err
	}
	if a.ExpectedHead == "" || i.Head != a.ExpectedHead {
		i.block("head_changed")
	}
	slices.Sort(a.ExpectedTerminals)
	if a.ExpectedTerminals != nil && !slices.Equal(i.Terminals, a.ExpectedTerminals) {
		i.block("terminals_changed")
	}
	out := removeTreeResult{Blockers: i.Blockers, Terminals: i.Terminals, BusyTerminals: i.BusyTerminals}
	if !i.SafeToRemove {
		return out, nil
	}
	out.Removed, err = w.removeCheckoutLocked(i, false)
	if err != nil {
		return out, err
	}
	if a.DeleteMergedBranch {
		if err := i.deleteBranch(); err != nil {
			return out, fmt.Errorf("worktree removed but branch deletion failed: %w", err)
		}
		out.BranchDeleted = true
	}
	return out, nil
}

// Only the sidebar can authorize force removal. If the target or the risks
// change, show the updated confirmation before removing anything.
func (w *workspace) removeTreeFromUI(shown treeInspection) (treeInspection, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	i, err := w.inspectTreeLocked(inspectTreeArgs{Path: shown.Path, CloseIdleTerminals: true})
	if err != nil {
		return i, false, err
	}
	if i.repo != shown.repo || i.Branch != shown.Branch || i.Head != shown.Head ||
		!slices.Equal(i.Terminals, shown.Terminals) || !slices.Equal(i.BusyTerminals, shown.BusyTerminals) ||
		!slices.Equal(i.Blockers, shown.Blockers) {
		return i, false, nil
	}
	removed, err := w.removeCheckoutLocked(i, !i.SafeToRemove)
	return i, removed, err
}

func (w *workspace) removeCheckoutLocked(i treeInspection, force bool) (bool, error) {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
		// Git requires a second --force to override an explicit lock.
		if slices.Contains(i.Blockers, "locked") {
			args = append(args, "--force")
		}
	}
	if _, err := git(i.repo, append(args, "--", i.Path)...); err != nil {
		return false, err
	}
	if force {
		w.pending = slices.DeleteFunc(w.pending, i.containsPendingPane)
	}
	for dir := range w.cache {
		if inTree(i.Path, dir) {
			delete(w.cache, dir)
		}
	}
	delete(w.repoRanks, "tree:"+i.Path)
	var cleanupErr error
	for _, id := range i.Terminals {
		if err := w.closeTermLocked(id); err != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("closing terminal %s: %w", id, err))
		}
	}
	if err := errors.Join(cleanupErr, w.saveLocked()); err != nil {
		return true, fmt.Errorf("worktree removed but cleanup failed: %w", err)
	}
	return true, nil
}
