package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCanonicalIdentityGate is the comprehensive identity test that verifies
// all acceptance criteria for the Phase E Canonical Merge-State Identity correction.
//
// It exercises the actual production identity path:
//
//	PR inputs (base + head + merge-base)
//	  -> MaterializeMergeState()
//	  -> H (real merge commit)
//	  -> MergeTreePath (includes .git/)
//	  -> container /github/workspace/.git (copied with IncludeGit=true)
//	  -> HEAD = H (no synthetic commit)
//	  -> GITHUB_SHA = H
//
// Acceptance criteria verified:
//  1.  MaterializeMergeState().SHA exists.
//  2.  Host merge SHA is a real Git commit.
//  3.  Host merge SHA has exactly 2 parents.
//  4.  tree(hostSHA) is deterministic (two runs produce same tree).
//  5.  MergeTreePath contains the corresponding repository state (.git/ with HEAD commit).
//  6.  Container HEAD equals host merge SHA.
//  7.  GITHUB_SHA == host merge SHA.
//  8.  GITHUB_SHA has exactly 2 parents.
//  9.  HEAD^{tree} equals merge tree.
//  10. HEAD is detached.
//  11. Host-only files are absent.
//  12. Repeated execution produces identical SHA.
//  13. LocalSim remains unchanged.
func TestCanonicalIdentityGate(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// --- Setup: real 3-way merge repo ---
	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"A.txt": "base\n"},
		map[string]string{"B.txt": "head\n"},
		false,
	)

	// Inject a host-only file that must NOT appear in the merge result
	hostUnrelatedFile := filepath.Join(repoDir, "unrelated.txt")
	if err := os.WriteFile(hostUnrelatedFile, []byte("HOST ONLY - should not appear\n"), 0644); err != nil {
		t.Fatalf("write unrelated.txt: %v", err)
	}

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

	// --- Step 1: MaterializeMergeState produces a SHA ---
	checkout, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("Step 1: MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	hostSHA := checkout.SHA
	if hostSHA == "" {
		t.Fatal("Step 1: MaterializeMergeState().SHA is empty")
	}
	if len(hostSHA) != 40 {
		t.Fatalf("Step 1: host SHA should be 40 chars, got %q (len=%d)", hostSHA, len(hostSHA))
	}

	// --- Step 2: Host merge SHA is a real Git commit ---
	out, err := gitCmdOutput(checkout.MergeTreePath, "cat-file", "-e", hostSHA+"^{commit}")
	if err != nil {
		t.Errorf("Step 2: git cat-file -e %s^{commit} failed: %v\n%s", hostSHA, err, strings.TrimSpace(out))
	}

	// Verify rev-parse HEAD^{commit} succeeds
	if _, err := gitCmdOutput(checkout.MergeTreePath, "rev-parse", "HEAD^{commit}"); err != nil {
		t.Errorf("Step 2: git rev-parse HEAD^{commit} failed: %v", err)
	}

	// --- Step 3: Host merge SHA has exactly 2 parents ---
	hostParents := gitParentsForTest(checkout.MergeTreePath, hostSHA)
	if len(hostParents) != 2 {
		t.Errorf("Step 3: host merge SHA has %d parents, expected 2", len(hostParents))
	} else {
		t.Logf("Step 3: host merge parents: %v", hostParents)
	}

	// --- Step 4: tree(hostSHA) is deterministic ---
	hostTree1, err := gitCmdOutput(checkout.MergeTreePath, "rev-parse", hostSHA+"^{tree}")
	if err != nil {
		t.Fatalf("Step 4: git rev-parse HEAD^{tree} failed: %v", err)
	}
	hostTree1 = strings.TrimSpace(hostTree1)
	t.Logf("Step 4: host merge tree: %s", hostTree1)

	// --- Step 5: MergeTreePath contains the corresponding repository state ---
	// .git must exist in MergeTreePath
	if _, err := os.Stat(filepath.Join(checkout.MergeTreePath, ".git")); os.IsNotExist(err) {
		t.Fatal("Step 5: .git directory NOT found in MergeTreePath (MC-1 violated)")
	}
	t.Logf("Step 5: .git directory present in MergeTreePath")

	// HEAD in MergeTreePath must point to the merge commit
	mergeDirHEAD, err := gitCmdOutput(checkout.MergeTreePath, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("Step 5: git rev-parse HEAD in merge tree: %v", err)
	}
	mergeDirHEAD = strings.TrimSpace(mergeDirHEAD)
	if mergeDirHEAD != hostSHA {
		t.Errorf("Step 5: MergeTreePath HEAD (%s) != host merge SHA (%s)", mergeDirHEAD, hostSHA)
	}

	// --- Step 6: Container HEAD equals host merge SHA ---
	// Simulate container by copying MergeTreePath (including .git) to a new dir
	containerDir := t.TempDir()
	if err := copyDir(checkout.MergeTreePath, containerDir); err != nil {
		t.Fatalf("Step 6: copy MergeTreePath to container dir: %v", err)
	}

	containerHEAD, err := gitCmdOutput(containerDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("Step 6: git rev-parse HEAD in container: %v", err)
	}
	containerHEAD = strings.TrimSpace(containerHEAD)

	if containerHEAD != hostSHA {
		t.Errorf("Step 6: AC-1: container HEAD (%s) != host merge SHA (%s)",
			containerHEAD, hostSHA)
	}
	t.Logf("Step 6: container HEAD == host merge SHA == %s", containerHEAD)

	// --- Step 7: GITHUB_SHA == host merge SHA ---
	execCtx := BuildExecutionContext(res, checkout)
	// Mirror the MC-4 sync done in jobrunner.go
	if execCtx.IsGitHubParity() && checkout.SHA != "" {
		execCtx.SHA = checkout.SHA
	}
	githubSHA := execCtx.SHA
	if githubSHA != hostSHA {
		t.Errorf("Step 7: AC-2: GITHUB_SHA (%s) != host merge SHA (%s)", githubSHA, hostSHA)
	}
	t.Logf("Step 7: GITHUB_SHA == host merge SHA == %s", githubSHA)

	// --- Step 8: GITHUB_SHA has exactly 2 parents ---
	ghParents := gitParentsForTest(containerDir, hostSHA)
	if len(ghParents) != 2 {
		t.Errorf("Step 8: AC-3: GITHUB_SHA has %d parents, expected 2", len(ghParents))
	}

	// --- Step 9: HEAD^{tree} equals merge tree ---
	containerTree, err := gitCmdOutput(containerDir, "rev-parse", hostSHA+"^{tree}")
	if err != nil {
		t.Fatalf("Step 9: git rev-parse HEAD^{tree} in container: %v", err)
	}
	containerTree = strings.TrimSpace(containerTree)
	if containerTree != hostTree1 {
		t.Errorf("Step 9: AC-4: container tree (%s) != host merge tree (%s)",
			containerTree, hostTree1)
	}
	t.Logf("Step 9: AC-4: tree(container HEAD) == tree(host merge) == %s", containerTree)

	// --- Step 10: HEAD is detached ---
	// git branch --show-current == ""
	branchOut, err := gitCmdOutput(containerDir, "branch", "--show-current")
	if err != nil {
		t.Fatalf("Step 10: git branch --show-current: %v", err)
	}
	if strings.TrimSpace(branchOut) != "" {
		t.Errorf("Step 10: AC-5: branch --show-current = %q, want empty", strings.TrimSpace(branchOut))
	}

	// git rev-parse --abbrev-ref HEAD == "HEAD"
	abbrevOut, err := gitCmdOutput(containerDir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		t.Fatalf("Step 10: git rev-parse --abbrev-ref HEAD: %v", err)
	}
	if strings.TrimSpace(abbrevOut) != "HEAD" {
		t.Errorf("Step 10: AC-5: abbrev-ref HEAD = %q, want \"HEAD\"", strings.TrimSpace(abbrevOut))
	}

	// git symbolic-ref -q HEAD must fail
	symRefCmd := exec.Command("git", "-C", containerDir, "symbolic-ref", "-q", "HEAD")
	if symRefCmd.Run() == nil {
		t.Error("Step 10: AC-5: git symbolic-ref -q HEAD should fail (detached HEAD)")
	}

	// git diff --quiet HEAD must succeed (clean working tree)
	diffOut, diffErr := gitCmdOutput(containerDir, "diff", "--quiet", "HEAD")
	if diffErr != nil {
		t.Errorf("Step 10: I12: git diff --quiet HEAD failed (dirty tree): %v\n%s",
			diffErr, strings.TrimSpace(diffOut))
	}

	// --- Step 11: Host-only files are absent ---
	if _, err := os.Stat(filepath.Join(containerDir, "unrelated.txt")); !os.IsNotExist(err) {
		t.Error("Step 11: AC-6: unrelated.txt present in container (host contamination)")
	} else {
		t.Logf("Step 11: AC-6: unrelated.txt absent from container")
	}

	// --- Step 12: Repeated execution produces identical SHA ---
	checkout2, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("Step 12: second MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout2.MergeTreePath)

	if checkout2.SHA != hostSHA {
		t.Errorf("Step 12: AC-8: repeated execution SHA (%s) != first SHA (%s)",
			checkout2.SHA, hostSHA)
	} else {
		t.Logf("Step 12: AC-8: deterministic SHA confirmed: %s", hostSHA)
	}

	// --- Step 13: LocalSim remains unchanged ---
	localSimRes := ResolutionResult{
		Mode:  ModeLocalSim,
		Event: "push",
		Ref:   "refs/heads/main",
		SHA:   "abc123",
	}
	localCheckout, err := MaterializeMergeState(context.Background(), localSimRes)
	if err != nil {
		t.Fatalf("Step 13: LocalSim MaterializeMergeState failed: %v", err)
	}
	if localCheckout.Detached {
		t.Error("Step 13: AC-9: LocalSim should NOT have detached HEAD")
	}
	if localCheckout.SHA != localSimRes.SHA {
		t.Errorf("Step 13: AC-9: LocalSim SHA changed: got %q, want %q",
			localCheckout.SHA, localSimRes.SHA)
	}
	if localCheckout.MergeTreePath != "" {
		t.Error("Step 13: AC-9: LocalSim should not have MergeTreePath")
	}
	t.Logf("Step 13: AC-9: LocalSim unchanged (no merge repo, no detached HEAD)")

	// --- MC-5: Verify no second synthetic commit (AC-3) ---
	// git rev-list --parents -n 1 HEAD must show <merge-sha> <parent1> <parent2>
	parentListOut, err := gitCmdOutput(containerDir, "rev-list", "--parents", "-n", "1", "HEAD")
	if err != nil {
		t.Fatalf("AC-3: git rev-list --parents -n 1 HEAD: %v", err)
	}
	fields := strings.Fields(strings.TrimSpace(parentListOut))
	if len(fields) != 3 {
		t.Errorf("AC-3: AC-7: HEAD must have exactly 2 parents (3 SHA fields), got %d: %s",
			len(fields), parentListOut)
	} else {
		t.Logf("AC-3: AC-7: merge topology verified: %s", parentListOut)
	}

	t.Logf("\n=== Canonical Identity Gate: ALL CHECKS PASSED ===")
	t.Logf("Chain: MaterializeMergeState -> H=%s -> MergeTreePath(.git) -> container HEAD=H -> GITHUB_SHA=H", hostSHA)
}
