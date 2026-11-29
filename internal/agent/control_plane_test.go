package agent

import (
	"path/filepath"
	"testing"
)

func TestValidateDomainUpdate(t *testing.T) {
	if err := validateDomainUpdate(controlPlaneUpdate{Domain: "api.example.com", Port: 443}); err != nil {
		t.Fatalf("expected domain to be valid: %v", err)
	}
	if err := validateDomainUpdate(controlPlaneUpdate{Domain: "https://example.com", Port: 443}); err == nil {
		t.Fatal("expected URL to be rejected")
	}
	if err := validateDomainUpdate(controlPlaneUpdate{Domain: "api.example.com", Port: 0}); err == nil {
		t.Fatal("expected port to be rejected")
	}
}

func TestControlPlaneUpdatePreservesTerminalAllowedOrigins(t *testing.T) {
	const origins = "https://console.example,https://other.example:8443"
	path := filepath.Join(t.TempDir(), "service.env")
	if err := writeEnvironment(path, map[string]string{"TERMINAL_ALLOWED_ORIGINS": origins}); err != nil {
		t.Fatal(err)
	}
	if err := updateServiceEnvironment(path, controlPlaneUpdate{Domain: "api.example.com", Port: 443}); err != nil {
		t.Fatal(err)
	}
	if got := readEnvironment(path)["TERMINAL_ALLOWED_ORIGINS"]; got != origins {
		t.Fatalf("configured origins after update = %q, want %q", got, origins)
	}
}
