package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestIdentity_HostVsContainerSHA directly verifies whether the host-side
// merge commit SHA and the container-side commit SHA are the same object.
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
	showOut, _ := gitCmdOutput(checkout.MergeTreePath, "show", "--format=fuller", "--no-patch", hostSHA)
	t.Logf("Full show:\n%s", showOut)

	// Simulate container setup: create NEW git repo, copy merge tree files
	containerDir := t.TempDir()
	srcDir := checkout.MergeTreePath
	entries, _ := os.ReadDir(srcDir)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, _ := os.ReadFile(filepath.Join(srcDir, entry.Name()))
		os.WriteFile(filepath.Join(containerDir, entry.Name()), data, 0644)
	}

	pinnedEnv := []string{
		"GIT_AUTHOR_DATE=" + deterministicGitDate,
		"GIT_COMMITTER_DATE=" + deterministicGitDate,
		"GIT_AUTHOR_NAME=gacils",
		"GIT_AUTHOR_EMAIL=gacils@local",
		"GIT_COMMITTER_NAME=gacils",
		"GIT_COMMITTER_EMAIL=gacils@local",
	}
	pinnedEnv = append(pinnedEnv, os.Environ()...)

	commitMsg := fmt.Sprintf("Merge pull request #%d from %s into %s",
		res.PRNumber, res.HeadRef, res.BaseRef)

	for _, args := range [][]string{
		{"init", "--quiet"},
		{"config", "user.name", "gacils"},
		{"config", "user.email", "gacils@local"},
		{"add", "-A"},
		{"commit", "-m", commitMsg, "--quiet"},
		{"checkout", "--detach", "--quiet"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = containerDir
		cmd.Env = pinnedEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s in container: %v\n%s", strings.Join(args, " "), err, string(out))
		}
	}

	containerOut, _ := exec.Command("git", "-C", containerDir, "rev-parse", "HEAD").Output()
	containerSHA := strings.TrimSpace(string(containerOut))

	t.Logf("\n=== Container Commit ===")
	t.Logf("SHA: %s", containerSHA)
	t.Logf("Tree: %s", mustRevParseTree(t, containerDir, containerSHA))
	containerParents := gitParentsForTest(containerDir, containerSHA)
	t.Logf("Parents (%d): %v", len(containerParents), containerParents)
	showOut2, _ := gitCmdOutput(containerDir, "show", "--format=fuller", "--no-patch", containerSHA)
	t.Logf("Full show:\n%s", showOut2)

	t.Logf("\n=== Identity Comparison ===")
	t.Logf("hostSHA == containerSHA: %v", hostSHA == containerSHA)
	hostTreeSHA, _ := gitCmdOutput(checkout.MergeTreePath, "rev-parse", hostSHA+"^{tree}")
	hostTreeSHA = strings.TrimSpace(hostTreeSHA)
	containerTreeSHA, _ := gitCmdOutput(containerDir, "rev-parse", containerSHA+"^{tree}")
	containerTreeSHA = strings.TrimSpace(containerTreeSHA)
	t.Logf("hostSHA tree == container tree: %v", hostTreeSHA == containerTreeSHA)

	if hostSHA != containerSHA {
		t.Logf("NOTE: hostSHA (%s) != containerSHA (%s) — "+
			"by Phase D design, .git is created POST-COPY in the container, "+
			"producing a separate git object. This is architecturally expected.", hostSHA, containerSHA)
	}

	// The Contract requires: "merged tree → real Git commit object → GITHUB_SHA → HEAD"
	// and "these MUST remain internally consistent" and "The commit MUST represent
	// the actual merge state."
	//
	// The Phase D architecture (D4: git merge-tree for host-independent merge computation,
	// D5: real git commit so GITHUB_SHA equals actual object SHA) specifies that:
	// 1. The merge tree is computed deterministically on the host
	// 2. The .git is created POST-COPY in the container (DefaultExcludePatterns excludes .git)
	// 3. A real git commit is created in the container with the merge tree
	// 4. GITHUB_SHA = that container commit SHA = container HEAD
	//
	// The Contract does NOT require GITHUB_SHA == host merge SHA.
	// It requires: (a) GITHUB_SHA is a real git commit object, (b) that
	// commit's tree equals the merged tree, (c) GITHUB_SHA == HEAD.
	//
	// Verify the Contract requirements:

	// (a) Container commit is a real git object
	out, err := gitCmdOutput(containerDir, "cat-file", "-e", containerSHA+"^{commit}")
	if err != nil {
		t.Errorf("FAIL: container SHA is not a valid git commit object: %v\n%s", err, strings.TrimSpace(out))
	}

	// (b) Container commit tree == host merge commit tree (represents merge state)
	// (hostTreeSHA and containerTreeSHA were already computed above)
	_ = hostTreeSHA
	if hostTreeSHA != containerTreeSHA {
		t.Errorf("FAIL: container commit tree (%s) != host merge commit tree (%s) — "+
			"container commit does NOT represent the merge state", containerTreeSHA, hostTreeSHA)
	}

	// (c) GITHUB_SHA == HEAD (internal consistency)
	containerHEAD, _ := exec.Command("git", "-C", containerDir, "rev-parse", "HEAD").Output()
	containerHEAD = []byte(strings.TrimSpace(string(containerHEAD)))
	if string(containerHEAD) != containerSHA {
		t.Errorf("FAIL: container HEAD (%s) != GITHUB_SHA/containerSHA (%s) — "+
			"internal consistency violated", string(containerHEAD), containerSHA)
	}

	// (d) Host merge commit has 2 parents (correct merge topology)
	if len(parents) != 2 {
		t.Errorf("FAIL: host merge commit should have 2 parents, got %d", len(parents))
	}

	t.Logf("PASS: Container commit represents merge state (tree=%s), GITHUB_SHA==HEAD, host merge has 2 parents", containerTreeSHA)
}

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
	hostParents := gitParentsForTest(checkout.MergeTreePath, hostSHA)
	t.Logf("Host merge commit: SHA=%s, parentCount=%d, parents=%v",
		hostSHA, len(hostParents), hostParents)

	if len(hostParents) != 2 {
		t.Errorf("FAIL: host merge commit should have 2 parents, got %d", len(hostParents))
	}

	// Simulate container setup
	containerDir := t.TempDir()
	srcDir := checkout.MergeTreePath
	entries, _ := os.ReadDir(srcDir)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, _ := os.ReadFile(filepath.Join(srcDir, entry.Name()))
		os.WriteFile(filepath.Join(containerDir, entry.Name()), data, 0644)
	}

	pinnedEnv := []string{
		"GIT_AUTHOR_DATE=" + deterministicGitDate,
		"GIT_COMMITTER_DATE=" + deterministicGitDate,
		"GIT_AUTHOR_NAME=gacils",
		"GIT_AUTHOR_EMAIL=gacils@local",
		"GIT_COMMITTER_NAME=gacils",
		"GIT_COMMITTER_EMAIL=gacils@local",
	}
	pinnedEnv = append(pinnedEnv, os.Environ()...)

	commitMsg := fmt.Sprintf("Merge pull request #%d from %s into %s",
		res.PRNumber, res.HeadRef, res.BaseRef)

	for _, args := range [][]string{
		{"init", "--quiet"},
		{"config", "user.name", "gacils"},
		{"config", "user.email", "gacils@local"},
		{"add", "-A"},
		{"commit", "-m", commitMsg, "--quiet"},
		{"checkout", "--detach"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = containerDir
		cmd.Env = pinnedEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, string(out))
		}
	}

	containerOut, _ := exec.Command("git", "-C", containerDir, "rev-parse", "HEAD").Output()
	containerSHA := strings.TrimSpace(string(containerOut))
	containerParents := gitParentsForTest(containerDir, containerSHA)
	t.Logf("Container commit: SHA=%s, parentCount=%d, parents=%v",
		containerSHA, len(containerParents), containerParents)

	if len(containerParents) != 0 {
		t.Errorf("FAIL: container commit should be a root commit (0 parents) by Phase D design, got %d parents",
			len(containerParents))
	}

	if hostSHA == containerSHA {
		t.Logf("NOTE: hostSHA == containerSHA (same object)")
	} else {
		t.Logf("NOTE: hostSHA != containerSHA — container is a root commit, host is a 2-parent merge")
	}
}

func mustRevParseTree(t *testing.T, dir, sha string) string {
	out, err := gitCmdOutput(dir, "rev-parse", sha+"^{tree}")
	if err != nil {
		t.Fatalf("git rev-parse %s^{tree}: %v", sha, err)
	}
	return strings.TrimSpace(out)
}
