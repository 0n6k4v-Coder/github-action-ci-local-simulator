package dockerx

import (
	"fmt"
	"path/filepath"
)

// DockerConfig holds Docker client configuration sourced from CLI flags
// and/or environment variables, with the following precedence:
//
//  1. CLI flag explicitly supplied (non-empty) overrides the environment.
//  2. When the CLI flag is empty, the corresponding DOCKER_* environment
//     variable (if set) is used.
//  3. When neither CLI nor environment provides a value, the Docker SDK's
//     default behavior applies.
type DockerConfig struct {
	// Host is the Docker daemon URL (e.g. "unix:///var/run/docker.sock",
	// "tcp://host:2375"). Overrides DOCKER_HOST when explicitly set.
	Host string

	// Context is a Docker context name (e.g. "default", "my-context").
	// This project does not depend on github.com/docker/cli and therefore
	// cannot resolve Docker contexts. Providing a non-empty value is an
	// explicit error (see ResolveContext).
	Context string

	// TLSVerify enables TLS certificate verification. When false, TLS certs
	// may still be loaded but server certificate verification is skipped.
	// Overrides DOCKER_TLS_VERIFY when TLSVerifySet is true.
	TLSVerify bool

	// TLSVerifySet indicates whether TLSVerify was explicitly provided by
	// the user (via --docker-tls-verify). When false, the DOCKER_TLS_VERIFY
	// environment variable is consulted.
	TLSVerifySet bool

	// CertPath is the directory containing ca.pem, cert.pem, key.pem.
	// Overrides DOCKER_CERT_PATH when explicitly set (non-empty).
	CertPath string
}

// ResolveContext resolves a Docker context name to a host URL.
//
// This project intentionally does NOT depend on github.com/docker/cli, which
// is the only available API for resolving Docker contexts (the context store,
// context resolution, and metadata loading all live there). We therefore cannot
// implement correct context resolution without adding that dependency.
//
// Silent ignoring a user-supplied --docker-context is forbidden. Instead, we
// return an explicit, deterministic error so the user knows this configuration
// is unsupported, rather than silently falling back to a default or FromEnv.
func (c DockerConfig) ResolveContext() (host string, err error) {
	if c.Context == "" {
		return c.Host, nil
	}
	return "", fmt.Errorf("docker context %q is not supported: this project does not include github.com/docker/cli "+
		"as a dependency, so Docker contexts cannot be resolved. "+
		"Use --docker-host instead to specify the daemon URL directly", c.Context)
}

// TLSOptions returns the CA, cert, and key file paths derived from CertPath.
// When CertPath is empty, all paths are empty (no TLS).
func (c DockerConfig) TLSOptions() (caPath, certPath, keyPath string) {
	if c.CertPath == "" {
		return "", "", ""
	}
	return filepath.Join(c.CertPath, "ca.pem"),
		filepath.Join(c.CertPath, "cert.pem"),
		filepath.Join(c.CertPath, "key.pem")
}
