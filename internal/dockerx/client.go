package dockerx

import (
	"fmt"
	"net/http"
	"os"

	"github.com/docker/docker/client"
)

// CreateDockerClient creates a Docker client applying the following precedence:
//
//  1. CLI flag explicitly supplied (non-empty) overrides the corresponding
//     DOCKER_* environment variable.
//  2. When the CLI flag is empty, the DOCKER_* environment variable (if set)
//     is used — preserving the project's existing environment-based behavior.
//  3. When neither CLI nor environment provides a value, the Docker SDK's
//     default behavior applies (DefaultDockerHost, no TLS).
//
// This replaces the original B2 implementation which used only explicit
// configuration and dropped all environment-variable support, causing a
// regression where DOCKER_HOST, DOCKER_TLS_VERIFY, and DOCKER_CERT_PATH
// were no longer respected.
//
// When DockerConfig.Context is non-empty, the function returns an error
// because Docker context resolution requires the github.com/docker/cli package,
// which is not a dependency of this project. Silent ignoring is forbidden.
//
// TLS configuration is applied via client.WithTLSClientConfig when a CertPath
// is provided (either from CLI or environment). When TLSVerify is false (and
// not explicitly set by CLI), InsecureSkipVerify is set on the TLS configuration.
func CreateDockerClient(config DockerConfig) (*client.Client, error) {
	// Reject unsupported Docker contexts explicitly.
	resolvedHost, err := config.ResolveContext()
	if err != nil {
		return nil, err
	}

	opts := []client.Opt{
		client.WithAPIVersionNegotiation(),
		client.WithVersionFromEnv(),
	}

	// --- Host: CLI overrides DOCKER_HOST ---
	// When the CLI flag is explicitly set, use it. Otherwise, fall back to
	// the DOCKER_HOST environment variable (if set), preserving existing
	// behavior. If neither is set, the SDK uses DefaultDockerHost.
	host := resolvedHost
	if host == "" {
		host = envHost()
	}
	if host != "" {
		opts = append(opts, client.WithHost(host))
	}

	// --- CertPath: CLI overrides DOCKER_CERT_PATH ---
	// When the CLI flag is explicitly set, use it. Otherwise, fall back to
	// the DOCKER_CERT_PATH environment variable (if set).
	certPath := config.CertPath
	if certPath == "" {
		certPath = envCertPath()
	}

	// --- TLSVerify: CLI overrides DOCKER_TLS_VERIFY ---
	// When TLSVerifySet is true (flag explicitly supplied), use config.TLSVerify.
	// Otherwise, fall back to DOCKER_TLS_VERIFY env var interpretation.
	var tlsVerify bool
	if config.TLSVerifySet {
		tlsVerify = config.TLSVerify
	} else {
		tlsVerify = envTLSVerify()
	}

	// Apply TLS configuration if certPath is available (from CLI or env).
	if certPath != "" {
		caPath, certFile, keyFile := config.TLSOptions()
		if caPath == "" {
			// TLSOptions() returns empty paths when config.CertPath is empty,
			// but certPath may have been resolved from the environment here.
			// Re-derive paths from the resolved certPath.
			caPath = fmt.Sprintf("%s/ca.pem", certPath)
			certFile = fmt.Sprintf("%s/cert.pem", certPath)
			keyFile = fmt.Sprintf("%s/key.pem", certPath)
		}
		opts = append(opts, client.WithTLSClientConfig(caPath, certFile, keyFile))

		// When TLSVerify is false, disable certificate verification.
		if !tlsVerify {
			opts = append(opts, withInsecureSkipVerify())
		}
	}

	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}

	return cli, nil
}

// withInsecureSkipVerify returns a client.Opt that sets InsecureSkipVerify on
// the transport's TLS configuration. It must be applied after WithTLSClientConfig.
func withInsecureSkipVerify() client.Opt {
	return func(c *client.Client) error {
		httpClient := c.HTTPClient()
		if transport, ok := httpClient.Transport.(*http.Transport); ok {
			if transport.TLSClientConfig != nil {
				transport.TLSClientConfig.InsecureSkipVerify = true
			}
		}
		return nil
	}
}

// CreateDockerClientFromEnv creates a Docker client that respects environment
// variables (DOCKER_HOST, DOCKER_CERT_PATH, DOCKER_TLS_VERIFY) using the Docker
// SDK's FromEnv option.
//
// This is a convenience wrapper for callers that need environment-based
// configuration (e.g., test helpers). It does NOT mutate environment variables.
func CreateDockerClientFromEnv() (*client.Client, error) {
	cli, err := client.NewClientWithOpts(
		client.FromEnv,
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}
	return cli, nil
}

// envHost returns the DOCKER_HOST environment variable if set and non-empty.
func envHost() string {
	return os.Getenv("DOCKER_HOST")
}

// envCertPath returns the DOCKER_CERT_PATH environment variable if set and non-empty.
func envCertPath() string {
	return os.Getenv("DOCKER_CERT_PATH")
}

// envTLSVerify returns the DOCKER_TLS_VERIFY environment variable interpreted
// per the Docker SDK's own semantics (see client.WithTLSClientConfigFromEnv
// in github.com/docker/docker/client/options.go, line 180):
//
//   InsecureSkipVerify: os.Getenv(EnvTLSVerify) == ""
//
// This means TLS verification is enabled when DOCKER_TLS_VERIFY is set to any
// non-empty value (e.g. "1", "true", "0", "false"), and disabled only when the
// variable is absent or empty. We mirror this exactly: non-empty => true.
func envTLSVerify() bool {
	return os.Getenv("DOCKER_TLS_VERIFY") != ""
}
