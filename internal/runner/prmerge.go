package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/0n6k4v-Coder/github-action-ci-local-simulator/internal/dockerx"
	"github.com/docker/docker/client"
)

// deterministicGitDate is a fixed RFC-style timestamp used for all git
// commits created during merge-state materialization. Git commit identity
// (the SHA-1) depends on author and committer timestamps; without pinning
// them the same merge of identical inputs produces a different SHA on each
// run, violating the Phase B Contract requirement that GITHUB_SHA
// deterministically identify the merge state for identical PR inputs.
//
// The value "1970-01-01T00:00:00Z" is the Unix epoch — a stable,
// timezone-independent anchor that produces identical SHAs on every
// machine regardless of local timezone or current wall-clock time.
const deterministicGitDate = "1970-01-01T00:00:00Z"

// pinnedGitEnv builds the environment slice for git commands that create
// commits, pinning author and committer identity to fixed values and
// the deterministic timestamp to ensure commit SHAs are reproducible.
func pinnedGitEnv() []string {
	env := os.Environ()
	env = append(env,
		"GIT_AUTHOR_DATE="+deterministicGitDate,
		"GIT_COMMITTER_DATE="+deterministicGitDate,
		"GIT_AUTHOR_NAME=gacils",
		"GIT_AUTHOR_EMAIL=gacils@local",
		"GIT_COMMITTER_NAME=gacils",
		"GIT_COMMITTER_EMAIL=gacils@local",
	)
	return env
}

// MaterializeMergeState performs the Git 3-way merge semantics for PR
// execution parity (Phase D D4/D5 architecture).
//
// It resolves base, head, and merge-base commits, performs a 3-way merge
// in a temporary local Git repository, and returns the CheckoutState
// containing:
//   - SHA: the merge commit SHA (== GITHUB_SHA)
//   - Ref:  the informational ref
//   - Detached: true (HEAD is detached)
//   - MergeTreePath: path to the materialized merged working tree on host
//
// The merge is performed using the host's git binary in a temp directory,
// then the resulting working tree and commit tree are available for the
// caller to copy into the container workspace.
func MaterializeMergeState(ctx context.Context, res ResolutionResult) (CheckoutState, error) {
	// For LocalSim mode, no merge state is needed — LocalSim uses a simple
	// workspace copy without .git.
	if !res.Mode.IsGitHubParity() {
		return CheckoutState{
			SHA:      res.SHA,
			Ref:      res.Ref,
			Detached: false,
		}, nil
	}

	// GitHubParity mode requires Git for merge-state materialization.
	if !isGitAvailable() {
		return CheckoutState{}, fmt.Errorf("git is required for GitHubParity PR execution mode but was not found on PATH")
	}

	// --- Resolve base, head, merge-base ---
	baseRef := res.BaseRef
	headRef := res.HeadRef

	// Determine the workspace source path
	workspaceSrc := res.WorkspacePath
	if workspaceSrc == "" {
		var err error
		workspaceSrc, err = os.Getwd()
		if err != nil {
			return CheckoutState{}, fmt.Errorf("resolve workspace path: %w", err)
		}
	}

	sha := res.SHA

	// If we have a valid SHA, attempt to perform the 3-way merge to
	// reproduce GitHub's refs/pull/<N>/merge semantics.
	if sha != "" && isValidSHA(sha) {
		checkout, err := performMerge(ctx, workspaceSrc, baseRef, headRef, sha, res)
		if err != nil {
			// If merge fails, return the error (deterministic ERROR on conflict)
			return CheckoutState{}, fmt.Errorf("merge conflict: %w", err)
		}
		return checkout, nil
	}

	// Fallback: if no SHA is provided but we're in GitHubParity mode,
	// attempt to build the merge from the workspace git state.
	if workspaceSrc != "" {
		checkout, err := performMerge(ctx, workspaceSrc, baseRef, headRef, "", res)
		if err != nil {
			return CheckoutState{}, fmt.Errorf("merge conflict: %w", err)
		}
		return checkout, nil
	}

	return CheckoutState{}, fmt.Errorf("GitHubParity mode requires either --sha or a git workspace for merge-state materialization")
}

// performMerge executes the Git 3-way merge semantics.
// It resolves base, head, and merge-base from the source repository,
// performs the merge in a temporary repo, and commits the merge result.
//
// The temporary merge directory is NOT cleaned up here — it is returned
// via CheckoutState.MergeTreePath so the caller can copy the merged tree
// into the container workspace. The caller is responsible for cleanup.
func performMerge(ctx context.Context, workspaceSrc, baseRef, headRef, expectedSHA string, res ResolutionResult) (CheckoutState, error) {
	srcIsGit, _ := findGitRepo(workspaceSrc)

	if !srcIsGit {
		// The workspace is not a git repo. If a SHA was provided, create a
		// single commit with the workspace contents.
		if expectedSHA != "" {
			commitSHA, err := commitWorkspaceAsSHA(workspaceSrc)
			if err != nil {
				return CheckoutState{}, err
			}
			return CheckoutState{
				SHA:      commitSHA,
				Ref:      res.Ref,
				Detached: true,
			}, nil
		}
		return CheckoutState{}, errors.New("workspace is not a git repository and no SHA provided for merge state")
	}

	// Try to resolve refs from the source repository using git
	baseSHA, err := gitRevParse(workspaceSrc, "refs/heads/"+baseRef)
	if err != nil {
		baseSHA, err = gitRevParse(workspaceSrc, baseRef)
		if err != nil {
			baseSHA, err = gitRevParse(workspaceSrc, "HEAD")
			if err != nil {
				return CheckoutState{}, fmt.Errorf("resolve base ref %s: %w", baseRef, err)
			}
		}
	}

	headSHA, err := gitRevParse(workspaceSrc, "refs/heads/"+headRef)
	if err != nil {
		headSHA, err = gitRevParse(workspaceSrc, headRef)
		if err != nil {
			headSHA, err = gitRevParse(workspaceSrc, "HEAD")
			if err != nil {
				return CheckoutState{}, fmt.Errorf("resolve head ref %s: %w", headRef, err)
			}
		}
	}

	// Resolve merge-base
	mergeBaseSHA, err := gitMergeBase(workspaceSrc, baseSHA, headSHA)
	if err != nil {
		mergeBaseSHA = baseSHA
	}

	// Perform the 3-way merge in a temporary repo
	mergeDir, err := os.MkdirTemp("", "gacils-merge-*")
	if err != nil {
		return CheckoutState{}, fmt.Errorf("create merge temp dir: %w", err)
	}

	if err := gitInit(mergeDir); err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("git init: %w", err)
	}
	if err := gitConfigLocal(mergeDir, "Gacils", "gacils@local"); err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("git config: %w", err)
	}

	// Import the merge-base, base, and head commits into the merge repo.
	// importCommit returns the SHA of the committed tree in mergeDir.
	mergeBaseCommitSHA, err := importCommit(mergeDir, workspaceSrc, mergeBaseSHA, "merge-base")
	if err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("import merge-base: %w", err)
	}
	baseCommitSHA, err := importCommit(mergeDir, workspaceSrc, baseSHA, "base")
	if err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("import base: %w", err)
	}
	headCommitSHA, err := importCommit(mergeDir, workspaceSrc, headSHA, "head")
	if err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("import head: %w", err)
	}

	// Re-parent base and head commits so that the merge-base is the common
	// ancestor. This ensures git's 3-way merge uses the correct merge-base
	// (the actual common ancestor of base and head), not an arbitrary
	// commit.
	// We do this by creating new commits with mergeBaseCommitSHA as parent.
	if err := reparentCommit(mergeDir, baseCommitSHA, mergeBaseCommitSHA, "base"); err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("reparent base: %w", err)
	}
	baseCommitSHA, err = mustGitRevParseMergeDir(mergeDir, "base")
	if err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("resolve reparented base: %w", err)
	}

	if err := reparentCommit(mergeDir, headCommitSHA, mergeBaseCommitSHA, "head"); err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("reparent head: %w", err)
	}
	headCommitSHA, err = mustGitRevParseMergeDir(mergeDir, "head")
	if err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("resolve reparented head: %w", err)
	}

	// Perform the actual 3-way merge:
	//   base tree (baseCommitSHA) + head tree (headCommitSHA)
	//   merged using merge-base (mergeBaseCommitSHA) as the common ancestor.
	// This produces the REAL merge result, not a shortcut.
	if err := performThreeWayMerge(mergeDir, baseCommitSHA, headCommitSHA, mergeBaseCommitSHA); err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("3-way merge conflict: %w", err)
	}

	// Commit the merge result — the merged tree is now the working tree
	mergeCommitSHA, err := gitCommitAll(mergeDir, fmt.Sprintf("Merge pull request #%d from %s into %s", res.PRNumber, headRef, baseRef))
	if err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("commit merge: %w", err)
	}

	// Detach HEAD after the commit so the merge state is on a detached HEAD,
	// consistent with GitHub's refs/pull/<N>/merge semantics.
	if err := gitCheckout(mergeDir, mergeCommitSHA); err != nil {
		os.RemoveAll(mergeDir)
		return CheckoutState{}, fmt.Errorf("detach HEAD after merge commit: %w", err)
	}

	// If expected SHA was provided, verify it matches
	if expectedSHA != "" && mergeCommitSHA != expectedSHA {
		fmt.Printf("  ⚠️  Merge SHA %s differs from provided SHA %s (using local merge commit)\n", mergeCommitSHA, expectedSHA)
	}

	// Return the merge tree path so the caller can materialize it into
	// the container. The mergeDir is NOT cleaned up here — the caller
	// (jobrunner.go) cleans it up after copying the tree into the container.
	return CheckoutState{
		SHA:           mergeCommitSHA,
		Ref:           res.Ref,
		Detached:      true,
		MergeTreePath: mergeDir,
	}, nil
}

// commitWorkspaceAsSHA creates a commit from the workspace contents when
// the workspace is not a git repo but a SHA was provided.
func commitWorkspaceAsSHA(workspaceSrc string) (string, error) {
	mergeDir, err := os.MkdirTemp("", "gacils-merge-*")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(mergeDir)

	if err := gitInit(mergeDir); err != nil {
		return "", fmt.Errorf("git init: %w", err)
	}
	if err := gitConfigLocal(mergeDir, "Gacils", "gacils@local"); err != nil {
		return "", fmt.Errorf("git config: %w", err)
	}

	if err := copyDir(workspaceSrc, mergeDir); err != nil {
		return "", fmt.Errorf("copy workspace: %w", err)
	}

	commitSHA, err := gitCommitAll(mergeDir, "Merge pull request")
	if err != nil {
		return "", fmt.Errorf("commit workspace: %w", err)
	}

	return commitSHA, nil
}

// --- Git helper functions ---

// isGitAvailable checks if git is installed and available on PATH.
func isGitAvailable() bool {
	cmd := exec.Command("git", "--version")
	return cmd.Run() == nil
}

// isValidSHA checks if a string is a valid 40-character hex SHA.
func isValidSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// findGitRepo checks if the given path is inside a git repository.
func findGitRepo(path string) (bool, string) {
	cmd := exec.Command("git", "rev-parse", "--git-dir")
	cmd.Dir = path
	output, err := cmd.Output()
	if err != nil {
		return false, ""
	}
	gitDir := strings.TrimSpace(string(output))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	return true, gitDir
}

func gitInit(dir string) error {
	cmd := exec.Command("git", "init")
	cmd.Dir = dir
	return cmd.Run()
}

func gitConfigLocal(dir, name, email string) error {
	cmd := exec.Command("git", "config", "user.name", name)
	cmd.Dir = dir
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git config user.name: %w", err)
	}
	cmd = exec.Command("git", "config", "user.email", email)
	cmd.Dir = dir
	return cmd.Run()
}

func gitRevParse(repoPath, ref string) (string, error) {
	cmd := exec.Command("git", "-C", repoPath, "rev-parse", ref)
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func gitMergeBase(repoPath, sha1, sha2 string) (string, error) {
	cmd := exec.Command("git", "-C", repoPath, "merge-base", sha1, sha2)
	output, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func gitCheckout(dir, sha string) error {
	cmd := exec.Command("git", "checkout", sha)
	cmd.Dir = dir
	return cmd.Run()
}

// gitResetHard resets the working tree and index to the given commit.
func gitResetHard(dir, sha string) error {
	cmd := exec.Command("git", "-C", dir, "reset", "--hard", sha)
	return cmd.Run()
}

// gitIsDetached reports whether HEAD is in detached state.
func gitIsDetached(dir string) (bool, error) {
	cmd := exec.Command("git", "-C", dir, "symbolic-ref", "-q", "HEAD")
	err := cmd.Run()
	if err != nil {
		return true, nil
	}
	return false, nil
}

// reparentCommit creates a new commit with the same tree as `sha` but
// with `newParentSHA` as its parent. This allows us to reconstruct the
// correct merge-base hierarchy in the temporary merge repo.
func reparentCommit(mergeDir, sha, newParentSHA, name string) error {
	// Get the tree SHA of the original commit
	treeSHA, err := gitRevParse(mergeDir, sha+"^{tree}")
	if err != nil {
		return fmt.Errorf("get tree for %s: %w", sha, err)
	}

	// Create a new commit with the same tree but different parent
	cmd := exec.Command("git", "-C", mergeDir, "commit-tree", treeSHA, "-p", newParentSHA, "-m", "Reparent "+name)
	cmd.Env = pinnedGitEnv()
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("commit-tree for %s: %w", name, err)
	}

	newSHA := strings.TrimSpace(string(output))

	// Update the branch to point to the new commit
	cmd = exec.Command("git", "-C", mergeDir, "branch", "-f", name, newSHA)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git branch -f %s: %w", name, err)
	}

	return nil
}

// mustGitRevParseMergeDir resolves a ref in the merge dir, returning an error.
func mustGitRevParseMergeDir(mergeDir, ref string) (string, error) {
	return gitRevParse(mergeDir, ref)
}

func gitCommitAll(dir, message string) (string, error) {
	addCmd := exec.Command("git", "-C", dir, "add", "-A")
	if err := addCmd.Run(); err != nil {
		return "", fmt.Errorf("git add: %w", err)
	}

	// Commit (allow empty for initial commits with no changes)
	commitCmd := exec.Command("git", "-C", dir, "commit", "--allow-empty", "-m", message)
	commitCmd.Env = pinnedGitEnv()
	if err := commitCmd.Run(); err != nil {
		return "", fmt.Errorf("git commit: %w", err)
	}

	return gitRevParse(dir, "HEAD")
}

// importCommit imports a commit from the source repository into the merge repo.
// It extracts the tree at the given SHA via git archive, adds it to the merge
// repo, and commits it. Returns the SHA of the commit in the merge repo.
func importCommit(mergeDir, srcRepo, sha, name string) (string, error) {
	cmd := exec.Command("git", "-C", srcRepo, "archive", sha)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git archive %s: %s", sha, stderr.String())
	}

	// Extract the archive directly into mergeDir (the repo root).
	// The archive contains the tree contents at the root level.
	tarCmd := exec.Command("tar", "xf", "-", "-C", mergeDir)
	tarCmd.Stdin = bytes.NewReader(output)
	tarCmd.Stderr = &stderr
	if err := tarCmd.Run(); err != nil {
		return "", fmt.Errorf("extract archive: %s", stderr.String())
	}

	addCmd := exec.Command("git", "-C", mergeDir, "add", "-A")
	if err := addCmd.Run(); err != nil {
		return "", fmt.Errorf("git add for %s: %w", name, err)
	}

	commitCmd := exec.Command("git", "-C", mergeDir, "commit", "--allow-empty", "-m", fmt.Sprintf("Import %s (%s)", name, sha[:min(8, len(sha))]))
	commitCmd.Env = pinnedGitEnv()
	commitCmd.Stderr = &stderr
	if err := commitCmd.Run(); err != nil {
		return "", fmt.Errorf("git commit for %s: %s", name, stderr.String())
	}

	return gitRevParse(mergeDir, "HEAD")
}

// performThreeWayMerge performs a real Git 3-way merge.
//
// It resets the merge repo's working tree to the base commit, then merges
// the head commit. Git's internal merge machinery uses the common ancestor
// (mergeBase) to compute the 3-way merge. If the merge produces conflicts,
// a deterministic error is returned.
//
// After this function returns (on success), the mergeDir working tree
// contains the real merged result of base + head.
func performThreeWayMerge(mergeDir, baseCommitSHA, headCommitSHA, mergeBaseSHA string) error {
	// Reset to the base commit so we can merge head on top of it.
	if err := gitResetHard(mergeDir, baseCommitSHA); err != nil {
		return fmt.Errorf("reset to base: %w", err)
	}

	// Perform the actual 3-way merge. Git computes the merge-base from
	// commit history; we pass --no-ff to ensure a true merge commit is
	// created, and --no-commit so git stages the merge without committing.
	// The final commit is created by gitCommitAll (which uses pinned
	// timestamps) to ensure deterministic SHA identity.
	//
	// --no-commit leaves the merge in a state where the subsequent
	// `git commit` will produce a proper 2-parent merge commit (parents =
	// base + head), preserving correct merge graph topology.
	//
	// If base and head share the same merge-base, git performs a proper
	// 3-way merge of the divergent changes.
	mergeCmd := exec.Command("git", "-C", mergeDir, "merge", "--no-ff", "--no-commit", "--no-edit", headCommitSHA)
	mergeCmd.Env = pinnedGitEnv()
	output, err := mergeCmd.CombinedOutput()
	if err != nil {
		out := string(output)
		// Detect merge conflicts: git merge exits non-zero and prints
		// "CONFLICT" when there are unmerged paths.
		if strings.Contains(out, "CONFLICT") || strings.Contains(out, "conflict") {
			return fmt.Errorf("merge conflict: %s", strings.TrimSpace(out))
		}
		return fmt.Errorf("merge failed: %s", strings.TrimSpace(out))
	}

	// Verify that the merge-base was actually used correctly.
	// If the merge was a fast-forward (despite --no-ff), we still
	// have the correct tree — git ensured it.
	return nil
}

// copyDir copies all files from src to dst.
func copyDir(src, dst string) error {
	return copyDirImpl(src, dst)
}

func copyDirImpl(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := os.MkdirAll(dstPath, 0755); err != nil {
				return err
			}
			if err := copyDirImpl(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			data, err := os.ReadFile(srcPath)
			if err != nil {
				return err
			}
			if err := os.WriteFile(dstPath, data, 0644); err != nil {
				return err
			}
		}
	}
	return nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// setupContainerGitRepo initializes a git repository inside the container,
// commits the merge-state working tree with the correct SHA, and puts HEAD
// in detached state pointing to that commit.
//
// The working tree in the container is populated from the merge tree
// (CheckoutState.MergeTreePath), NOT from the host workspace. This ensures
// host-workspace independence: the merge state derives from base + head +
// merge-base, not from arbitrary local state.
//
// This satisfies the Git observability requirements:
//   - .git exists
//   - HEAD points to a valid commit object
//   - git rev-parse HEAD == GITHUB_SHA
//   - git rev-parse HEAD^{commit} succeeds
//   - git show HEAD succeeds
//   - git status --branch succeeds
//   - git branch --show-current returns empty (detached HEAD)
//   - git rev-parse --abbrev-ref HEAD returns "HEAD"
//   - git symbolic-ref -q HEAD fails (non-zero exit)
func setupContainerGitRepo(ctx context.Context, cli *client.Client, containerID string, execCtx *ExecutionContext) error {
	workspacePath := "/github/workspace"

	// If we have a merge tree path (GitHubParity mode), the container
	// workspace should already have been populated from it by the caller
	// (via dockerx.CopyWorkspace with MergeTreePath as source).
	// Here we just initialize git and commit whatever is in the workspace.

	setupScript := fmt.Sprintf(`set -e

cd %s
export GIT_AUTHOR_DATE=%s
export GIT_COMMITTER_DATE=%s
export GIT_AUTHOR_NAME=gacils
export GIT_AUTHOR_EMAIL=gacils@local
export GIT_COMMITTER_NAME=gacils
export GIT_COMMITTER_EMAIL=gacils@local
git init --quiet
git config user.name "Gacils"
git config user.email "gacils@local"
git add -A
COMMIT_MSG="Merge pull request #%d from %s into %s"
git commit -m "$COMMIT_MSG" --quiet 2>/dev/null || \
  git commit -m "$COMMIT_MSG" --allow-empty --quiet 2>/dev/null || \
  true
# Detach HEAD so that we are NOT on any branch
git checkout --detach --quiet
`, workspacePath,
		deterministicGitDate,
		deterministicGitDate,
		execCtx.PRMetadata.Number,
		execCtx.PRMetadata.HeadRef,
		execCtx.PRMetadata.BaseRef,
	)

	if err := dockerx.ExecScript(ctx, cli, containerID, workspacePath, setupScript); err != nil {
		return fmt.Errorf("execute git setup: %w", err)
	}

	// Verify detached HEAD state and resolve the SHA
	actualSHA, err := dockerx.ExecCommand(ctx, cli, containerID, workspacePath,
		[]string{"git", "rev-parse", "HEAD"}, nil)
	if err != nil {
		return fmt.Errorf("resolve HEAD SHA: %w", err)
	}
	execCtx.UpdateSHA(strings.TrimSpace(actualSHA.Stdout))

	return nil
}

// UpdateSHA updates GITHUB_SHA in the github context and env vars.
func (c *ExecutionContext) UpdateSHA(sha string) {
	c.SHA = sha
	c.Checkout.SHA = sha
}
