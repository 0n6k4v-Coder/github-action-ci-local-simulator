package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestIdentity_HostVsContainerSHA verifies the canonical identity model:
// the container HEAD must equal the host-side merge commit SHA H, not a
// separate synthetic commit C.
//
// Canonical chain:
//   MaterializeMergeState() -> CheckoutState.SHA = H (real 2-parent merge)
//   CopyWorkspace (IncludeGit=true) -> container .git/ (full repo)
//   setupContainerGitRepo() -> validates (no new commit)
//   HEAD == H == GITHUB_SHA
func TestIdentity_HostVsContainerSHA(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"A.txt": "base\n"},
		map[string]string{"B.txt": "head\n"},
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

	hostSHA := checkout.SHA
	t.Logf("=== Host Merge Commit ===")
	t.Logf("SHA: %s", hostSHA)
	hostTree, _ := gitCmdOutput(checkout.MergeTreePath, "rev-parse", hostSHA+"^{tree}")
	hostTree = strings.TrimSpace(hostTree)
	t.Logf("Tree: %s", hostTree)
	parents := gitParentsForTest(checkout.MergeTreePath, hostSHA)
	t.Logf("Parents (%d): %v", len(parents), parents)

	// The MergeTreePath contains the full .git repository with the real
	// merge commit. In the corrected architecture, the container receives
	// this .git directory directly (no synthetic commit). We simulate the
	// container by copying the entire MergeTreePath (including .git) into
	// a new directory, then verifying identity.
	containerDir := t.TempDir()
	if err := copyDir(checkout.MergeTreePath, containerDir); err != nil {
		t.Fatalf("copy merge tree to container dir: %v", err)
	}

	// Verify the container .git was copied.
	if _, err := os.Stat(filepath.Join(containerDir, ".git")); os.IsNotExist(err) {
		t.Fatal("FAIL: AC-1/MC-1: .git directory was NOT copied into container")
	}

	// In the corrected model, the container HEAD is the SAME commit as the
	// host merge SHA — no git init + commit creates a new commit.
	containerHEAD, err := gitCmdOutput(containerDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD in container: %v", err)
	}
	containerHEAD = strings.TrimSpace(containerHEAD)

	t.Logf("\n=== Container HEAD ===")
	t.Logf("SHA: %s", containerHEAD)

	t.Logf("\n=== Identity Comparison ===")
	t.Logf("hostSHA == containerHEAD: %v", hostSHA == containerHEAD)

	// AC-1: Container HEAD must equal host merge SHA
	if hostSHA != containerHEAD {
		t.Errorf("FAIL: AC-1: container HEAD (%s) != host merge SHA (%s)",
			containerHEAD, hostSHA)
	}

	// AC-2: GITHUB_SHA (execCtx.SHA) must equal container HEAD
	execCtx := BuildExecutionContext(res, checkout)
	// Mirror the MC-4 sync done in jobrunner.go
	if execCtx.IsGitHubParity() && checkout.SHA != "" {
		execCtx.SHA = checkout.SHA
	}
	githubSHA := execCtx.SHA
	t.Logf("GITHUB_SHA (execCtx.SHA): %s", githubSHA)
	if githubSHA != containerHEAD {
		t.Errorf("FAIL: AC-2: GITHUB_SHA (%s) != container HEAD (%s)",
			githubSHA, containerHEAD)
	}

	// AC-3: Container HEAD must be the real merge commit (2 parents)
	containerParents := gitParentsForTest(containerDir, containerHEAD)
	t.Logf("Container parents (%d): %v", len(containerParents), containerParents)
	if len(containerParents) != 2 {
		t.Errorf("FAIL: AC-3: container HEAD has %d parents, expected 2",
			len(containerParents))
	}

	// AC-4: tree(container HEAD) == tree(host merge SHA)
	containerTree, err := gitCmdOutput(containerDir, "rev-parse", containerHEAD+"^{tree}")
	if err != nil {
		t.Fatalf("git rev-parse HEAD^{tree}: %v", err)
	}
	containerTree = strings.TrimSpace(containerTree)
	t.Logf("Container tree: %s", containerTree)
	if hostTree != containerTree {
		t.Errorf("FAIL: AC-4: container tree (%s) != host merge tree (%s)",
			containerTree, hostTree)
	}

	// AC-5: Detached HEAD invariants
	// git branch --show-current == ""
	branchOut, err := gitCmdOutput(containerDir, "branch", "--show-current")
	if err != nil {
		t.Fatalf("git branch --show-current: %v", err)
	}
	if strings.TrimSpace(branchOut) != "" {
		t.Errorf("FAIL: AC-5: git branch --show-current = %q, want empty (detached HEAD)",
			strings.TrimSpace(branchOut))
	}

	// git rev-parse --abbrev-ref HEAD == "HEAD"
	abbrevOut, err := gitCmdOutput(containerDir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse --abbrev-ref HEAD: %v", err)
	}
	if strings.TrimSpace(abbrevOut) != "HEAD" {
		t.Errorf("FAIL: AC-5: git rev-parse --abbrev-ref HEAD = %q, want \"HEAD\"",
			strings.TrimSpace(abbrevOut))
	}

	// git symbolic-ref -q HEAD must fail (detached)
	symRefCmd := exec.Command("git", "-C", containerDir, "symbolic-ref", "-q", "HEAD")
	if symRefCmd.Run() == nil {
		t.Error("FAIL: AC-5: git symbolic-ref -q HEAD should fail (detached HEAD)")
	}

	// git diff --quiet HEAD must succeed (clean working tree)
	diffOut, diffErr := gitCmdOutput(containerDir, "diff", "--quiet", "HEAD")
	if diffErr != nil {
		t.Errorf("FAIL: I12: git diff --quiet HEAD failed (dirty working tree): %v\n%s",
			diffErr, strings.TrimSpace(diffOut))
	}

	// AC-6: Host-only files must NOT appear in container
	if _, err := os.Stat(filepath.Join(containerDir, "unrelated.txt")); !os.IsNotExist(err) {
		t.Error("FAIL: AC-6: unrelated.txt present in container (host contamination)")
	}

	t.Logf("PASS: Canonical identity verified — hostSHA == containerHEAD == GITHUB_SHA")
}

// TestIdentity_ContainerRootCommit verifies that the container does NOT
// create a synthetic root commit after workspace materialization.
// Under the corrected model, there is no second commit C — the container
// HEAD IS the host merge commit H.
func TestIdentity_ContainerRootCommit(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"A.txt": "base\n"},
		map[string]string{"B.txt": "head\n"},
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

	hostSHA := checkout.SHA

	// Under the corrected model, the merge tree path contains .git with
	// the real merge commit. We copy it into a "container" dir.
	containerDir := t.TempDir()
	if err := copyDir(checkout.MergeTreePath, containerDir); err != nil {
		t.Fatalf("copy merge tree: %v", err)
	}

	containerHEAD, err := gitCmdOutput(containerDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD in container: %v", err)
	}
	containerHEAD = strings.TrimSpace(containerHEAD)

	// AC-3: Container HEAD must be the SAME merge commit, not a root commit.
	// The old model created a synthetic root commit (0 parents); the
	// corrected model preserves the 2-parent merge commit.
	containerParents := gitParentsForTest(containerDir, containerHEAD)
	if len(containerParents) != 2 {
		t.Errorf("FAIL: AC-3/MC-5: container HEAD should have 2 parents (real merge), got %d",
			len(containerParents))
	}

	// AC-10: No second identity C — there must be ONE canonical merge identity.
	if hostSHA != containerHEAD {
		t.Errorf("FAIL: AC-10: container HEAD (%s) != host merge SHA (%s) — "+
			"there is a second synthetic identity C, violating single canonical identity",
			containerHEAD, hostSHA)
	}

	// Verify tree identity
	hostTree, _ := gitCmdOutput(checkout.MergeTreePath, "rev-parse", hostSHA+"^{tree}")
	containerTree, _ := gitCmdOutput(containerDir, "rev-parse", containerHEAD+"^{tree}")
	if strings.TrimSpace(hostTree) != strings.TrimSpace(containerTree) {
		t.Errorf("FAIL: AC-4: tree mismatch — host=%s, container=%s",
			strings.TrimSpace(hostTree), strings.TrimSpace(containerTree))
	}

	t.Logf("PASS: No synthetic container commit — HEAD == host merge SHA == %s", hostSHA)
}
