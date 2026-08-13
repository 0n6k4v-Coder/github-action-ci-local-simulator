package runner

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// MaterializeEventPayload writes the event payload to GITHUB_EVENT_PATH
// on the host filesystem so it can be mounted into the container.
//
// Both GITHUB_EVENT_PATH (env var) and github.event (expression context)
// reference the SAME payload bytes — this is the single source of truth.
func MaterializeEventPayload(ctx *ExecutionContext) error {
	if len(ctx.EventData.Payload) == 0 {
		return nil
	}

	// If an explicit EventPath was already resolved, use it
	path := ctx.EventPath
	if path == "" {
		// Generate a path in /tmp/gacils
		path = filepath.Join("/tmp/gacils", fmt.Sprintf("event-%s.json", ctx.SHA[:min8(len(ctx.SHA))]))
		if path == "/tmp/gacils/event-.json" {
			path = filepath.Join("/tmp/gacils", "event-payload.json")
		}
	}

	// Ensure parent directory exists
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create event payload dir: %w", err)
	}

	// Write validated JSON
	if err := ValidatePayloadStructure(ctx.EventData.Payload); err != nil {
		return fmt.Errorf("invalid event payload: %w", err)
	}

	if err := os.WriteFile(path, ctx.EventData.Payload, 0644); err != nil {
		return fmt.Errorf("write event payload: %w", err)
	}

	// Update the context's EventPath
	ctx.EventPath = path
	ctx.EventData.Path = path

	return nil
}

// GetPayloadAsMap returns the event payload as a parsed map for expression
// context resolution. This ensures github.event.* and GITHUB_EVENT_PATH
// always reference the same payload.
func GetPayloadAsMap(ctx *ExecutionContext) (map[string]any, error) {
	if len(ctx.EventData.Payload) == 0 {
		return nil, nil
	}
	var data map[string]any
	if err := json.Unmarshal(ctx.EventData.Payload, &data); err != nil {
		return nil, fmt.Errorf("parse event payload: %w", err)
	}
	return data, nil
}

// GenerateFallbackPRPayload generates a minimal pull_request event payload
// when one was not provided by the user. This is a structured fallback only;
// it must NOT replace full user-provided payload support.
func GenerateFallbackPRPayload(ctx *ExecutionContext) []byte {
	payload := map[string]any{
		"action": "opened",
		"number": ctx.PRMetadata.Number,
		"pull_request": map[string]any{
			"id":     float64(ctx.PRMetadata.Number),
			"number": ctx.PRMetadata.Number,
			"title":  fmt.Sprintf("PR #%d", ctx.PRMetadata.Number),
			"state":  "open",
			"head": map[string]any{
				"ref": ctx.PRMetadata.HeadRef,
				"sha": ctx.SHA,
				"repo": map[string]any{
					"full_name": ctx.Repository.String(),
				},
			},
			"base": map[string]any{
				"ref": ctx.PRMetadata.BaseRef,
				"sha": ctx.PRMetadata.BaseSHA,
				"repo": map[string]any{
					"full_name": ctx.Repository.String(),
				},
			},
			"merge_commit_sha": ctx.SHA,
		},
		"repository": map[string]any{
			"full_name": ctx.Repository.String(),
			"owner": map[string]any{
				"login": ctx.Repository.Owner,
			},
		},
	}

	data, _ := json.Marshal(payload)
	return data
}

func min8(n int) int {
	if n < 8 {
		return n
	}
	return 8
}
