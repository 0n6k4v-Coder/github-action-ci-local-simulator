package cli

import (
	"fmt"
	"strconv"

	"github.com/0n6k4v-Coder/github-action-ci-local-simulator/internal/dockerx"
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
}

// BindCleanFlags binds clean command flags
func BindCleanFlags(cmd *cobra.Command, flags *CleanFlags) {
	cmd.Flags().BoolVar(&flags.All, "all", false, "Remove all resources (containers, volumes, build cache)")
	cmd.Flags().BoolVar(&flags.Images, "images", false, "Also remove unused images (with 24h safety filter)")
	cmd.Flags().BoolVar(&flags.PruneImages, "prune-images", false, "Remove ALL images (no filter, aggressive)")
	cmd.Flags().BoolVar(&flags.DryRun, "dry-run", false, "Show what would be removed without taking action")
	cmd.Flags().BoolVar(&flags.Force, "force", false, "Skip confirmation prompt")
}

// DockerFlags holds the Docker-related CLI flags bound as persistent flags on
// the root command. These map directly to DockerConfig fields.
type DockerFlags struct {
	Host      string // --docker-host
	Context   string // --docker-context
	TLSVerify string // --docker-tls-verify (string to match cobra binding)
	CertPath  string // --docker-cert-path
}

// BindDockerFlags binds Docker-related persistent flags to the provided DockerFlags.
func BindDockerFlags(cmd *cobra.Command, flags *DockerFlags) {
	cmd.PersistentFlags().StringVar(&flags.Host, "docker-host", "", "Docker host (overrides DOCKER_HOST)")
	cmd.PersistentFlags().StringVar(&flags.Context, "docker-context", "", "Docker context (overrides DOCKER_CONTEXT)")
	cmd.PersistentFlags().StringVar(&flags.TLSVerify, "docker-tls-verify", "", "Docker TLS verify (overrides DOCKER_TLS_VERIFY)")
	cmd.PersistentFlags().StringVar(&flags.CertPath, "docker-cert-path", "", "Docker cert path (overrides DOCKER_CERT_PATH)")
}

// BuildDockerConfig converts DockerFlags into a typed dockerx.DockerConfig.
//
// The TLSVerify string is parsed via strconv.ParseBool: "1", "t", "T", "TRUE",
// "true", "True" yield true; "0", "f", "F", "FALSE", "false", "False" yield false.
// An empty string yields false (no TLS verification) and TLSVerifySet is false,
// meaning the DOCKER_TLS_VERIFY environment variable will be consulted at client
// creation time. Any other invalid value produces an error, ensuring a malformed
// flag is never silently ignored.
//
// When TLSVerify string is non-empty, TLSVerifySet is true, indicating the CLI
// flag was explicitly supplied and should override DOCKER_TLS_VERIFY.
func (df *DockerFlags) BuildDockerConfig() (dockerx.DockerConfig, error) {
	tlsVerifySet := df.TLSVerify != ""
	tlsVerify, err := strconv.ParseBool(df.TLSVerify)
	if err != nil && tlsVerifySet {
		return dockerx.DockerConfig{}, fmt.Errorf("invalid --docker-tls-verify value %q: %w", df.TLSVerify, err)
	}

	return dockerx.DockerConfig{
		Host:         df.Host,
		Context:      df.Context,
		TLSVerify:    tlsVerify,
		TLSVerifySet: tlsVerifySet,
		CertPath:     df.CertPath,
	}, nil
}
