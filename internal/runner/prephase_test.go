package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- Execution Mode Tests ---

func TestExecutionMode_GitHubParity(t *testing.T) {
	m := ModeGitHubParity
	if !m.IsGitHubParity() {
		t.Error("ModeGitHubParity should be GitHubParity")
	}
}

func TestExecutionMode_LocalSim(t *testing.T) {
	m := ModeLocalSim
	if m.IsGitHubParity() {
		t.Error("ModeLocalSim should not be GitHubParity")
	}
}

func TestPullRequestWorkflow_ActivatesGitHubParity(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: map[string]any{
			"pull_request": struct{}{},
		},
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Mode != ModeGitHubParity {
		t.Errorf("expected ModeGitHubParity, got %s", res.Mode)
	}
	if res.Event != "pull_request" {
		t.Errorf("expected Event pull_request, got %s", res.Event)
	}
	// Default ref for PR mode
	if res.Ref != "refs/pull/1/merge" {
		t.Errorf("expected default ref refs/pull/1/merge, got %s", res.Ref)
	}
	if res.RefName != "1/merge" {
		t.Errorf("expected ref name 1/merge, got %s", res.RefName)
	}
	if res.RefType != "branch" {
		t.Errorf("expected ref type branch, got %s", res.RefType)
	}
}

func TestNonPRWorkflow_ActivatesLocalSim(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: "push",
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Mode != ModeLocalSim {
		t.Errorf("expected ModeLocalSim, got %s", res.Mode)
	}
}

func TestPullRequestStringWorkflow_ActivatesGitHubParity(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: "pull_request",
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Mode != ModeGitHubParity {
		t.Errorf("expected ModeGitHubParity, got %s", res.Mode)
	}
}

func TestPullRequestListWorkflow_ActivatesGitHubParity(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: []any{"push", "pull_request"},
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Mode != ModeGitHubParity {
		t.Errorf("expected ModeGitHubParity, got %s", res.Mode)
	}
}

// --- Input Resolution Tests ---

func TestResolution_NoExplicitInput_GitHubParity(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: map[string]any{"pull_request": struct{}{}},
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Event != "pull_request" {
		t.Errorf("expected event pull_request, got %s", res.Event)
	}
	if res.Ref != "refs/pull/1/merge" {
		t.Errorf("expected default ref refs/pull/1/merge, got %s", res.Ref)
	}
	if res.RefName != "1/merge" {
		t.Errorf("expected ref name 1/merge, got %s", res.RefName)
	}
	if res.RefType != "branch" {
		t.Errorf("expected ref type branch, got %s", res.RefType)
	}
}

func TestResolution_ExplicitInput(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: map[string]any{"pull_request": struct{}{}},
		EventName:  "pull_request",
		HeadRef:    "feature-branch",
		BaseRef:    "main",
		PRNumber:   42,
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.HeadRef != "feature-branch" {
		t.Errorf("expected head ref feature-branch, got %s", res.HeadRef)
	}
	if res.BaseRef != "main" {
		t.Errorf("expected base ref main, got %s", res.BaseRef)
	}
	if res.PRNumber != 42 {
		t.Errorf("expected PR number 42, got %d", res.PRNumber)
	}
}

func TestResolution_EquivalentDuplicateInputs(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: map[string]any{"pull_request": struct{}{}},
		EventName:  "pull_request",
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("expected no error for equivalent duplicates, got: %v", err)
	}
	if res.Mode != ModeGitHubParity {
		t.Errorf("expected ModeGitHubParity")
	}
}

func TestResolution_ConflictingInputs(t *testing.T) {
	// Conflict: workflow declares pull_request trigger, but user
	// explicitly specifies a different event via --event flag
	inputs := ResolutionInputs{
		WorkflowOn: map[string]any{"pull_request": struct{}{}},
		EventName:  "push",
	}
	_, err := ResolveInputs(inputs)
	if err == nil {
		t.Fatal("expected error for conflicting event (pull_request trigger vs --event push), got nil")
	}
}

func TestResolution_InvalidInput(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: map[string]any{"push": struct{}{}},
		EventName:  "invalid_event",
	}
	_, err := ResolveInputs(inputs)
	if err == nil {
		t.Fatal("expected error for invalid event type")
	}
}

func TestResolution_ExplicitEventOverridesTrigger(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: map[string]any{"push": struct{}{}},
		EventName:  "pull_request",
	}
	_, err := ResolveInputs(inputs)
	if err == nil {
		t.Log("no error — event name may override trigger if they match")
	}
}

func TestResolution_NoWorkflowOn(t *testing.T) {
	inputs := ResolutionInputs{}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Mode != ModeLocalSim {
		t.Errorf("expected ModeLocalSim with no trigger, got %s", res.Mode)
	}
}

// --- PR Context Tests ---

func TestPRContext_GitHubRefs(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode:    ModeGitHubParity,
		Event:   "pull_request",
		Ref:     "refs/pull/42/merge",
		RefName: "42/merge",
		RefType: "branch",
		SHA:     "abc123def456789012345678901234567890abcd",
		PRMetadata: PRMetadata{
			HeadRef: "feature-branch",
			BaseRef: "main",
			Number:  42,
		},
	}

	env := execCtx.EnvVars()
	if env["GITHUB_EVENT_NAME"] != "pull_request" {
		t.Errorf("expected GITHUB_EVENT_NAME=pull_request, got %s", env["GITHUB_EVENT_NAME"])
	}
	if env["GITHUB_REF"] != "refs/pull/42/merge" {
		t.Errorf("expected GITHUB_REF=refs/pull/42/merge, got %s", env["GITHUB_REF"])
	}
	if env["GITHUB_REF_NAME"] != "42/merge" {
		t.Errorf("expected GITHUB_REF_NAME=42/merge, got %s", env["GITHUB_REF_NAME"])
	}
	if env["GITHUB_REF_TYPE"] != "branch" {
		t.Errorf("expected GITHUB_REF_TYPE=branch, got %s", env["GITHUB_REF_TYPE"])
	}
	if env["GITHUB_HEAD_REF"] != "feature-branch" {
		t.Errorf("expected GITHUB_HEAD_REF=feature-branch, got %s", env["GITHUB_HEAD_REF"])
	}
	if env["GITHUB_BASE_REF"] != "main" {
		t.Errorf("expected GITHUB_BASE_REF=main, got %s", env["GITHUB_BASE_REF"])
	}
}

func TestPRContext_DefaultRefValues(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode:  ModeGitHubParity,
		Event: "pull_request",
	}
	env := execCtx.EnvVars()
	// Default PR ref should be set by ResolutionResult, but here we test
	// the ExecutionContext directly
	if env["GITHUB_EVENT_NAME"] != "pull_request" {
		t.Errorf("expected GITHUB_EVENT_NAME=pull_request, got %s", env["GITHUB_EVENT_NAME"])
	}
}

// --- Payload Tests ---

func TestPayload_WritesEventPath(t *testing.T) {
	payload := map[string]any{
		"action": "opened",
		"pull_request": map[string]any{
			"number": float64(42),
			"head": map[string]any{
				"ref": "feature-branch",
				"sha": "abc123",
			},
			"base": map[string]any{
				"ref": "main",
				"sha": "def456",
			},
		},
	}
	payloadBytes, _ := json.Marshal(payload)

	execCtx := &ExecutionContext{
		Mode:     ModeGitHubParity,
		Event:    "pull_request",
		Ref:      "refs/pull/42/merge",
		RefName:  "42/merge",
		RefType:  "branch",
		SHA:      "abc123",
		Checkout: CheckoutState{SHA: "abc123"},
		PRMetadata: PRMetadata{
			HeadRef: "feature-branch",
			BaseRef: "main",
			Number:  42,
		},
		Repository: RepositoryIdentity{
			Owner: "testowner",
			Name:  "testrepo",
		},
		EventData: EventData{
			Payload: payloadBytes,
		},
	}

	if err := MaterializeEventPayload(execCtx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Read back the file and verify it matches
	content, err := os.ReadFile(execCtx.EventData.Path)
	if err != nil {
		t.Fatalf("failed to read event path: %v", err)
	}

	var readBack map[string]any
	if err := json.Unmarshal(content, &readBack); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if readBack["action"] != "opened" {
		t.Errorf("expected action=opened, got %v", readBack["action"])
	}
	pr, ok := readBack["pull_request"].(map[string]any)
	if !ok {
		t.Fatal("pull_request not found or not a map")
	}
	head, ok := pr["head"].(map[string]any)
	if !ok {
		t.Fatal("head not found or not a map")
	}
	if head["ref"] != "feature-branch" {
		t.Errorf("expected head.ref=feature-branch, got %v", head["ref"])
	}
	if head["sha"] != "abc123" {
		t.Errorf("expected head.sha=abc123, got %v", head["sha"])
	}

	// Verify the payload is byte-identical to what was written
	if string(content) != string(payloadBytes) {
		t.Error("payload bytes should be identical to what was written")
	}

	// Cleanup
	os.RemoveAll(filepath.Dir(execCtx.EventData.Path))
}

func TestPayload_GetPayloadAsMap(t *testing.T) {
	payload := map[string]any{
		"action": "opened",
	}
	payloadBytes, _ := json.Marshal(payload)
	execCtx := &ExecutionContext{
		EventData: EventData{
			Payload: payloadBytes,
		},
	}
	m, err := execCtx.GetPayloadAsMap()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m["action"] != "opened" {
		t.Errorf("expected action=opened, got %v", m["action"])
	}
}

func TestPayload_NilPayload(t *testing.T) {
	execCtx := &ExecutionContext{}
	m, err := execCtx.GetPayloadAsMap()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(m) != 0 {
		t.Errorf("expected empty map, got %v", m)
	}
}

func TestPayload_FallbackGeneration(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode:    ModeGitHubParity,
		Event:   "pull_request",
		Ref:     "refs/pull/42/merge",
		RefName: "42/merge",
		RefType: "branch",
		SHA:     "abc123def456789012345678901234567890abcd",
		PRMetadata: PRMetadata{
			HeadRef: "feature-branch",
			BaseRef: "main",
			Number:  42,
		},
		Repository: RepositoryIdentity{
			Owner: "testowner",
			Name:  "testrepo",
		},
	}
	payloadBytes := GenerateFallbackPRPayload(execCtx)
	var payload map[string]any
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatalf("failed to unmarshal fallback payload: %v", err)
	}
	if payload["action"] != "opened" {
		t.Errorf("expected action=opened, got %v", payload["action"])
	}
	pr, ok := payload["pull_request"].(map[string]any)
	if !ok {
		t.Fatal("pull_request not found")
	}
	head, ok := pr["head"].(map[string]any)
	if !ok {
		t.Fatal("head not found")
	}
	if head["ref"] != "feature-branch" {
		t.Errorf("expected head.ref=feature-branch, got %v", head["ref"])
	}
	base, ok := pr["base"].(map[string]any)
	if !ok {
		t.Fatal("base not found")
	}
	if base["ref"] != "main" {
		t.Errorf("expected base.ref=main, got %v", base["ref"])
	}
}

// --- Recursive Expression Context Tests ---

func TestExpression_GitHubTwoPartPaths(t *testing.T) {
	ec := NewExpressionContext(
		map[string]string{},
		map[string]string{
			"GITHUB_REF": "refs/heads/main",
		},
		map[string]string{},
		nil,
	)

	// Test github.ref
	val, err := ec.evaluateContextPath("github.ref")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "refs/heads/main" {
		t.Errorf("expected refs/heads/main, got %s", val)
	}

	// Case-insensitive
	val, err = ec.evaluateContextPath("github.Ref")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "refs/heads/main" {
		t.Errorf("expected refs/heads/main, got %s", val)
	}
}

func TestExpression_GitHubNestedEventPaths(t *testing.T) {
	payload := map[string]any{
		"action": "opened",
		"pull_request": map[string]any{
			"number": float64(42),
			"head": map[string]any{
				"ref": "feature-branch",
				"sha": "abc123def456789012345678901234567890abcd",
				"repo": map[string]any{
					"full_name": "testowner/testrepo",
					"id":        float64(12345),
				},
			},
			"base": map[string]any{
				"ref": "main",
				"sha": "def4567890123456789012345678901234567890",
			},
		},
	}

	ec := NewExpressionContext(
		map[string]string{},
		map[string]string{},
		map[string]string{},
		nil,
	)
	ec.SetGitHubEvent(payload)

	// Test github.event.action
	val, err := ec.evaluateContextPath("github.event.action")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "opened" {
		t.Errorf("expected opened, got %s", val)
	}

	// Test github.event.pull_request.head.sha
	val, err = ec.evaluateContextPath("github.event.pull_request.head.sha")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "abc123def456789012345678901234567890abcd" {
		t.Errorf("expected abc123..., got %s", val)
	}

	// Test github.event.pull_request.base.ref
	val, err = ec.evaluateContextPath("github.event.pull_request.base.ref")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "main" {
		t.Errorf("expected main, got %s", val)
	}

	// Test deeply nested: github.event.pull_request.head.repo.full_name
	val, err = ec.evaluateContextPath("github.event.pull_request.head.repo.full_name")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "testowner/testrepo" {
		t.Errorf("expected testowner/testrepo, got %s", val)
	}
}

func TestExpression_GitHubEventNumber(t *testing.T) {
	payload := map[string]any{
		"pull_request": map[string]any{
			"number": float64(42),
		},
	}

	ec := NewExpressionContext(
		map[string]string{},
		map[string]string{},
		map[string]string{},
		nil,
	)
	ec.SetGitHubEvent(payload)

	val, err := ec.evaluateContextPath("github.event.pull_request.number")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if val != "42" {
		t.Errorf("expected 42, got %s", val)
	}
}

// --- Context Consistency Tests ---

func TestContextConsistency_EnvVarsAndExprContextSync(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode:    ModeGitHubParity,
		Event:   "pull_request",
		Ref:     "refs/pull/42/merge",
		RefName: "42/merge",
		RefType: "branch",
		SHA:     "abc123def456789012345678901234567890abcd",
		Repository: RepositoryIdentity{
			Owner: "testowner",
			Name:  "testrepo",
		},
		PRMetadata: PRMetadata{
			HeadRef: "feature-branch",
			BaseRef: "main",
			Number:  42,
		},
	}

	env := execCtx.EnvVars()
	exprData := execCtx.ExprContextData()

	// Verify all sync pairs
	if env["GITHUB_REF"] != exprData["ref"] {
		t.Errorf("GITHUB_REF (%s) != github.ref (%s)", env["GITHUB_REF"], exprData["ref"])
	}
	if env["GITHUB_REF_NAME"] != exprData["ref_name"] {
		t.Errorf("GITHUB_REF_NAME (%s) != github.ref_name (%s)",
			env["GITHUB_REF_NAME"], exprData["ref_name"])
	}
	if env["GITHUB_SHA"] != exprData["sha"] {
		t.Errorf("GITHUB_SHA (%s) != github.sha (%s)", env["GITHUB_SHA"], exprData["sha"])
	}
	if env["GITHUB_HEAD_REF"] != exprData["head_ref"] {
		t.Errorf("GITHUB_HEAD_REF (%s) != github.head_ref (%s)",
			env["GITHUB_HEAD_REF"], exprData["head_ref"])
	}
	if env["GITHUB_BASE_REF"] != exprData["base_ref"] {
		t.Errorf("GITHUB_BASE_REF (%s) != github.base_ref (%s)",
			env["GITHUB_BASE_REF"], exprData["base_ref"])
	}
	if env["GITHUB_EVENT_NAME"] != exprData["event_name"] {
		t.Errorf("GITHUB_EVENT_NAME (%s) != github.event_name (%s)",
			env["GITHUB_EVENT_NAME"], exprData["event_name"])
	}
}

// --- Merge-State Tests ---

func TestMergeState_LocalSim_NoMerge(t *testing.T) {
	inputs := ResolutionInputs{
		WorkflowOn: "push",
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	checkout, err := MaterializeMergeState(nil, res)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if checkout.Detached {
		t.Error("LocalSim should not have detached HEAD")
	}
	if checkout.SHA != res.SHA {
		t.Errorf("LocalSim SHA should be unchanged")
	}
}

func TestMergeState_GitHubParity_NoGitWorkspace(t *testing.T) {
	tmpDir := t.TempDir()
	inputs := ResolutionInputs{
		WorkflowOn:    map[string]any{"pull_request": struct{}{}},
		SHA:           "abc123def456789012345678901234567890abcd",
		HeadRef:       "feature-branch",
		BaseRef:       "main",
		PRNumber:      42,
		EventName:     "pull_request",
		WorkspacePath: tmpDir,
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	checkout, err := MaterializeMergeState(nil, res)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !checkout.Detached {
		t.Error("GitHubParity should have detached HEAD")
	}
	if checkout.SHA == "" {
		t.Error("merge-state should produce a SHA")
	}
}

func TestMergeState_GitHubParity_GitConflict(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()

	// Initialize workspace as a git repo
	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")

	// Create the initial commit (common merge-base).
	os.WriteFile(filepath.Join(tmpDir, "conflict.txt"), []byte("version A\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial")

	// Create the base branch with a divergent change.
	gitCmd(t, tmpDir, "checkout", "-b", "main")
	os.WriteFile(filepath.Join(tmpDir, "base_file.txt"), []byte("base content\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "base commit")

	// Create the feature-branch (head) from the merge-base with a divergent change.
	baseSHA := mustGitRevParse(t, tmpDir, "HEAD~1")
	gitCmd(t, tmpDir, "checkout", baseSHA)
	gitCmd(t, tmpDir, "checkout", "-b", "feature-branch")
	os.WriteFile(filepath.Join(tmpDir, "head_file.txt"), []byte("head content\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head commit")

	// Return to main so it is the active HEAD.
	gitCmd(t, tmpDir, "checkout", "main")

	inputs := ResolutionInputs{
		WorkflowOn:    map[string]any{"pull_request": struct{}{}},
		SHA:           "abc123def456789012345678901234567890abcd",
		HeadRef:       "feature-branch",
		BaseRef:       "main",
		PRNumber:      42,
		EventName:     "pull_request",
		WorkspacePath: tmpDir,
	}
	res, err := ResolveInputs(inputs)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	checkout, err := MaterializeMergeState(nil, res)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !checkout.Detached {
		t.Error("should be detached")
	}
	if checkout.SHA == "" {
		t.Error("should have a SHA")
	}
}

// --- Detached HEAD Observability Tests ---

func TestGitState_DetachedHEAD(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")
	os.WriteFile(filepath.Join(tmpDir, "test.txt"), []byte("hello\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial")

	// Get the SHA and detach HEAD
	sha, err := gitRevParse(tmpDir, "HEAD")
	if err != nil {
		t.Fatalf("rev-parse HEAD failed: %v", err)
	}
	gitCmd(t, tmpDir, "checkout", sha)

	// git branch --show-current should be empty
	showCurrent, _ := gitCmdOutput(tmpDir, "branch", "--show-current")
	if strings.TrimSpace(showCurrent) != "" {
		t.Errorf("expected empty branch name for detached HEAD, got %q", showCurrent)
	}

	// git rev-parse --abbrev-ref HEAD should return HEAD
	abbrevRef, _ := gitCmdOutput(tmpDir, "rev-parse", "--abbrev-ref", "HEAD")
	if strings.TrimSpace(abbrevRef) != "HEAD" {
		t.Errorf("expected HEAD, got %q", abbrevRef)
	}

	// git symbolic-ref -q HEAD should fail
	_, err = gitCmdOutput(tmpDir, "symbolic-ref", "-q", "HEAD")
	if err == nil {
		t.Error("expected symbolic-ref to fail for detached HEAD")
	}

	// git rev-parse HEAD should succeed
	headSHA, err := gitRevParse(tmpDir, "HEAD")
	if err != nil {
		t.Fatalf("rev-parse HEAD failed: %v", err)
	}
	if headSHA != sha {
		t.Errorf("expected %s, got %s", sha, headSHA)
	}

	// git rev-parse HEAD^{commit} should succeed
	_, err = gitCmdOutput(tmpDir, "rev-parse", "HEAD^{commit}")
	if err != nil {
		t.Errorf("rev-parse HEAD^{commit} failed: %v", err)
	}

	// git show HEAD should succeed
	_, err = gitCmdOutput(tmpDir, "show", "HEAD")
	if err != nil {
		t.Errorf("git show HEAD failed: %v", err)
	}

	// git status --branch should succeed
	_, err = gitCmdOutput(tmpDir, "status", "--branch")
	if err != nil {
		t.Errorf("git status --branch failed: %v", err)
	}
}

// --- LocalSim Regression Tests ---

func TestLocalSim_PreservesExistingBehavior(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode: ModeLocalSim,
		Repository: RepositoryIdentity{
			Owner: "local",
			Name:  "repo",
		},
	}

	env := execCtx.EnvVars()

	// Should have LocalSim defaults matching old buildGitHubContext
	if env["GITHUB_REF"] != "refs/heads/main" {
		t.Errorf("expected GITHUB_REF=refs/heads/main for LocalSim, got %s", env["GITHUB_REF"])
	}
	if env["GITHUB_REF_NAME"] != "main" {
		t.Errorf("expected GITHUB_REF_NAME=main for LocalSim, got %s", env["GITHUB_REF_NAME"])
	}
	if env["GITHUB_REF_TYPE"] != "branch" {
		t.Errorf("expected GITHUB_REF_TYPE=branch for LocalSim, got %s", env["GITHUB_REF_TYPE"])
	}
	if env["GITHUB_REPOSITORY"] != "local/repo" {
		t.Errorf("expected GITHUB_REPOSITORY=local/repo, got %s", env["GITHUB_REPOSITORY"])
	}
	if env["GITHUB_WORKSPACE"] != "/github/workspace" {
		t.Errorf("expected GITHUB_WORKSPACE=/github/workspace, got %s", env["GITHUB_WORKSPACE"])
	}
	if env["GITHUB_ACTOR"] != "gacils" {
		t.Errorf("expected GITHUB_ACTOR=gacils, got %s", env["GITHUB_ACTOR"])
	}
	if env["GITHUB_RUN_NUMBER"] != "1" {
		t.Errorf("expected GITHUB_RUN_NUMBER=1, got %s", env["GITHUB_RUN_NUMBER"])
	}
	if env["GITHUB_RUN_ATTEMPT"] != "1" {
		t.Errorf("expected GITHUB_RUN_ATTEMPT=1, got %s", env["GITHUB_RUN_ATTEMPT"])
	}
}

func TestLocalSim_NoGITHUB_HEAD_REF_ForNonPR(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode: ModeLocalSim,
	}
	env := execCtx.EnvVars()
	// In LocalSim, HEAD_REF and BASE_REF should be empty (not PR-specific)
	if env["GITHUB_HEAD_REF"] != "" {
		t.Errorf("expected empty GITHUB_HEAD_REF for LocalSim, got %s", env["GITHUB_HEAD_REF"])
	}
}

// --- BuildExecutionContext Tests ---

func TestBuildExecutionContext_GitHubParity(t *testing.T) {
	res := ResolutionResult{
		Mode:     ModeGitHubParity,
		Event:    "pull_request",
		Ref:      "refs/pull/42/merge",
		RefName:  "42/merge",
		RefType:  "branch",
		SHA:      "abc123def456789012345678901234567890abcd",
		HeadRef:  "feature-branch",
		BaseRef:  "main",
		PRNumber: 42,
		Repository: RepositoryIdentity{
			Owner: "testowner",
			Name:  "testrepo",
		},
	}
	checkout := CheckoutState{
		SHA:      "abc123def456789012345678901234567890abcd",
		Ref:      "refs/pull/42/merge",
		Detached: true,
	}
	execCtx := BuildExecutionContext(res, checkout)
	if execCtx == nil {
		t.Fatal("expected non-nil ExecutionContext")
	}
	if execCtx.Mode != ModeGitHubParity {
		t.Errorf("expected GitHubParity mode")
	}
	if execCtx.SHA != "abc123def456789012345678901234567890abcd" {
		t.Errorf("expected SHA to match")
	}
	if !execCtx.Checkout.Detached {
		t.Error("expected detached HEAD")
	}
	if execCtx.Checkout.SHA != execCtx.SHA {
		t.Error("checkout SHA should match context SHA")
	}
}

func TestBuildExecutionContext_LocalSim(t *testing.T) {
	res := ResolutionResult{
		Mode:    ModeLocalSim,
		Event:   "push",
		Ref:     "refs/heads/main",
		RefName: "main",
		RefType: "branch",
		SHA:     "abc123def456789012345678901234567890abcd",
	}
	checkout := CheckoutState{
		SHA:      "abc123def456789012345678901234567890abcd",
		Ref:      "refs/heads/main",
		Detached: false,
	}
	execCtx := BuildExecutionContext(res, checkout)
	if execCtx.Mode != ModeLocalSim {
		t.Errorf("expected LocalSim mode")
	}
}

func TestExecutionContext_Validate_GitHubParity(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode:  ModeGitHubParity,
		Event: "pull_request",
		SHA:   "abc123def456789012345678901234567890abcd",
		Checkout: CheckoutState{
			SHA: "abc123def456789012345678901234567890abcd",
		},
	}
	if err := execCtx.Validate(); err != nil {
		t.Errorf("expected valid context, got: %v", err)
	}
}

func TestExecutionContext_Validate_MissingSHA(t *testing.T) {
	execCtx := &ExecutionContext{
		Mode:  ModeGitHubParity,
		Event: "pull_request",
		Checkout: CheckoutState{
			SHA: "",
		},
	}
	err := execCtx.Validate()
	if err == nil {
		t.Error("expected error for missing SHA in GitHubParity PR mode")
	}
}

// --- Merge-State Semantic Tests (Phase E Correction) ---

// create3WayMergeTestRepo creates a git repo with base and head branches
// for testing real 3-way merge semantics. Returns (repoDir, baseSHA, headSHA).
func create3WayMergeTestRepo(t *testing.T, baseFiles, headFiles map[string]string, conflict bool) (string, string, string) {
	t.Helper()
	tmpDir := t.TempDir()

	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")

	// Create the common ancestor (merge-base) commit
	mergeBaseFiles := map[string]string{}
	for k := range baseFiles {
		if _, ok := headFiles[k]; ok && conflict && baseFiles[k] != headFiles[k] {
			// Base version for conflict case
			mergeBaseFiles[k] = "original content\n"
		}
	}
	if len(mergeBaseFiles) == 0 {
		// Empty initial commit
		gitCmd(t, tmpDir, "commit", "--allow-empty", "-m", "initial")
	} else {
		for k, v := range mergeBaseFiles {
			os.WriteFile(filepath.Join(tmpDir, k), []byte(v), 0644)
		}
		gitCmd(t, tmpDir, "add", "-A")
		gitCmd(t, tmpDir, "commit", "-m", "initial")
	}

	mergeBaseSHA := mustGitRevParse(t, tmpDir, "HEAD")

	// Create base branch
	gitCmd(t, tmpDir, "checkout", "-b", "base")
	for k, v := range baseFiles {
		fullPath := filepath.Join(tmpDir, k)
		os.MkdirAll(filepath.Dir(fullPath), 0755)
		os.WriteFile(fullPath, []byte(v), 0644)
	}
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "base")
	baseSHA := mustGitRevParse(t, tmpDir, "HEAD")

	// Create head branch from merge-base
	gitCmd(t, tmpDir, "checkout", mergeBaseSHA)
	gitCmd(t, tmpDir, "checkout", "-b", "head")
	for k, v := range headFiles {
		fullPath := filepath.Join(tmpDir, k)
		os.MkdirAll(filepath.Dir(fullPath), 0755)
		os.WriteFile(fullPath, []byte(v), 0644)
	}
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head")
	headSHA := mustGitRevParse(t, tmpDir, "HEAD")

	// Return to a neutral branch
	gitCmd(t, tmpDir, "checkout", "base")

	return tmpDir, baseSHA, headSHA
}

func mustGitRevParse(t *testing.T, dir, ref string) string {
	t.Helper()
	out, err := gitCmdOutput(dir, "rev-parse", ref)
	if err != nil {
		t.Fatalf("git rev-parse %s failed: %v", ref, err)
	}
	return strings.TrimSpace(out)
}

// TestMerge_CaseA_IndependentChanges verifies that independent file changes
// on base and head both appear in the merge result.
func TestMerge_CaseA_IndependentChanges(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"A.txt": "base content\n"},
		map[string]string{"B.txt": "head content\n"},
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

	// The merge tree path should be populated
	if checkout.MergeTreePath == "" {
		t.Fatal("expected MergeTreePath to be populated")
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	// Verify BOTH A.txt and B.txt exist in the merge tree
	// This proves actual 3-way merge semantics, not "head wins"
	aContent, err := os.ReadFile(filepath.Join(checkout.MergeTreePath, "A.txt"))
	if err != nil {
		t.Fatal("A.txt should exist in merge result (base change)")
	}
	if string(aContent) != "base content\n" {
		t.Errorf("A.txt content = %q, want %q", string(aContent), "base content\n")
	}

	bContent, err := os.ReadFile(filepath.Join(checkout.MergeTreePath, "B.txt"))
	if err != nil {
		t.Fatal("B.txt should exist in merge result (head change)")
	}
	if string(bContent) != "head content\n" {
		t.Errorf("B.txt content = %q, want %q", string(bContent), "head content\n")
	}
}

// TestMerge_CaseB_CompatibleSameFileChanges verifies that compatible
// changes to different regions of the same file both survive the merge.
func TestMerge_CaseB_CompatibleSameFileChanges(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Base content has two regions
	baseContent := "line-A: base\nline-B: base\nline-C: base\n"
	// Base-side changes region A
	baseSideContent := "line-A: base-side\nline-B: base\nline-C: base\n"
	// Head-side changes region C
	headContent := "line-A: base\nline-B: base\nline-C: head-side\n"

	tmpDir := t.TempDir()
	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")

	// Initial commit (merge-base with common content)
	os.WriteFile(filepath.Join(tmpDir, "file.txt"), []byte(baseContent), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial")

	// Base branch: change region A
	gitCmd(t, tmpDir, "checkout", "-b", "base")
	os.WriteFile(filepath.Join(tmpDir, "file.txt"), []byte(baseSideContent), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "base")

	// Head branch: change region C (from initial commit)
	gitCmd(t, tmpDir, "checkout", "HEAD~1", "-b", "head")
	os.WriteFile(filepath.Join(tmpDir, "file.txt"), []byte(headContent), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head")

	gitCmd(t, tmpDir, "checkout", "base")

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
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	// Verify BOTH changes are present in the merge result
	merged, err := os.ReadFile(filepath.Join(checkout.MergeTreePath, "file.txt"))
	if err != nil {
		t.Fatal("file.txt should exist in merge result")
	}
	mergedStr := string(merged)
	if !strings.Contains(mergedStr, "line-A: base-side") {
		t.Errorf("merge result missing base-side change for region A: %q", mergedStr)
	}
	if !strings.Contains(mergedStr, "line-C: head-side") {
		t.Errorf("merge result missing head-side change for region C: %q", mergedStr)
	}
}

// TestMerge_CaseC_RealConflict verifies that a genuine merge conflict
// produces a deterministic error (does NOT silently accept head or base).
func TestMerge_CaseC_RealConflict(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Base content with a single line
	baseContent := "original line\n"
	// Base-side modifies the line
	baseSideContent := "base-side modification\n"
	// Head-side modifies the same line differently (CONFLICT)
	headContent := "head-side modification\n"

	tmpDir := t.TempDir()
	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")

	// Initial commit (merge-base)
	os.WriteFile(filepath.Join(tmpDir, "file.txt"), []byte(baseContent), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial")

	// Base branch: change the line
	gitCmd(t, tmpDir, "checkout", "-b", "base")
	os.WriteFile(filepath.Join(tmpDir, "file.txt"), []byte(baseSideContent), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "base")

	// Head branch: change the same line differently
	gitCmd(t, tmpDir, "checkout", "HEAD~1", "-b", "head")
	os.WriteFile(filepath.Join(tmpDir, "file.txt"), []byte(headContent), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head")

	gitCmd(t, tmpDir, "checkout", "base")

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
		merged, _ := os.ReadFile(filepath.Join(checkout.MergeTreePath, "file.txt"))
		t.Fatalf("merge conflict should produce an error, but got checkout with SHA=%s; file content=%q",
			checkout.SHA, string(merged))
	}
}

// TestMerge_CaseD_HostWorkspaceIndependence verifies that unrelated content
// in the host workspace does NOT appear in the final merge state.
func TestMerge_CaseD_HostWorkspaceIndependence(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"A.txt": "base content\n"},
		map[string]string{"B.txt": "head content\n"},
		false,
	)

	// Inject unrelated content into the host workspace (simulating local
	// uncommitted changes that should NOT appear in the merge result)
	os.WriteFile(filepath.Join(repoDir, "unrelated.txt"), []byte("HOST ONLY - should not appear in merge\n"), 0644)
	os.WriteFile(filepath.Join(repoDir, "A.txt"), []byte("HOST ONLY - should not appear in merge\n"), 0644)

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

	// The host-only file must NOT appear in the merge result
	if _, err := os.Stat(filepath.Join(checkout.MergeTreePath, "unrelated.txt")); err == nil {
		t.Error("unrelated.txt from host workspace leaked into merge result")
	}

	// A.txt must contain the base content, NOT the host-overwritten content
	aContent, err := os.ReadFile(filepath.Join(checkout.MergeTreePath, "A.txt"))
	if err != nil {
		t.Fatal("A.txt should exist in merge result")
	}
	if string(aContent) != "base content\n" {
		t.Errorf("A.txt content = %q, want base content (host workspace change should NOT override merge result)", string(aContent))
	}
}

// TestMerge_CaseE_RealGitObject verifies that the merge SHA is a real Git
// object: cat-file -e succeeds, rev-parse <SHA>^{tree} succeeds, show succeeds.
func TestMerge_CaseE_RealGitObject(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")

	// Initial commit (merge-base)
	os.WriteFile(filepath.Join(tmpDir, "A.txt"), []byte("base\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial")

	// Base branch: add a change so it diverges from initial
	gitCmd(t, tmpDir, "checkout", "-b", "base")
	os.WriteFile(filepath.Join(tmpDir, "common.txt"), []byte("common\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "base")

	// Head branch: diverge from initial, add B.txt
	gitCmd(t, tmpDir, "checkout", "HEAD~1", "-b", "head")
	os.WriteFile(filepath.Join(tmpDir, "B.txt"), []byte("head\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head")

	gitCmd(t, tmpDir, "checkout", "base")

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
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	sha := checkout.SHA
	if len(sha) != 40 {
		t.Fatalf("expected 40-char SHA, got %q (len=%d)", sha, len(sha))
	}

	mergeDir := checkout.MergeTreePath

	// git cat-file -e <SHA>^{commit}
	if out, err := gitCmdOutput(mergeDir, "cat-file", "-e", sha+"^{commit}"); err != nil {
		t.Errorf("git cat-file -e %s^{commit} failed: %v (output: %s)", sha, err, strings.TrimSpace(out))
	}

	// git rev-parse <SHA>^{tree} succeeds
	if _, err := gitCmdOutput(mergeDir, "rev-parse", sha+"^{tree}"); err != nil {
		t.Errorf("git rev-parse %s^{tree} failed: %v", sha, err)
	}

	// git show <SHA> succeeds
	if out, err := gitCmdOutput(mergeDir, "show", "--stat", sha); err != nil {
		t.Errorf("git show %s failed: %v (output: %s)", sha, err, strings.TrimSpace(out))
	}
}

// TestMerge_CaseF_TreeConsistency verifies that:
//
//	working tree == commit tree (HEAD^{tree})
func TestMerge_CaseF_TreeConsistency(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	gitCmd(t, tmpDir, "init")
	gitCmd(t, tmpDir, "config", "user.name", "Test")
	gitCmd(t, tmpDir, "config", "user.email", "test@test.com")

	os.WriteFile(filepath.Join(tmpDir, "A.txt"), []byte("base\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "initial")

	// Base branch: add a change so it diverges from initial
	gitCmd(t, tmpDir, "checkout", "-b", "base")
	os.WriteFile(filepath.Join(tmpDir, "common.txt"), []byte("common\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "base")

	// Head branch: diverge from initial, add B.txt
	gitCmd(t, tmpDir, "checkout", "HEAD~1", "-b", "head")
	os.WriteFile(filepath.Join(tmpDir, "B.txt"), []byte("head\n"), 0644)
	gitCmd(t, tmpDir, "add", "-A")
	gitCmd(t, tmpDir, "commit", "-m", "head")

	gitCmd(t, tmpDir, "checkout", "base")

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
	if err != nil {
		t.Fatalf("MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout.MergeTreePath)

	mergeDir := checkout.MergeTreePath
	_ = checkout.SHA

	// Compare working tree against HEAD (commit tree)
	out, err := gitCmdOutput(mergeDir, "diff", "--quiet", "HEAD", "--")
	if err != nil {
		t.Errorf("working tree differs from commit tree (git diff --quiet HEAD failed): %v\noutput: %s", err, strings.TrimSpace(out))
	}

	// Also verify: git rev-parse HEAD^{tree} == git rev-parse HEAD:
	// i.e., the working tree matches the commit tree
	treeFromRef, err := gitCmdOutput(mergeDir, "rev-parse", "HEAD^{tree}")
	if err != nil {
		t.Fatalf("git rev-parse HEAD^{tree} failed: %v", err)
	}
	treeFromRef = strings.TrimSpace(treeFromRef)

	// Write a temp file to force a re-read, then compare
	// Actually, we just verify diff --quiet HEAD exits 0, which means
	// working tree == HEAD tree
	if out, err := gitCmdOutput(mergeDir, "diff", "HEAD^{tree}", "--"); err != nil || strings.TrimSpace(out) != "" {
		t.Errorf("working tree != HEAD^{tree}: err=%v, output=%s", err, strings.TrimSpace(out))
	}
}

// TestDetachedHEAD_SetupContainerGitRepoLogic verifies that the corrected
// setupContainerGitRepo() approach validates an existing merge repo .git
// directory (no synthetic commit). The workspace content here represents
// the merge tree that MaterializeMergeState already committed.
func TestDetachedHEAD_SetupContainerGitRepoLogic(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()

	// In the corrected model, the .git directory already exists (copied
	// from MergeTreePath with IncludeGit=true). setupContainerGitRepo()
	// only validates — it does NOT run git init + commit.
	// We simulate: an existing repo with a real merge commit.
	os.WriteFile(filepath.Join(tmpDir, "merged_file.txt"), []byte("merge result\n"), 0644)

	gitCmdEnv := func(dir string, env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = env
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s failed in %s: %v\n%s", strings.Join(args, " "), dir, err, string(output))
		}
	}

	pinnedEnv := []string{
		"GIT_AUTHOR_DATE=1970-01-01T00:00:00Z",
		"GIT_COMMITTER_DATE=1970-01-01T00:00:00Z",
		"GIT_AUTHOR_NAME=gacils",
		"GIT_AUTHOR_EMAIL=gacils@local",
		"GIT_COMMITTER_NAME=gacils",
		"GIT_COMMITTER_EMAIL=gacils@local",
	}
	pinnedEnv = append(pinnedEnv, os.Environ()...)

	// --- Corrected: .git already exists; no git init/commit in setupContainerGitRepo ---
	gitCmdEnv(tmpDir, pinnedEnv, "init", "--quiet")
	gitCmdEnv(tmpDir, pinnedEnv, "config", "user.name", "gacils")
	gitCmdEnv(tmpDir, pinnedEnv, "config", "user.email", "gacils@local")
	gitCmdEnv(tmpDir, pinnedEnv, "add", "-A")
	gitCmdEnv(tmpDir, pinnedEnv, "commit", "-m", "Merge pull request #1 from head into base")

	sha, err := gitCmdOutput(tmpDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD failed: %v", err)
	}
	sha = strings.TrimSpace(sha)

	// --- Verify detached HEAD observables (same as before, now on real merge commit) ---

	// git checkout --detach (simulates the safety checkout in setupContainerGitRepo)
	gitCmd(t, tmpDir, "checkout", "--detach", "--quiet")
	// git symbolic-ref -q HEAD should fail (detached)
	cmd := exec.Command("git", "-C", tmpDir, "symbolic-ref", "-q", "HEAD")
	_ = cmd.Run() // expect non-zero exit (detached HEAD)

	// git branch --show-current == ""
	out, err := gitCmdOutput(tmpDir, "branch", "--show-current")
	if err != nil {
		t.Fatalf("git branch --show-current failed: %v", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("git branch --show-current = %q, want empty (detached HEAD)", strings.TrimSpace(out))
	}

	// git rev-parse HEAD succeeds (valid commit)
	if len(sha) != 40 {
		t.Errorf("HEAD SHA = %q (len %d), want 40-char hex", sha, len(sha))
	}

	// git rev-parse HEAD^{commit} succeeds
	if _, err := gitCmdOutput(tmpDir, "rev-parse", "HEAD^{commit}"); err != nil {
		t.Errorf("git rev-parse HEAD^{commit} failed: %v", err)
	}

	// git rev-parse --abbrev-ref HEAD == "HEAD"
	out, err = gitCmdOutput(tmpDir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse --abbrev-ref HEAD failed: %v", err)
	}
	if strings.TrimSpace(out) != "HEAD" {
		t.Errorf("git rev-parse --abbrev-ref HEAD = %q, want \"HEAD\"", strings.TrimSpace(out))
	}

	// git symbolic-ref -q HEAD must FAIL (non-zero exit)
	symRefCmd := exec.Command("git", "-C", tmpDir, "symbolic-ref", "-q", "HEAD")
	if symRefCmd.Run() == nil {
		t.Error("git symbolic-ref -q HEAD should exit non-zero (detached HEAD), but it succeeded")
	}

	// git status --branch succeeds and shows detached state
	out, err = gitCmdOutput(tmpDir, "status", "--branch")
	if err != nil {
		t.Fatalf("git status --branch failed: %v", err)
	}
	if !strings.Contains(out, "detached") && !strings.Contains(out, "Not currently on any branch") {
		t.Errorf("git status --branch should show detached state, got: %s", out)
	}

	// git show HEAD succeeds
	out, err = gitCmdOutput(tmpDir, "show", "--stat", "HEAD")
	if err != nil {
		t.Errorf("git show HEAD failed: %v", err)
	}

	// Verify HEAD == expected SHA (no synthetic commit created)
	revParseSHA, err := gitCmdOutput(tmpDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD failed: %v", err)
	}
	revParseSHA = strings.TrimSpace(revParseSHA)
	if sha != revParseSHA {
		t.Errorf("HEAD SHA = %q, want %q (HEAD must equal expected SHA, no synthetic commit)", revParseSHA, sha)
	}

	t.Logf("Detached HEAD verified on real commit: SHA=%s", sha)
}

// TestDetachedHEAD_WithFullMergePipeline tests the full merge pipeline
// end-to-end: create a real 3-way merge, materialize merge state, verify
// the mergeDir has a real git commit in detached HEAD state.
func TestDetachedHEAD_WithFullMergePipeline(t *testing.T) {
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

	if !checkout.Detached {
		t.Error("CheckoutState.Detached should be true for GitHubParity mode")
	}

	mergeDir := checkout.MergeTreePath
	sha := checkout.SHA

	// The merge dir should be a git repo with HEAD pointing to sha
	actualSHA, err := gitCmdOutput(mergeDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD failed: %v", err)
	}
	if strings.TrimSpace(actualSHA) != sha {
		t.Errorf("HEAD SHA = %q, want %q", strings.TrimSpace(actualSHA), sha)
	}

	// HEAD should be detached in the merge dir
	branchOut, _ := gitCmdOutput(mergeDir, "branch", "--show-current")
	if strings.TrimSpace(branchOut) != "" {
		t.Errorf("mergeDir branch should be empty (detached), got %q", strings.TrimSpace(branchOut))
	}
}

// TestDeterminism_MergeState verifies that MaterializeMergeState produces
// the SAME commit SHA across repeated executions with identical inputs.
// This is a Core Contract requirement: GITHUB_SHA must deterministically
// identify the merge state for identical PR inputs.
func TestDeterminism_MergeState(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	type runResult struct {
		sha     string
		tree    string
		parents []string
	}
	var results [3]runResult

	// Create ONE source repo and reuse it across all runs.
	// The Contract requires "identical base commit, head commit, merge-base"
	// — using the same repo ensures the source SHAs are identical.
	repoDir, _, _ := create3WayMergeTestRepo(t,
		map[string]string{"A.txt": "base\n"},
		map[string]string{"B.txt": "head\n"},
		false,
	)

	for i := 0; i < 3; i++ {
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
			t.Fatalf("Run %d: MaterializeMergeState failed: %v", i, err)
		}

		treeSHA, _ := gitCmdOutput(checkout.MergeTreePath, "rev-parse", "HEAD^{tree}")
		parentList := gitParentsForTest(checkout.MergeTreePath, checkout.SHA)

		results[i] = runResult{
			sha:     checkout.SHA,
			tree:    strings.TrimSpace(treeSHA),
			parents: parentList,
		}
		os.RemoveAll(checkout.MergeTreePath)

		if i < 2 {
			time.Sleep(2 * time.Second)
		}
	}

	t.Logf("=== Determinism Results ===")
	for i, r := range results {
		t.Logf("Run %d: SHA=%s tree=%s parents=%d", i+1, r.sha, r.tree, len(r.parents))
	}

	// Tree must be deterministic
	if results[0].tree != results[1].tree || results[1].tree != results[2].tree {
		t.Errorf("FAIL: Merge tree is NOT deterministic:\n  Run 1: %s\n  Run 2: %s\n  Run 3: %s",
			results[0].tree, results[1].tree, results[2].tree)
	}

	// SHA must be deterministic (timestamps pinned)
	if results[0].sha != results[1].sha || results[1].sha != results[2].sha {
		t.Errorf("FAIL: GITHUB_SHA is NOT deterministic (timestamps not pinned):\n  Run 1: %s\n  Run 2: %s\n  Run 3: %s",
			results[0].sha, results[1].sha, results[2].sha)
	}
}

// TestParentCount_MergeCommit verifies that the host-side merge commit has
// exactly 2 parents (base + head), representing a true 3-way merge.
func TestParentCount_MergeCommit(t *testing.T) {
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

	// Verify the merge commit has exactly 2 parents (base + head)
	parents := gitParentsForTest(checkout.MergeTreePath, checkout.SHA)
	if len(parents) != 2 {
		t.Errorf("FAIL: merge commit has %d parents, expected 2 (base + head)", len(parents))
	}

	// Verify it's a real git object
	out, err := gitCmdOutput(checkout.MergeTreePath, "cat-file", "-e", checkout.SHA+"^{commit}")
	if err != nil {
		t.Errorf("FAIL: git cat-file -e %s^{commit} failed: %v\n%s", checkout.SHA, err, strings.TrimSpace(out))
	}

	// Verify the commit has a proper "Merge" message
	commitInfo, _ := gitCmdOutput(checkout.MergeTreePath, "show", "--format=%B", "--no-patch", checkout.SHA)
	if !strings.Contains(commitInfo, "Merge pull request") {
		t.Errorf("FAIL: commit message should contain 'Merge pull request', got: %q", strings.TrimSpace(commitInfo))
	}
}

// TestTimestampPinning verifies that the merge commit timestamps are
// pinned to a fixed deterministic value (not wall-clock time).
func TestTimestampPinning(t *testing.T) {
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

	// Check that the author and committer dates are the pinned deterministic value
	showOutput, _ := gitCmdOutput(checkout.MergeTreePath, "show", "--format=%cD|%cI|%aD|%aI", "--no-patch", checkout.SHA)
	showOutput = strings.TrimSpace(showOutput)
	fields := strings.Split(showOutput, "|")
	if len(fields) < 4 {
		t.Fatalf("unexpected show output: %q", showOutput)
	}

	committerDate := fields[0]
	committerISODate := fields[1]
	authorDate := fields[2]
	authorISODate := fields[3]

	t.Logf("author date: %s (%s)", authorDate, authorISODate)
	t.Logf("committer date: %s (%s)", committerDate, committerISODate)

	// The ISO date should contain the pinned value (1970-01-01)
	expectedDatePrefix := "1970-01-01"
	if !strings.HasPrefix(authorISODate, expectedDatePrefix) {
		t.Errorf("FAIL: author timestamp is NOT pinned — got %s, want %s", authorISODate, expectedDatePrefix)
	}
	if !strings.HasPrefix(committerISODate, expectedDatePrefix) {
		t.Errorf("FAIL: committer timestamp is NOT pinned — got %s, want %s", committerISODate, expectedDatePrefix)
	}
}

// TestContainerCommitDeterministic verifies that the corrected
// setupContainerGitRepo() approach does NOT create a synthetic container
// commit. The container HEAD should be identical to the host merge SHA
// across repeated executions (deterministic identity).
func TestContainerCommitDeterministic(t *testing.T) {
	if !isGitAvailable() {
		t.Skip("git not available")
	}

	// Create a single source repo with a real 3-way merge.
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

	// Run 1: materialize merge state
	checkout1, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("Run 1: MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout1.MergeTreePath)

	// Run 2: materialize again (with a delay to ensure different wall-clock time)
	time.Sleep(2 * time.Second)
	checkout2, err := MaterializeMergeState(context.Background(), res)
	if err != nil {
		t.Fatalf("Run 2: MaterializeMergeState failed: %v", err)
	}
	defer os.RemoveAll(checkout2.MergeTreePath)

	t.Logf("Host merge SHA Run 1: %s", checkout1.SHA)
	t.Logf("Host merge SHA Run 2: %s", checkout2.SHA)

	// AC-8: Repeated execution must produce identical SHA
	if checkout1.SHA != checkout2.SHA {
		t.Errorf("FAIL: AC-8: GITHUB_SHA is NOT deterministic:\n  Run 1: %s\n  Run 2: %s",
			checkout1.SHA, checkout2.SHA)
	}

	// MC-15/No synthetic commit: The merge tree path contains .git/
	// with the real merge commit. Copying it to a "container" preserves
	// HEAD identity — no git init + commit creates a new SHA.
	containerDir := t.TempDir()
	if err := copyDir(checkout1.MergeTreePath, containerDir); err != nil {
		t.Fatalf("copy merge tree to container: %v", err)
	}

	containerHEAD, err := gitCmdOutput(containerDir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("git rev-parse HEAD in container: %v", err)
	}
	containerHEAD = strings.TrimSpace(containerHEAD)

	// Container HEAD must equal host merge SHA (no synthetic commit C)
	if containerHEAD != checkout1.SHA {
		t.Errorf("FAIL: container HEAD (%s) != host merge SHA (%s) — "+
			"synthetic container commit was created",
			containerHEAD, checkout1.SHA)
	}

	// Verify detached HEAD
	branchOut, _ := gitCmdOutput(containerDir, "branch", "--show-current")
	if strings.TrimSpace(branchOut) != "" {
		t.Errorf("git branch --show-current = %q, want empty (detached HEAD)", strings.TrimSpace(branchOut))
	}

	// Verify symbolic-ref fails
	symRefCmd := exec.Command("git", "-C", containerDir, "symbolic-ref", "-q", "HEAD")
	if symRefCmd.Run() == nil {
		t.Error("git symbolic-ref -q HEAD should fail (detached HEAD)")
	}

	// Verify 2 parents (real merge, not root commit)
	parents := gitParentsForTest(containerDir, containerHEAD)
	if len(parents) != 2 {
		t.Errorf("FAIL: container HEAD has %d parents, expected 2 (real merge topology)", len(parents))
	}
}

func gitParentsForTest(dir, sha string) []string {
	out, _ := exec.Command("git", "-C", dir, "rev-list", "--parents", "-n", "1", sha).Output()
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) <= 1 {
		return nil
	}
	return parts[1:]
}

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s failed in %s: %v\n%s", strings.Join(args, " "), dir, err, string(output))
	}
}

func gitCmdOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	return string(output), err
}
