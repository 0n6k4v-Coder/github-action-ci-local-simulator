package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// ResolutionInputs holds raw user-supplied inputs to the resolution
// pipeline. Each field is optional (empty string = not specified).
type ResolutionInputs struct {
	// EventName is from --event flag or workflow trigger.
	EventName string

	// Ref is from --ref flag.
	Ref string

	// SHA is from --sha flag.
	SHA string

	// HeadRef is from --head-ref flag.
	HeadRef string

	// BaseRef is from --base-ref flag.
	BaseRef string

	// EventPayload is from --event-payload flag (file path or JSON content).
	EventPayload string

	// PRNumber is inferred or supplied.
	PRNumber int

	// WorkflowOn is the raw parsed `on:` field from the workflow YAML.
	WorkflowOn interface{}

	// WorkspacePath is the host workspace path.
	WorkspacePath string

	// RepositoryOwner/RepositoryName for GITHUB_REPOSITORY.
	RepositoryOwner string
	RepositoryName  string
}

// shaRe matches a 40-character lowercase hex SHA.
var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// normalizeEvent normalizes the event name to lowercase canonical form.
// Returns canonical event name and whether it was recognized.
func normalizeEvent(event string) (string, error) {
	event = strings.TrimSpace(event)
	if event == "" {
		return "", nil
	}
	event = strings.ToLower(event)
	switch event {
	case "pull_request", "push", "workflow_dispatch", "pull_request_target":
		return event, nil
	default:
		return "", fmt.Errorf("unsupported event type: %q", event)
	}
}

// normalizeRef normalizes a Git ref to the "refs/..." form.
// Returns fullRef, refName, refType, error.
func normalizeRef(ref string, eventName string) (string, string, string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", "", nil
	}
	// If already a full ref, use as-is.
	if strings.HasPrefix(ref, "refs/") {
		return splitFullRef(ref)
	}
	// Short ref: derive full form.
	switch eventName {
	case "pull_request":
		// For PR mode, short ref like "123/merge" -> "refs/pull/123/merge"
		if strings.Contains(ref, "/merge") {
			prNum := strings.SplitN(ref, "/", 2)[0]
			return "refs/pull/" + prNum + "/merge", ref, "branch", nil
		}
		return "refs/pull/" + ref + "/merge", ref, "branch", nil
	default:
		// Default: assume branch
		return "refs/heads/" + ref, ref, "branch", nil
	}
}

// splitFullRef splits a full ref like "refs/heads/main" into ref, refName, refType.
func splitFullRef(ref string) (string, string, string, error) {
	ref = strings.TrimPrefix(ref, "refs/")
	parts := strings.SplitN(ref, "/", 2)
	if len(parts) != 2 {
		return "", "", "", fmt.Errorf("invalid ref format: %s", ref)
	}
	switch parts[0] {
	case "heads":
		return "refs/heads/" + parts[1], parts[1], "branch", nil
	case "tags":
		return "refs/tags/" + parts[1], parts[1], "tag", nil
	case "pull":
		rest := parts[1]
		return "refs/pull/" + rest, rest, "branch", nil
	}
	return "refs/" + ref, parts[1], "branch", nil
}

// validateSHA validates that a SHA is a 40-character hex string.
func validateSHA(sha string) error {
	if sha == "" {
		return nil
	}
	if !shaRe.MatchString(sha) {
		return fmt.Errorf("invalid SHA: %q (must be 40-char hex)", sha)
	}
	if sha == "0000000000000000000000000000000000000000" {
		return fmt.Errorf("GITHUB_SHA must not be the zero SHA in GitHubParity mode")
	}
	return nil
}

// extractPRNumber extracts the PR number from a ref like "refs/pull/123/merge".
func extractPRNumber(ref string) (int, error) {
	m := regexp.MustCompile(`^refs/pull/(\d+)/merge$`).FindStringSubmatch(ref)
	if m == nil {
		return 0, fmt.Errorf("ref does not match refs/pull/<N>/merge: %s", ref)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, fmt.Errorf("invalid PR number in ref %s: %w", ref, err)
	}
	return n, nil
}

// detectPullRequestTrigger checks whether the workflow's `on:` field
// activates pull_request. Returns the event name if triggered.
func detectPullRequestTrigger(wfOn interface{}) (string, bool) {
	if wfOn == nil {
		return "", false
	}
	switch v := wfOn.(type) {
	case string:
		if v == "pull_request" || v == "pull_request_target" {
			return v, true
		}
	case map[string]any:
		for key := range v {
			if key == "pull_request" || key == "pull_request_target" {
				return key, true
			}
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				if s == "pull_request" || s == "pull_request_target" {
					return s, true
				}
			}
		}
	}
	return "", false
}

// ConflictError represents a conflict between multiple input sources
// for the same logical field.
type ConflictError struct {
	Field   string
	SourceA string
	ValueA  string
	SourceB string
	ValueB  string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("conflict on %s: %s (%q) vs %s (%q)", e.Field, e.SourceA, e.ValueA, e.SourceB, e.ValueB)
}

func NewConflictError(field, sourceA, valueA, sourceB, valueB string) *ConflictError {
	return &ConflictError{
		Field:   field,
		SourceA: sourceA,
		ValueA:  valueA,
		SourceB: sourceB,
		ValueB:  valueB,
	}
}

// ResolutionResult is the deterministic output of ResolveInputs.
type ResolutionResult struct {
	Mode       ExecutionMode
	Event      string
	Ref        string
	RefName    string
	RefType    string
	SHA        string
	HeadRef    string
	BaseRef    string
	PRNumber   int
	EventPath  string
	Repository RepositoryIdentity
	Payload    []byte
	// WorkspacePath is the host path to the workspace/git repository,
	// used for merge-state resolution.
	WorkspacePath string
	// HeadSHA is the PR head commit SHA (github.event.pull_request.head.sha).
	HeadSHA string
	// BaseSHA is the PR base commit SHA.
	BaseSHA string
}

// ResolveInputs implements the deterministic resolution pipeline:
//  1. Normalization
//  2. Validation
//  3. Conflict Detection
//  4. Default Resolution
//  5. Mode Derivation
//
// Resolution rules (from Phase B Contract):
//   - No explicit input → canonical default
//   - Explicit input → controls its field
//   - Equivalent duplicate values → ACCEPT
//   - Conflicting values → ERROR
func ResolveInputs(inputs ResolutionInputs) (ResolutionResult, error) {
	result := ResolutionResult{}
	var errs []error

	// --- 1. Normalization ---

	// 1a. Event: workflow trigger vs --event flag
	wfEvent, wfTriggered := detectPullRequestTrigger(inputs.WorkflowOn)
	cliEvent := inputs.EventName

	normWfEvent := ""
	if wfTriggered {
		normWfEvent = wfEvent
	}

	normCliEvent := ""
	if cliEvent != "" {
		ne, err := normalizeEvent(cliEvent)
		if err != nil {
			errs = append(errs, fmt.Errorf("normalize event: %w", err))
		}
		normCliEvent = ne
	}

	// --- 3. Conflict Detection (event) ---
	// If both workflow trigger and CLI flag specify an event, they must be
	// equivalent (case-insensitive). Conflicts → ERROR.
	if normWfEvent != "" && normCliEvent != "" {
		if normWfEvent != normCliEvent {
			errs = append(errs, NewConflictError(
				"GITHUB_EVENT_NAME",
				"workflow on:", normWfEvent,
				"--event flag", normCliEvent,
			))
		}
	}

	// --- 4. Default Resolution + 5. Mode Derivation ---
	// Event wins: CLI > workflow trigger > default ("push")
	if normCliEvent != "" {
		result.Event = normCliEvent
	} else if normWfEvent != "" {
		result.Event = normWfEvent
	} else {
		result.Event = "push"
	}

	// Mode derivation: pull_request event → GitHubParity
	if result.Event == "pull_request" || result.Event == "pull_request_target" {
		result.Mode = ModeGitHubParity
	} else {
		result.Mode = ModeLocalSim
	}

	// 1b. Ref normalization
	normRef := inputs.Ref
	var refName, refType string
	var refErr error
	if normRef != "" {
		normRef, refName, refType, refErr = normalizeRef(inputs.Ref, result.Event)
		if refErr != nil {
			errs = append(errs, fmt.Errorf("normalize ref: %w", refErr))
		}
	}
	result.Ref = normRef
	result.RefName = refName
	if refType != "" {
		result.RefType = refType
	}

	// 1c. SHA validation
	shaVal := strings.TrimSpace(inputs.SHA)
	if shaVal != "" {
		if err := validateSHA(shaVal); err != nil {
			errs = append(errs, fmt.Errorf("validate sha: %w", err))
		}
	}

	// --- Default resolution for PR-specific fields ---
	if result.Mode == ModeGitHubParity {
		// GITHUB_REF must be refs/pull/<N>/merge
		if result.Ref == "" {
			if inputs.PRNumber > 0 {
				result.Ref = fmt.Sprintf("refs/pull/%d/merge", inputs.PRNumber)
				result.RefName = fmt.Sprintf("%d/merge", inputs.PRNumber)
			} else if result.Event == "pull_request" || result.Event == "pull_request_target" {
				// Auto-derive default PR number 1
				result.Ref = "refs/pull/1/merge"
				result.RefName = "1/merge"
				result.PRNumber = 1
			} else {
				errs = append(errs, fmt.Errorf("GitHubParity PR mode requires --ref refs/pull/<N>/merge or --pr-number"))
			}
		}
		result.RefType = "branch"
		result.RefName, _ = splitRefName(result.Ref)

		// Extract PR number from ref
		if result.PRNumber == 0 && result.Ref != "" {
			if n, err := extractPRNumber(result.Ref); err == nil {
				result.PRNumber = n
			}
		}

		// SHA — optional at resolution time; merge-state materialization
		// will generate the canonical merge commit SHA if not provided.
		result.SHA = shaVal

		// Head/base refs
		result.HeadRef = strings.TrimSpace(inputs.HeadRef)
		result.BaseRef = strings.TrimSpace(inputs.BaseRef)
	} else {
		// LocalSim defaults
		if result.Ref == "" {
			result.Ref = "refs/heads/main"
			result.RefName = "main"
		}
		if result.RefType == "" {
			result.RefType = "branch"
		}
		if shaVal == "" {
			shaVal = "0000000000000000000000000000000000000000"
		}
		result.SHA = shaVal
	}

	// --- 2. Validation ---
	if len(errs) > 0 {
		return result, &ResolutionError{Errors: errs}
	}

	// Repository identity
	result.WorkspacePath = inputs.WorkspacePath
	if inputs.RepositoryOwner != "" || inputs.RepositoryName != "" {
		result.Repository = RepositoryIdentity{
			Owner: inputs.RepositoryOwner,
			Name:  inputs.RepositoryName,
		}
	} else {
		result.Repository = RepositoryIdentity{
			Owner: "local",
			Name:  "repo",
		}
	}

	// Event payload
	if inputs.EventPayload != "" {
		payload, path, err := loadPayload(inputs.EventPayload)
		if err != nil {
			return result, fmt.Errorf("load event payload: %w", err)
		}
		result.Payload = payload
		result.EventPath = path
	}

	return result, nil
}

// splitRefName extracts the short name from a full ref.
func splitRefName(ref string) (string, error) {
	ref = strings.TrimPrefix(ref, "refs/")
	parts := strings.SplitN(ref, "/", 2)
	if len(parts) == 2 {
		return parts[1], nil
	}
	return ref, nil
}

// loadPayload loads event payload from a file path or JSON content string.
func loadPayload(source string) ([]byte, string, error) {
	source = strings.TrimSpace(source)
	// If it looks like a JSON object, treat as inline JSON.
	if strings.HasPrefix(source, "{") {
		return []byte(source), "", nil
	}
	// Otherwise treat as file path.
	data, err := readFile(source)
	if err != nil {
		return nil, "", fmt.Errorf("read payload file %s: %w", source, err)
	}
	return data, source, nil
}

// readFile is a thin wrapper around os.ReadFile for testability.
func readFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

// ResolutionError aggregates multiple resolution errors.
type ResolutionError struct {
	Errors []error
}

func (e *ResolutionError) Error() string {
	var msgs []string
	for _, err := range e.Errors {
		msgs = append(msgs, err.Error())
	}
	return "resolution error(s): " + strings.Join(msgs, "; ")
}

// ValidatePayloadStructure checks that the payload has expected structure.
func ValidatePayloadStructure(payload []byte) error {
	if len(payload) == 0 {
		return nil
	}
	var data map[string]any
	if err := json.Unmarshal(payload, &data); err != nil {
		return fmt.Errorf("invalid JSON payload: %w", err)
	}
	return nil
}
