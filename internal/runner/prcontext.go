package runner

import (
	"encoding/json"
	"fmt"
)

// ExecutionMode represents the execution mode for a workflow run.
//
// LocalSim  — Gacils' default. The workspace is a filesystem copy of the
//
//	user's local working directory. Git context variables are
//	derived from host-side detection (when available) or
//	hardcoded fallbacks.
//
// GitHubParity — Reproduces the observable GitHub Actions pull_request
//
//	execution semantics: detached HEAD, merge-state working
//	tree, full PR metadata, and event payload.
type ExecutionMode string

const (
	ModeLocalSim     ExecutionMode = "LocalSim"
	ModeGitHubParity ExecutionMode = "GitHubParity"
)

// String returns the string representation of the ExecutionMode.
func (m ExecutionMode) String() string { return string(m) }

// IsGitHubParity returns true if the mode is GitHubParity.
func (m ExecutionMode) IsGitHubParity() bool { return m == ModeGitHubParity }

// EventIntent represents the user's intent about which event to simulate,
// expressed via CLI input. An empty EventIntent means the event was not
// explicitly specified by the user.
type EventIntent string

const (
	// EventIntentNone means the user did not specify an event.
	EventIntentNone EventIntent = ""
	// EventIntentPullRequest activates GitHubParity for pull_request.
	EventIntentPullRequest EventIntent = "pull_request"
)

// String returns the string representation of the EventIntent.
func (e EventIntent) String() string { return string(e) }

// IsSet returns true if the user explicitly set an event intent.
func (e EventIntent) IsSet() bool { return e != EventIntentNone }

// EventData holds the full event payload, used to populate both
// GITHUB_EVENT_PATH (on disk) and github.event (in expressions).
// The payload is kept as raw JSON so that the structural completeness
// of user-provided payloads is preserved.
type EventData struct {
	// Payload is the raw JSON bytes of the event payload.
	Payload []byte

	// Path is the on-disk path where the payload is materialized
	// (GITHUB_EVENT_PATH). Empty if not yet materialized.
	Path string
}

// HasPayload returns true if event payload data is available.
func (e EventData) HasPayload() bool { return len(e.Payload) > 0 }

// CheckoutState represents the git checkout state inside the container.
//
// In LocalSim mode this may be empty/absent (no .git required).
// In GitHubParity mode this MUST be populated with a valid merge commit.
type CheckoutState struct {
	// SHA is the commit SHA that HEAD points to (== GITHUB_SHA).
	// Must be a valid 40-character hex SHA in GitHubParity mode.
	SHA string

	// Ref is the git ref that HEAD was checked out to.
	// In GitHubParity PR mode this is refs/pull/<N>/merge (informational;
	// the ref may not exist as a git ref inside the container).
	Ref string

	// Detached indicates whether HEAD is in detached state.
	Detached bool

	// MergeTreePath is the host-side path to the materialized merge tree
	// (the result of the 3-way merge of base + head via merge-base).
	// In GitHubParity mode, this tree is copied into the container workspace
	// instead of the raw host workspace, ensuring the merge result is
	// independent of arbitrary local workspace state.
	// Empty in LocalSim mode (no merge is performed).
	MergeTreePath string
}

// RepositoryIdentity identifies the repository in GitHub "owner/repo" format.
type RepositoryIdentity struct {
	Owner string
	Name  string
}

// String returns "owner/name".
func (r RepositoryIdentity) String() string {
	if r.Owner == "" {
		return r.Name
	}
	return r.Owner + "/" + r.Name
}

// ExecutionContext is the single source of truth for Track A execution
// state. All GITHUB_* environment variables and github.* expression-context
// values are projections of this struct.
//
// Dependency order:
//
//	ExecutionContext → EnvVars() → GITHUB_* env vars
//	                     ↓
//	               ExprContextData() → github.* expr context
//	                     ↓
//	               CheckoutState / MergeState
type ExecutionContext struct {
	// Mode is the resolved execution mode (LocalSim or GitHubParity).
	Mode ExecutionMode

	// Event is the resolved GitHub event name (e.g. "pull_request", "push").
	Event string

	// PRMetadata holds pull-request-specific fields. Only populated
	// in GitHubParity mode for pull_request events.
	PRMetadata PRMetadata

	// Ref is the resolved Git ref (e.g. "refs/pull/<N>/merge").
	Ref string

	// RefName is the short ref name (e.g. "<N>/merge" or "main").
	RefName string

	// RefType is the ref type ("branch" or "tag").
	RefType string

	// SHA is the resolved commit SHA. In GitHubParity PR mode this is
	// the merge commit SHA; it must equal git rev-parse HEAD inside the
	// container.
	SHA string

	// Repository identity (owner/name).
	Repository RepositoryIdentity

	// EventData holds the full event payload.
	EventData EventData

	// Checkout is the git checkout state for the container.
	Checkout CheckoutState

	// EventPath is the on-disk path for GITHUB_EVENT_PATH.
	EventPath string
}

// PRMetadata holds pull-request-specific metadata.
type PRMetadata struct {
	// HeadRef is the PR source branch name (GITHUB_HEAD_REF).
	HeadRef string

	// BaseRef is the PR target branch name (GITHUB_BASE_REF).
	BaseRef string

	// Number is the PR number.
	Number int

	// HeadSHA is the PR head commit SHA (github.event.pull_request.head.sha).
	HeadSHA string

	// BaseSHA is the PR base commit SHA.
	BaseSHA string
}

// EnvVars returns the GITHUB_* environment variable projection of this
// ExecutionContext. This is the single authoritative source for env vars;
// the expression context must derive github.* from the same data.
func (c *ExecutionContext) EnvVars() map[string]string {
	env := map[string]string{
		"GITHUB_EVENT_NAME":  c.Event,
		"GITHUB_HEAD_REF":    c.PRMetadata.HeadRef,
		"GITHUB_BASE_REF":    c.PRMetadata.BaseRef,
		"GITHUB_REF":         c.Ref,
		"GITHUB_REF_NAME":    c.RefName,
		"GITHUB_REF_TYPE":    c.RefType,
		"GITHUB_SHA":         c.SHA,
		"GITHUB_REPOSITORY":  c.Repository.String(),
		"GITHUB_WORKSPACE":   "/github/workspace",
		"GITHUB_WORKFLOW":    "workflow",
		"GITHUB_JOB":         "",
		"GITHUB_RUN_ID":      "",
		"GITHUB_RUN_NUMBER":  "1",
		"GITHUB_RUN_ATTEMPT": "1",
		"GITHUB_ACTOR":       "gacils",
	}
	// LocalSim defaults when fields are empty
	if c.Ref == "" {
		env["GITHUB_REF"] = "refs/heads/main"
	}
	if c.RefName == "" && env["GITHUB_REF"] != "" {
		env["GITHUB_REF_NAME"], _ = splitRefName(env["GITHUB_REF"])
	}
	if c.RefType == "" {
		env["GITHUB_REF_TYPE"] = "branch"
	}
	if c.SHA == "" {
		if c.Mode == ModeLocalSim {
			env["GITHUB_SHA"] = "0000000000000000000000000000000000000000"
		}
	}
	if c.EventPath != "" {
		env["GITHUB_EVENT_PATH"] = c.EventPath
	}
	return env
}

// ExprContextData returns the github.* expression-context projection of
// this ExecutionContext. MUST stay synchronized with EnvVars().
func (c *ExecutionContext) ExprContextData() map[string]string {
	github := map[string]string{
		"event_name": c.Event,
		"head_ref":   c.PRMetadata.HeadRef,
		"base_ref":   c.PRMetadata.BaseRef,
		"ref":        c.Ref,
		"ref_name":   c.RefName,
		"ref_type":   c.RefType,
		"github_sha": c.SHA,
		"sha":        c.SHA,
		"repository": c.Repository.String(),
		"workspace":  "/github/workspace",
		"actor":      "gacils",
	}
	// Allow github.sha lookup via both "sha" and "github_sha" keys.
	return github
}

// IsGitHubParity returns true if the execution context is in GitHubParity mode.
func (c *ExecutionContext) IsGitHubParity() bool {
	return c.Mode.IsGitHubParity()
}

// setGitHubEventFromPayload parses the ExecutionContext's event payload JSON
// and sets it on the ExpressionContext so github.event.* paths resolve.
// This is the bridge between env var projection (GITHUB_EVENT_PATH) and
// expression context projection (github.event) — they share the same payload.
func (ec *ExpressionContext) setGitHubEventFromPayload(ctx *ExecutionContext) {
	if ctx == nil || len(ctx.EventData.Payload) == 0 {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(ctx.EventData.Payload, &payload); err != nil {
		return
	}
	ec.SetGitHubEvent(payload)
}

// GetPayloadAsMap returns the event payload as a map[string]any.
func (c *ExecutionContext) GetPayloadAsMap() (map[string]any, error) {
	if len(c.EventData.Payload) == 0 {
		return map[string]any{}, nil
	}
	var payload map[string]any
	if err := json.Unmarshal(c.EventData.Payload, &payload); err != nil {
		return nil, fmt.Errorf("unmarshal event payload: %w", err)
	}
	return payload, nil
}

// Validate checks that the ExecutionContext satisfies invariants for the
// given mode. Returns an error if invariants are violated.
func (c *ExecutionContext) Validate() error {
	if c.Mode == ModeGitHubParity && c.Event == "pull_request" {
		if c.SHA == "" {
			return fmt.Errorf("GitHubParity PR mode requires a non-empty SHA (GITHUB_SHA)")
		}
		if c.Checkout.SHA != c.SHA {
			return fmt.Errorf("CheckoutState.SHA (%s) must equal SHA (%s)", c.Checkout.SHA, c.SHA)
		}
	}
	return nil
}

// RunInputs holds CLI-provided PR execution parity inputs.
// This is the bridge between the CLI layer and the runner's resolution
// pipeline. It is defined in the runner package so both cli and runner
// can reference it without creating a circular dependency.
type RunInputs struct {
	Event        string
	Ref          string
	SHA          string
	EventPayload string
	HeadRef      string
	BaseRef      string
	PRNumber     int
	Repository   string
}

// ToResolutionInputs converts RunInputs + workflow context into the
// ResolutionInputs struct used by the resolution pipeline.
func (ri *RunInputs) ToResolutionInputs(wfOn interface{}, workspacePath, repoOwner, repoName string) ResolutionInputs {
	if ri == nil {
		ri = &RunInputs{}
	}
	return ResolutionInputs{
		EventName:       ri.Event,
		Ref:             ri.Ref,
		SHA:             ri.SHA,
		HeadRef:         ri.HeadRef,
		BaseRef:         ri.BaseRef,
		EventPayload:    ri.EventPayload,
		PRNumber:        ri.PRNumber,
		WorkflowOn:      wfOn,
		WorkspacePath:   workspacePath,
		RepositoryOwner: repoOwner,
		RepositoryName:  repoName,
	}
}

// BuildExecutionContext builds an ExecutionContext from resolved inputs
// and checkout state. This is the constructor that bridges the resolution
// pipeline to the runtime execution context.
func BuildExecutionContext(res ResolutionResult, checkout CheckoutState) *ExecutionContext {
	ctx := &ExecutionContext{
		Mode:       res.Mode,
		Event:      res.Event,
		Ref:        res.Ref,
		RefName:    res.RefName,
		RefType:    res.RefType,
		SHA:        res.SHA,
		Repository: res.Repository,
		Checkout:   checkout,
		EventPath:  res.EventPath,
		PRMetadata: PRMetadata{
			HeadRef: res.HeadRef,
			BaseRef: res.BaseRef,
			Number:  res.PRNumber,
			HeadSHA: res.HeadSHA,
			BaseSHA: res.BaseSHA,
		},
		EventData: EventData{
			Payload: res.Payload,
			Path:    res.EventPath,
		},
	}
	if res.EventPath != "" {
		ctx.EventPath = res.EventPath
	}
	return ctx
}
