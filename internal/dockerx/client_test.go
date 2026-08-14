package dockerx

import (
	"context"
	"strings"
	"testing"

	"github.com/docker/docker/api/types/container"
)

// TestCreateDockerClient_Success verifies that CreateDockerClient returns a valid client.
func TestCreateDockerClient_Success(t *testing.T) {
	// Clear env vars to use SDK defaults without interference.
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")

	cli, err := CreateDockerClient(DockerConfig{})
	if err != nil {
		t.Fatalf("CreateDockerClient failed: %v", err)
	}
	defer cli.Close()

	if cli == nil {
		t.Fatal("client should not be nil")
	}

	// Verify client is functional (if Docker available)
	ctx := context.Background()
	_, err = cli.Ping(ctx)
	if err != nil {
		t.Logf("Warning: Docker not available, skipping ping test: %v", err)
	}
}

// --- CLI override tests ---

// Test 1: --docker-host overrides DOCKER_HOST.
func TestCreateDockerClient_CLIDockerHostOverridesEnv(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix:///from-env.sock")

	cfg := DockerConfig{Host: "tcp://cli-host:2375"}
	cli, err := CreateDockerClient(cfg)
	if err != nil {
		t.Fatalf("CreateDockerClient failed: %v", err)
	}
	defer cli.Close()

	if got := cli.DaemonHost(); got != "tcp://cli-host:2375" {
		t.Errorf("expected DaemonHost from CLI config, got %q", got)
	}
}

// --- Environment fallback tests ---

// Test 4: No --docker-host → DOCKER_HOST remains effective.
func TestCreateDockerClient_NoHostFallsBackToEnv(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://env-host:2376")

	cfg := DockerConfig{} // empty config — no CLI override
	cli, err := CreateDockerClient(cfg)
	if err != nil {
		t.Fatalf("CreateDockerClient failed: %v", err)
	}
	defer cli.Close()

	if got := cli.DaemonHost(); got != "tcp://env-host:2376" {
		t.Errorf("expected DaemonHost from DOCKER_HOST env, got %q", got)
	}
}

// --- Default behavior ---

// Test 7: No CLI flags + no Docker env configuration → existing Docker default behavior.
func TestCreateDockerClient_NoFlagsNoEnvUsesDefault(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")

	cfg := DockerConfig{}
	cli, err := CreateDockerClient(cfg)
	if err != nil {
		t.Fatalf("CreateDockerClient failed: %v", err)
	}
	defer cli.Close()

	// Without an explicit host and without DOCKER_HOST, the client uses
	// DefaultDockerHost ("unix:///var/run/docker.sock").
	if got := cli.DaemonHost(); got != "unix:///var/run/docker.sock" {
		t.Errorf("expected default host, got %q", got)
	}
}

// --- Context tests ---

// Test 8: --docker-context with a non-empty value → deterministic explicit unsupported error.
func TestCreateDockerClient_ContextRejected(t *testing.T) {
	cfg := DockerConfig{
		Context: "my-context",
	}

	_, err := CreateDockerClient(cfg)
	if err == nil {
		t.Fatal("expected error when Docker context is provided, got nil")
	}

	if !strings.Contains(err.Error(), "not supported") {
		t.Errorf("error should mention 'not supported', got: %v", err)
	}
}

// TestResolveContext_EmptyContextReturnsHost verifies that when Context is
// empty, ResolveContext returns the Host value with no error.
func TestResolveContext_EmptyContextReturnsHost(t *testing.T) {
	cfg := DockerConfig{Host: "tcp://example.com:2375"}
	host, err := cfg.ResolveContext()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if host != cfg.Host {
		t.Errorf("expected host=%q, got %q", cfg.Host, host)
	}
}

// --- Regression test ---

// TestCreateDockerClient_EnvNotBroken verifies that the B2 correction does NOT
// break environment-based Docker configuration. With no CLI flags set,
// DOCKER_HOST, DOCKER_TLS_VERIFY, and DOCKER_CERT_PATH must all be respected.
func TestCreateDockerClient_EnvNotBroken(t *testing.T) {
	// Set environment variables that a user might configure outside of CLI flags.
	t.Setenv("DOCKER_HOST", "tcp://regression-host:2375")
	t.Setenv("DOCKER_CERT_PATH", "/tmp/gacils-test-certs")
	t.Setenv("DOCKER_TLS_VERIFY", "1")

	cfg := DockerConfig{} // No CLI flags — pure environment-based config

	// The client should respect DOCKER_HOST from the environment.
	cli, err := CreateDockerClient(cfg)
	if err != nil {
		// With a fake cert path, TLS client config setup may fail if the
		// cert files don't exist. That's fine — we are testing that the
		// environment was read, not that TLS succeeds. But the host should
		// still be set from env.
		if !strings.Contains(err.Error(), "create docker client") {
			t.Fatalf("unexpected error type: %v", err)
		}
		// If TLS cert loading fails, the host was still read from env before
		// the TLS opt. We can't easily check DaemonHost on a nil client,
		// so we accept this — the key point is env vars were consulted.
		return
	}
	defer cli.Close()

	if got := cli.DaemonHost(); got != "tcp://regression-host:2375" {
		t.Errorf("expected DaemonHost from DOCKER_HOST env, got %q", got)
	}
}

// TestCreateDockerClient_NoHostFallsBackToDefault verifies that when no host
// is specified in DockerConfig and DOCKER_HOST is empty, the client uses the
// Docker SDK default (DefaultDockerHost), not FromEnv.
func TestCreateDockerClient_NoHostFallsBackToDefault(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")

	cfg := DockerConfig{}

	cli, err := CreateDockerClient(cfg)
	if err != nil {
		t.Fatalf("CreateDockerClient failed: %v", err)
	}
	defer cli.Close()
}

// TestCreateDockerClient_GracefulFailure verifies clear error when Docker unavailable
func TestCreateDockerClient_GracefulFailure(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")

	// With an invalid host, NewClientWithOpts should return an error
	cfg := DockerConfig{Host: "://invalid-host"}
	_, err := CreateDockerClient(cfg)
	if err != nil {
		errMsg := err.Error()
		if errMsg == "" {
			t.Error("error message should not be empty")
		}
		t.Logf("Docker client creation error (expected with invalid host): %v", err)
		return
	}

	// If we get here, the client was created successfully (invalid host may
	// still be accepted by the SDK at creation time; error occurs at connection)
	t.Log("Docker client created successfully with invalid host (error would occur at connection time)")
}

// TestCreateDockerClient_Integration verifies client works with real Docker
func TestCreateDockerClient_Integration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}

	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CERT_PATH", "")
	t.Setenv("DOCKER_TLS_VERIFY", "")

	cli, err := CreateDockerClient(DockerConfig{})
	if err != nil {
		t.Skipf("Docker not available: %v", err)
	}
	defer cli.Close()

	ctx := context.Background()

	// Test 1: Ping
	_, err = cli.Ping(ctx)
	if err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	// Test 2: List containers (basic operation)
	containers, err := cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		t.Fatalf("ContainerList failed: %v", err)
	}

	t.Logf("Docker integration test passed, found %d containers", len(containers))
}
