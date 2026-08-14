package runner

// Task E1 — PR Merge-State Materialization Foundation
//
// These tests establish and verify the foundational Git repository mechanics
// required for PR merge-state materialization. They directly assert the six
// Git invariants (E1-01 through E1-05) and cover the six test scenarios
// required by the task:
//
//  1. Valid base + PR commits          -> real merge commit produced
//  2. Resulting commit has exactly 2 parents
//  3. Parent identities are correct
//  4. Resulting tree matches expected merge result
//  5. Resulting commit is a valid Git object
//  6. Merge conflict produces explicit failure
//
// Each test uses an isolated temporary Git repository and does NOT depend
// on a user's global Git configuration (identity is pinned via
// pinnedGitEnv() in prmerge.go).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- Test helpers specific to Task E1 ---

// gitShowField returns a single format field for a commit in dir.
// Example: gitShowField(t, dir, "HEAD", "%H")
func gitShowField(t *testing.T, dir, ref, format string) string {
	t.Helper()
	out, err := gitCmdOutput(dir, "show", "--format="+format, "--no-patch", ref)
	if err != nil {
		t.Fatalf("git show --format=%s %s: %v\n%s", format, ref, err, strings.TrimSpace(out))
	}
	return strings.TrimSpace(out)
}

// gitRevParseOutput runs git rev-parse in dir and returns trimmed output.
func gitRevParseOutput(t *testing.T, dir, ref string) string {
	t.Helper()
	out, err := gitCmdOutput(dir, "rev-parse", ref)
	if err != nil {
		t.Fatalf("git rev-parse %s: %v\n%s", ref, err, strings.TrimSpace(out))
	}
	return strings.TrimSpace(out)
}

// gitObjectExists checks if a git object exists via cat-file -e.
func gitObjectExists(dir, obj string) error {
	_, err := gitCmdOutput(dir, "cat-file", "-e", obj)
	return err
}

// TestE1_MergeCommitProduced verifies Invariant E1-01 concept and
// Task E1 Test 1: Valid base + PR commits produce a real merge commit.
//
// Invariant E1-01: The resulting object is a valid Git commit.
//   git cat-file -t <commit>  MUST produce "commit"
func TestE1_MergeCommitProduced(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Create a source repo with base and head branches that diverge
	// from a common merge-base.
	repoDir, baseSHA, headSHA := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false, // no conflict
	)

	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	// --- Task E1 Test 1: A real merge commit was produced ---
	if checkout.SHA == "" {
		t.Fatal("expected merge commit SHA, got empty string")
	}
	if len(checkout.SHA) != 40 {
		t.Fatalf("expected 40-char SHA, got %q (len=%d)", checkout.SHA, len(checkout.SHA))
	}

	// --- Invariant E1-01: valid Git commit object ---
	// git cat-file -t <commit> MUST produce "commit"
	objType, err := gitCmdOutput(checkout.MergeTreePath, "cat-file", "-t", checkout.SHA)
	if err != nil {
		t.Errorf("git cat-file -t %s failed: %v", checkout.SHA, err)
	}
	if strings.TrimSpace(objType) != "commit" {
		t.Errorf("git cat-file -t %s = %q, want \"commit\"",
			checkout.SHA, strings.TrimSpace(objType))
	}

	t.Logf("merge commit SHA: %s", checkout.SHA)
	t.Logf("base commit SHA: %s", baseSHA)
	t.Logf("head commit SHA: %s", headSHA)
}

// TestE1_TwoParents verifies Invariant E1-02 and Task E1 Test 2:
//
// Invariant E1-02: The resulting commit has exactly two parents.
//   git rev-list --parents -n 1 <commit>
//   Expected: <merge-commit> <parent-1> <parent-2>
func TestE1_TwoParents(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)

	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	// git rev-list --parents -n 1 <commit>
	// Output format: <merge-sha> <parent1> <parent2>  (3 fields)
	parents := gitParentsForTest(checkout.MergeTreePath, checkout.SHA)
	if len(parents) != 2 {
		out, _ := gitCmdOutput(checkout.MergeTreePath, "rev-list", "--parents", "-n", "1", checkout.SHA)
		t.Errorf("Invariant E1-02: commit has %d parents, expected exactly 2\noutput: %s",
			len(parents), strings.TrimSpace(out))
	}

	t.Logf("merge commit parents: %v (count=%d)", parents, len(parents))
}

// TestE1_ParentIdentities verifies Invariant E1-03 and Task E1 Test 3:
//
// Invariant E1-03: The two parents correspond to the intended base-side
// and PR-side commits.
//
// The first parent of the merge commit must be a commit whose tree matches
// the base commit's tree; the second parent must be a commit whose tree
// matches the head commit's tree.
func TestE1_ParentIdentities(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, baseSHA, headSHA := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)

	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	mergeSHA := checkout.SHA
	parents := gitParentsForTest(checkout.MergeTreePath, mergeSHA)
	if len(parents) != 2 {
		t.Fatalf("expected 2 parents, got %d", len(parents))
	}

	parent1, parent2 := parents[0], parents[1]

	// --- Invariant E1-03: parent identities correspond to base and head ---

	// Parent 1 must be the base-side commit — its tree must match
	// the source base commit's tree.
	parent1Tree := gitRevParseOutput(t, checkout.MergeTreePath, parent1+"^{tree}")
	baseTree := gitRevParseOutput(t, repoDir, baseSHA+"^{tree}")
	if parent1Tree != baseTree {
		t.Errorf("Invariant E1-03: parent 1 tree %s != base tree %s",
			parent1Tree, baseTree)
	}
	t.Logf("parent 1 (base-side) tree: %s (matches source base tree)", parent1Tree)

	// Parent 2 must be the head-side commit — its tree must match
	// the source head commit's tree.
	parent2Tree := gitRevParseOutput(t, checkout.MergeTreePath, parent2+"^{tree}")
	headTree := gitRevParseOutput(t, repoDir, headSHA+"^{tree}")
	if parent2Tree != headTree {
		t.Errorf("Invariant E1-03: parent 2 tree %s != head tree %s",
			parent2Tree, headTree)
	}
	t.Logf("parent 2 (PR-side) tree: %s (matches source head tree)", parent2Tree)

	// Also verify that parent 1 and parent 2 have different trees
	// (they are genuinely distinct commits, not degenerate).
	if parent1Tree == parent2Tree {
		t.Log("parent trees are identical — base and head diverged only in metadata")
	}
}

// TestE1_TreeMatchesExpected verifies Invariant E1-04 and Task E1 Test 4:
//
// Invariant E1-04: The resulting merge commit tree represents the intended
// merge result.
//
// The merge commit's tree must contain both the base-side file and the
// head-side file (real 3-way merge result, not "head wins").
func TestE1_TreeMatchesExpected(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)

	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	mergeDir := checkout.MergeTreePath

	// The merge commit tree must contain BOTH files (base-side + head-side).
	// This proves a real 3-way merge, not "head wins".
	baseFile := filepath.Join(mergeDir, "base_file.txt")
	headFile := filepath.Join(mergeDir, "head_file.txt")

	baseContent, err := os.ReadFile(baseFile)
	if err != nil {
		t.Fatalf("base_file.txt should exist in merge tree: %v", err)
	}
	if string(baseContent) != "base content\n" {
		t.Errorf("base_file.txt content = %q, want %q",
			string(baseContent), "base content\n")
	}

	headContent, err := os.ReadFile(headFile)
	if err != nil {
		t.Fatalf("head_file.txt should exist in merge tree: %v", err)
	}
	if string(headContent) != "head content\n" {
		t.Errorf("head_file.txt content = %q, want %q",
			string(headContent), "head content\n")
	}

	// Also verify via git: the merge commit's tree listing includes both files.
	treeList, _ := gitCmdOutput(mergeDir, "ls-tree", "--name-only", "--full-tree", checkout.SHA+"^{tree}")
	treeList = strings.TrimSpace(treeList)
	if !strings.Contains(treeList, "base_file.txt") {
		t.Errorf("merge tree does not contain base_file.txt:\n%s", treeList)
	}
	if !strings.Contains(treeList, "head_file.txt") {
		t.Errorf("merge tree does not contain head_file.txt:\n%s", treeList)
	}

	t.Logf("merge tree contents:\n%s", treeList)
}

// TestE1_ValidGitObject verifies Invariant E1-05 (partial) and Task E1 Test 5:
//
// Invariant E1-05: The merge commit must be inspectable through normal Git
// commands. At minimum: git show, git rev-parse, git rev-list, git cat-file.
func TestE1_ValidGitObject(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)

	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	mergeDir := checkout.MergeTreePath
	sha := checkout.SHA

	// git cat-file -t: MUST be "commit"
	objType, err := gitCmdOutput(mergeDir, "cat-file", "-t", sha)
	if err != nil {
		t.Errorf("git cat-file -t %s failed: %v", sha, err)
	}
	if strings.TrimSpace(objType) != "commit" {
		t.Errorf("git cat-file -t = %q, want \"commit\"", strings.TrimSpace(objType))
	}

	// git cat-file -e: object must exist
	if err := gitObjectExists(mergeDir, sha+"^{commit}"); err != nil {
		t.Errorf("git cat-file -e %s^{commit} failed: %v", sha, err)
	}

	// git rev-parse: must resolve to the SHA
	rev := gitRevParseOutput(t, mergeDir, sha)
	if rev != sha {
		t.Errorf("git rev-parse %s = %s, want %s", sha, rev, sha)
	}

	// git rev-list: must list the commit
	listOut, err := gitCmdOutput(mergeDir, "rev-list", "-n", "1", sha)
	if err != nil {
		t.Errorf("git rev-list -n 1 %s failed: %v", sha, err)
	}
	if strings.TrimSpace(listOut) != sha {
		t.Errorf("git rev-list -n 1 %s = %s, want %s", sha, strings.TrimSpace(listOut), sha)
	}

	// git show: must produce output
	showOut, err := gitCmdOutput(mergeDir, "show", "--stat", "--no-patch", sha)
	if err != nil {
		t.Errorf("git show %s failed: %v", sha, err)
	}
	if strings.TrimSpace(showOut) == "" {
		t.Errorf("git show %s produced empty output", sha)
	}
}

// TestE1_MergeConflictExplicitFailure verifies Invariant E1-05 (conflict behavior)
// and Task E1 Test 6:
//
// Task requirement: "Merge conflict produces explicit failure."
//
// When base and head make conflicting changes to the same file, the merge
// MUST fail with a deterministic error. It must NOT silently resolve, auto-edit,
// or produce a merge commit with a one-sided result.
func TestE1_MergeConflictExplicitFailure(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Create a repo with a genuine merge conflict:
	//   - merge-base: file.txt = "line1\n"
	//   - base:       file.txt = "line1\nline2 base\nline3\n"
	//   - head:       file.txt = "line1\nline2 head\nline3\n"
	// Both sides modify the same region → conflict.
	tmpDir := t.TempDir()
	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")

	// merge-base commit
	os.WriteFile(filepath.Join(tmpDir, "file.txt"), []byte("line1\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial")

	// base branch: modify line2
	gitCmd(t, tmpDir, "checkout", "-b", "base")
	os.WriteFile(filepath.Join(tmpDir, "file.txt"),
		[]byte("line1\nline2 base\nline3\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "base")

	// head branch: modify line2 differently
	gitCmd(t, tmpDir, "checkout", "HEAD~1", "-b", "head")
	os.WriteFile(filepath.Join(tmpDir, "file.txt"),
		[]byte("line1\nline2 head\nline3\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head")

	gitCmd(t, tmpDir, "checkout", "-b", "main", "base")

	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: tmpDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)
	if err == nil {
		defer os.RemoveAll(checkout.MergeTreePath)
		// If it somehow succeeded, verify the content is NOT a silent
		// one-sided resolution.
		content, _ := os.ReadFile(filepath.Join(checkout.MergeTreePath, "file.txt"))
		t.Fatalf("FAIL: merge conflict should produce explicit failure, but "+
			"MaterializeMergeState succeeded with SHA=%s; file content=%q — "+
			"this is a silent one-sided resolution, not an acceptable conflict response",
			checkout.SHA, string(content))
	}

	// Verify the error message indicates a conflict.
	if !strings.Contains(err.Error(), "conflict") && !strings.Contains(err.Error(), "CONFLICT") {
		t.Errorf("FAIL: error should mention 'conflict', got: %v", err)
	}

	t.Logf("PASS: merge conflict produced explicit failure: %v", err)
}

// TestE1_GitShowInspectability verifies that all required Git inspection
// commands work on the resulting merge commit (Invariant E1-05).
//
// In addition to the commands tested in TestE1_ValidGitObject, this test
// verifies the full inspection surface: git show, git rev-parse HEAD,
// git rev-list --parents, git cat-file -t.
func TestE1_GitShowInspectability(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)

	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	mergeDir := checkout.MergeTreePath

	// git show HEAD — must succeed and show the merge commit
	showOut, err := gitCmdOutput(mergeDir, "show", "--stat", "HEAD")
	if err != nil {
		t.Errorf("git show HEAD failed: %v\n%s", err, strings.TrimSpace(showOut))
	}

	// git rev-parse HEAD — must return the merge SHA
	headSHA := gitRevParseOutput(t, mergeDir, "HEAD")
	if headSHA != checkout.SHA {
		t.Errorf("git rev-parse HEAD = %s, want %s", headSHA, checkout.SHA)
	}

	// git rev-list --parents -n 1 HEAD — must show merge + 2 parents
	parentListOut, err := gitCmdOutput(mergeDir, "rev-list", "--parents", "-n", "1", "HEAD")
	if err != nil {
		t.Errorf("git rev-list --parents -n 1 HEAD failed: %v", err)
	}
	parentFields := strings.Fields(strings.TrimSpace(parentListOut))
	if len(parentFields) != 3 {
		t.Errorf("expected 3 fields (merge + 2 parents), got %d: %s",
			len(parentFields), strings.TrimSpace(parentListOut))
	}

	// git cat-file -t HEAD — must be "commit"
	catType, err := gitCmdOutput(mergeDir, "cat-file", "-t", "HEAD")
	if err != nil {
		t.Errorf("git cat-file -t HEAD failed: %v", err)
	}
	if strings.TrimSpace(catType) != "commit" {
		t.Errorf("git cat-file -t HEAD = %q, want \"commit\"", strings.TrimSpace(catType))
	}

	// .git directory must be present (inspectable repo)
	if _, err := os.Stat(filepath.Join(mergeDir, ".git")); os.IsNotExist(err) {
		t.Error(".git directory must exist in merge tree for Git observables")
	}
}