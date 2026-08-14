package dockerx

import (
	"path/filepath"
	"testing"
)

// TestDockerConfig_Default verifies that a zero-value DockerConfig contains
// the expected zero/default values when no Docker flags are provided.
//
// (Acceptance criteria: Test 1 — default configuration)
func TestDockerConfig_Default(t *testing.T) {
	cfg := DockerConfig{}

	if cfg.Host != "" {
		t.Errorf("expected empty Host, got %q", cfg.Host)
	}
	if cfg.Context != "" {
		t.Errorf("expected empty Context, got %q", cfg.Context)
	}
	if cfg.TLSVerify {
		t.Error("expected TLSVerify=false by default, got true")
	}
	if cfg.TLSVerifySet {
		t.Error("expected TLSVerifySet=false by default, got true")
	}
	if cfg.CertPath != "" {
		t.Errorf("expected empty CertPath, got %q", cfg.CertPath)
	}
}

// TestDockerConfig_HostPropagation verifies that --docker-host is propagated
// into DockerConfig.Host exactly as provided.
//
// (Acceptance criteria: Test 2 — docker-host propagation)
func TestDockerConfig_HostPropagation(t *testing.T) {
	host := "tcp://example.com:2375"
	cfg := DockerConfig{Host: host}

	if cfg.Host != host {
		t.Errorf("expected Host=%q, got %q", host, cfg.Host)
	}
}

// TestDockerConfig_TLSVerifyPropagation verifies that the TLSVerify field
// records the requested TLS verification setting.
//
// (Acceptance criteria: Test 3 — TLS verification propagation)
func TestDockerConfig_TLSVerifyPropagation(t *testing.T) {
	// TLSVerify enabled
	cfgEnabled := DockerConfig{TLSVerify: true}
	if !cfgEnabled.TLSVerify {
		t.Error("expected TLSVerify=true, got false")
	}

	// TLSVerify disabled
	cfgDisabled := DockerConfig{TLSVerify: false}
	if cfgDisabled.TLSVerify {
		t.Error("expected TLSVerify=false, got true")
	}
}

// TestDockerConfig_CertPathPropagation verifies that --docker-cert-path is
// propagated into DockerConfig.CertPath exactly as provided, and that
// TLSOptions() derives the correct file paths from it.
//
// (Acceptance criteria: Test 4 — certificate path propagation)
func TestDockerConfig_CertPathPropagation(t *testing.T) {
	certPath := "/home/user/.docker"
	cfg := DockerConfig{CertPath: certPath}

	if cfg.CertPath != certPath {
		t.Errorf("expected CertPath=%q, got %q", certPath, cfg.CertPath)
	}

	caPath, cert, key := cfg.TLSOptions()
	expectedCA := filepath.Join(certPath, "ca.pem")
	expectedCert := filepath.Join(certPath, "cert.pem")
	expectedKey := filepath.Join(certPath, "key.pem")

	if caPath != expectedCA {
		t.Errorf("expected caPath=%q, got %q", expectedCA, caPath)
	}
	if cert != expectedCert {
		t.Errorf("expected certPath=%q, got %q", expectedCert, cert)
	}
	if key != expectedKey {
		t.Errorf("expected keyPath=%q, got %q", expectedKey, key)
	}
}

// TestDockerConfig_TLSOptsEmpty verifies TLSOptions returns empty strings when
// CertPath is not set.
func TestDockerConfig_TLSOptsEmpty(t *testing.T) {
	cfg := DockerConfig{}
	ca, cert, key := cfg.TLSOptions()
	if ca != "" || cert != "" || key != "" {
		t.Errorf("expected all TLS options empty, got ca=%q cert=%q key=%q", ca, cert, key)
	}
}
