package cli

import (
	"github.com/spf13/cobra"
)

// RunFlags holds all flags for the run command
type RunFlags struct {
	Workflow string
	Job      string
	DryRun   bool
	Parallel int
	CRLF     string
	Platform string
	Offline  bool

	// PR execution parity flags (Phase E, Track A)
	Event        string // --event (e.g. "pull_request")
	Ref          string // --ref (e.g. "refs/pull/123/merge")
	SHA          string // --sha (merge commit SHA)
	EventPayload string // --event-payload (file path or inline JSON)
	HeadRef      string // --head-ref (PR source branch)
	BaseRef      string // --base-ref (PR target branch)
	PRNumber     int    // --pr-number
	Repository   string // --repository (owner/name)
}

// CleanFlags represents the clean command flags
type CleanFlags struct {
	All         bool // Remove all resources (containers, volumes, cache)
	Images      bool // Also remove unused images (with 24h safety filter)
	PruneImages bool // Remove ALL images (no filter, aggressive)
	DryRun      bool // Show what would be removed without action
	Force       bool // Skip confirmation prompt
}

// BindRunFlags binds run-specific flags to the command
func BindRunFlags(cmd *cobra.Command, flags *RunFlags) {
	cmd.Flags().StringVarP(&flags.Workflow, "workflow", "W", "", "Workflow file or directory (default: .github/workflows)")
	cmd.Flags().StringVarP(&flags.Job, "job", "j", "", "Run specific job only")
	cmd.Flags().BoolVar(&flags.DryRun, "dry-run", false, "Print execution plan and exit")
	cmd.Flags().IntVarP(&flags.Parallel, "parallel", "p", 0, "Number of independent jobs to run concurrently (default: 0 = all)")
	cmd.Flags().StringVar(&flags.CRLF, "crlf", "convert", "CRLF handling mode: convert | preserve | error (default: convert)")
	cmd.Flags().StringVar(&flags.Platform, "platform", "", "Force container platform (e.g., linux/amd64)")
	cmd.Flags().BoolVar(&flags.Offline, "offline", false, "Offline mode: do not pull images")

	// PR execution parity flags (Phase E, Track A)
	cmd.Flags().StringVar(&flags.Event, "event", "", "Override GitHub event type (e.g., pull_request, push)")
	cmd.Flags().StringVar(&flags.Ref, "ref", "", "Override GITHUB_REF (e.g., refs/pull/123/merge)")
	cmd.Flags().StringVar(&flags.SHA, "sha", "", "Override GITHUB_SHA (40-char hex merge commit SHA)")
	cmd.Flags().StringVar(&flags.EventPayload, "event-payload", "", "Path to event payload JSON file (overrides GITHUB_EVENT_PATH)")
	cmd.Flags().StringVar(&flags.HeadRef, "head-ref", "", "PR source branch name (GITHUB_HEAD_REF)")
	cmd.Flags().StringVar(&flags.BaseRef, "base-ref", "", "PR target branch name (GITHUB_BASE_REF)")
	cmd.Flags().IntVar(&flags.PRNumber, "pr-number", 0, "PR number (used to derive refs/pull/<N>/merge)")
	cmd.Flags().StringVar(&flags.Repository, "repository", "", "Repository identity override (owner/name)")
}

// BindCleanFlags binds clean command flags
func BindCleanFlags(cmd *cobra.Command, flags *CleanFlags) {
	cmd.Flags().BoolVar(&flags.All, "all", false, "Remove all resources (containers, volumes, build cache)")
	cmd.Flags().BoolVar(&flags.Images, "images", false, "Also remove unused images (with 24h safety filter)")
	cmd.Flags().BoolVar(&flags.PruneImages, "prune-images", false, "Remove ALL images (no filter, aggressive)")
	cmd.Flags().BoolVar(&flags.DryRun, "dry-run", false, "Show what would be removed without taking action")
	cmd.Flags().BoolVar(&flags.Force, "force", false, "Skip confirmation prompt")
}
