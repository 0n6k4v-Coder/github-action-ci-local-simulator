package runner

// Task E2 — PR Merge-State Identity Resolution Correction
//
// These tests verify that when required PR merge-state inputs cannot be
// resolved, the implementation MUST fail explicitly rather than silently
// substituting workspace HEAD, another commit, or a fallback merge-base.
//
// Required behavior:
//   Case 1: missing base ref   → explicit error (not HEAD fallback)
//   Case 2: missing head ref   → explicit error (not HEAD fallback)
//   Case 3: merge-base failure → explicit error (not baseSHA fallback)
//
// E1 preservation invariants (verified by Tests 4-6):
//   - Valid base + head + merge-base still produces a successful merge
//   - Successful path still produces exactly 2 parents
//   - Successful path still preserves HEAD == SHA / detached identity
//
// Each test uses an isolated temporary Git repository and does NOT depend
// on a user's global Git configuration (identity is pinned via
// pinnedGitEnv() in prmerge.go).

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// --- Task E2 Test 1: Missing base ref → explicit error ---
//
// E2 Case 1: When the base ref cannot be resolved, the implementation
// MUST return an explicit error. It MUST NOT silently fall back to HEAD
// or any other commit as the base-sided parent.
func TestE2_MissingBaseRefExplicitError(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Create a valid 3-way merge test repo (has base + head branches).
	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)
	defer os.RemoveAll(repoDir)

	// BaseRef points to a non-existent branch; only HEAD ("base") exists.
	// The previous code would silently fall back to HEAD — forbidden.
	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "nonexistent-base-branch",
		HeadRef:       "head",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)

	// MUST error — no silent fallback to HEAD as base.
	if err == nil {
		if checkout.MergeTreePath != "" {
			os.RemoveAll(checkout.MergeTreePath)
		}
		t.Fatal("FAIL: missing base ref should produce explicit error, but MaterializeMergeState succeeded — silent HEAD fallback detected")
	}

	// Verify the error mentions the base ref specifically.
	if !strings.Contains(err.Error(), "base ref") {
		t.Errorf("FAIL: error should mention 'base ref', got: %v", err)
	}

	t.Logf("PASS: missing base ref produced explicit error: %v", err)
}

// --- Task E2 Test 2: Missing head ref → explicit error ---
//
// E2 Case 2: When the head ref cannot be resolved, the implementation
// MUST return an explicit error. It MUST NOT silently fall back to HEAD
// or any other commit as the PR-side parent.
func TestE2_MissingHeadRefExplicitError(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Create a valid 3-way merge test repo (has base + head branches).
	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)
	defer os.RemoveAll(repoDir)

	// HeadRef points to a non-existent branch; only "base" and "head" exist.
	// The previous code would silently fall back to HEAD — forbidden.
	res := ResolutionResult{
		Mode:          ModeGitHubParity,
		Event:         "pull_request",
		Ref:           "refs/pull/1/merge",
		RefName:       "1/merge",
		RefType:       "branch",
		BaseRef:       "base",
		HeadRef:       "nonexistent-head-branch",
		PRNumber:      1,
		Repository:    RepositoryIdentity{Owner: "test", Name: "repo"},
		WorkspacePath: repoDir,
	}

	checkout, err := MaterializeMergeState(context.Background(), res)

	// MUST error — no silent fallback to HEAD as head.
	if err == nil {
		if checkout.MergeTreePath != "" {
			os.RemoveAll(checkout.MergeTreePath)
		}
		t.Fatal("FAIL: missing head ref should produce explicit error, but MaterializeMergeState succeeded — silent HEAD fallback detected")
	}

	// Verify the error mentions the head ref specifically.
	if !strings.Contains(err.Error(), "head ref") {
		t.Errorf("FAIL: error should mention 'head ref', got: %v", err)
	}

	t.Logf("PASS: missing head ref produced explicit error: %v", err)
}

// --- Task E2 Test 3: Missing merge-base → explicit error ---
//
// E2 Case 3: When git merge-base fails (no common ancestor between base
// and head), the implementation MUST return an explicit error. It MUST
// NOT silently fall back to baseSHA or any other substitute as the
// merge-base.
func TestE2_MissingMergeBaseExplicitError(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Create a repo with TWO UNRELATED root commits — base and head share
	// NO common ancestor, so git merge-base will fail.
	repoDir, _, _ := createUnrelatedCommitsRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
	)
	defer os.RemoveAll(repoDir)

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

	// MUST error — no silent fallback to baseSHA as merge-base.
	if err == nil {
		if checkout.MergeTreePath != "" {
			os.RemoveAll(checkout.MergeTreePath)
		}
		t.Fatal("FAIL: missing merge-base should produce explicit error, but MaterializeMergeState succeeded — silent baseSHA fallback detected")
	}

	// Verify the error mentions merge-base.
	if !strings.Contains(err.Error(), "merge-base") {
		t.Errorf("FAIL: error should mention 'merge-base', got: %v", err)
	}

	t.Logf("PASS: missing merge-base produced explicit error: %v", err)
}

// --- Task E2 Test 4: Valid base + head + merge-base → successful merge ---
//
// E1 Preservation Invariant: The valid path (all refs resolvable, merge-base
// exists) MUST still produce a successful merge.
func TestE2_ValidMergePathStillSucceeds(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)
	defer os.RemoveAll(repoDir)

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
		t.Fatalf("FAIL: valid merge path should succeed, but got error: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	// Must have a real merge commit SHA.
	if checkout.SHA == "" {
		t.Fatal("FAIL: expected merge commit SHA, got empty string")
	}
	if len(checkout.SHA) != 40 {
		t.Fatalf("FAIL: expected 40-char SHA, got %q (len=%d)", checkout.SHA, len(checkout.SHA))
	}

	// Must have a MergeTreePath with the merge result.
	if checkout.MergeTreePath == "" {
		t.Fatal("FAIL: expected MergeTreePath, got empty string")
	}

	t.Logf("PASS: valid merge path succeeded with SHA=%s", checkout.SHA)
}

// --- Task E2 Test 5: Successful path produces exactly 2 parents ---
//
// E1 Preservation Invariant (E1-02): The resulting commit has exactly
// two parents, corresponding to the intended base-side and PR-side commits.
func TestE2_ValidMergeProducesTwoParents(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)
	defer os.RemoveAll(repoDir)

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

	// git rev-list --parents -n 1 <commit> → "<merge-sha> <parent1> <parent2>"
	// A valid 2-parent merge commit yields exactly 3 fields.
	parents := gitParentsForTest(checkout.MergeTreePath, checkout.SHA)
	if len(parents) != 2 {
		out, _ := gitCmdOutput(checkout.MergeTreePath, "rev-list", "--parents", "-n", "1", checkout.SHA)
		t.Errorf("FAIL: merge commit has %d parents, expected exactly 2\noutput: %s",
			len(parents), strings.TrimSpace(out))
	}

	t.Logf("PASS: merge commit has exactly 2 parents: %v", parents)
}

// --- Task E2 Test 6: Successful path preserves HEAD == SHA / detached identity ---
//
// E1 Preservation Invariants (E1-06, E1-07, E1-08):
//   - Container HEAD == merge commit SHA (== GITHUB_SHA)
//   - HEAD is detached
func TestE2_ValidMergePreservesDetachedHeadIdentity(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"base_file.txt": "base content\n"},
		map[string]string{"head_file.txt": "head content\n"},
		false,
	)
	defer os.RemoveAll(repoDir)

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

	// E1-06: HEAD == merge commit SHA (container HEAD == GITHUB_SHA)
	headSHA, err := gitCmdOutput(mergeDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD failed: %v", err)
	}
	headSHA = strings.TrimSpace(headSHA)
	if headSHA != checkout.SHA {
		t.Errorf("FAIL: HEAD (%s) != merge SHA (%s) — GITHUB_SHA identity not preserved",
			headSHA, checkout.SHA)
	}

	// E1-07: HEAD is detached (symbolic-ref -q HEAD must fail)
	symRefCmd := exec.Command("git", "-C", mergeDir, "symbolic-ref", "-q", "HEAD")
	if symRefCmd.Run() == nil {
		t.Error("FAIL: symbolic-ref -q HEAD should fail (detached HEAD), but succeeded")
	}

	// git branch --show-current must be empty (detached)
	branchOut, _ := gitCmdOutput(mergeDir, "branch", "--show-current")
	if strings.TrimSpace(branchOut) != "" {
		t.Errorf("FAIL: branch --show-current = %q, want empty (detached HEAD)",
			strings.TrimSpace(branchOut))
	}

	// git rev-parse --abbrev-ref HEAD must be "HEAD" (detached)
	abbrevOut, _ := gitCmdOutput(mergeDir, "rev-parse", "--abbrev-ref", "HEAD")
	if strings.TrimSpace(abbrevOut) != "HEAD" {
		t.Errorf("FAIL: abbrev-ref HEAD = %q, want \"HEAD\" (detached)",
			strings.TrimSpace(abbrevOut))
	}

	// Verify the merge commit is a valid git object in the merge tree repo.
	objType, err := gitCmdOutput(mergeDir, "cat-file", "-t", checkout.SHA)
	if err != nil {
		t.Errorf("git cat-file -t %s failed: %v", checkout.SHA, err)
	}
	if strings.TrimSpace(objType) != "commit" {
		t.Errorf("git cat-file -t %s = %q, want \"commit\"",
			checkout.SHA, strings.TrimSpace(objType))
	}

	t.Logf("PASS: HEAD == SHA == %s, detached HEAD verified", checkout.SHA)
}

// --- Test helpers for E2 ---

// createUnrelatedCommitsRepo creates a git repository with two branches
// (base and head) that have NO common ancestor — two separate root commits.
// This ensures git merge-base will fail, testing the E2 Case 3 correction.
func createUnrelatedCommitsRepo(t *testing.T, baseFiles, headFiles map[string]string) (string, string, string) {
	t.Helper()
	tmpDir := t.TempDir()

	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")
	gitCmd(t, tmpDir, "checkout", "-b", "main")

	// Create the initial (orphan) commit on "main" with base files.
	for k, v := range baseFiles {
		fullPath := filepath.Join(tmpDir, k)
		os.MkdirAll(filepath.Dir(fullPath), 0755)
		os.WriteFile(fullPath, []byte(v), 0644)
	}
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial base")
	baseSHA := mustGitRevParse(t, tmpDir, "HEAD")

	// Create an orphan branch (no common ancestor) for head.
	gitCmd(t, tmpDir, "checkout", "--orphan", "head")
	// Remove all tracked files to simulate orphan branch.
	gitCmd(t, tmpDir, "rm", "-rf", ".", "--quiet")
	for k, v := range headFiles {
		fullPath := filepath.Join(tmpDir, k)
		os.MkdirAll(filepath.Dir(fullPath), 0755)
		os.WriteFile(fullPath, []byte(v), 0644)
	}
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head commit")
	headSHA := mustGitRevParse(t, tmpDir, "HEAD")

	// Create the base branch from the original base commit.
	gitCmd(t, tmpDir, "branch", "base", baseSHA)
	gitCmd(t, tmpDir, "checkout", "base")

	return tmpDir, baseSHA, headSHA
}
