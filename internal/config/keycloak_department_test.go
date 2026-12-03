package config

import (
	"os"
	"testing"
)

func TestKeycloakDepartmentClaimEnv(t *testing.T) {
	t.Setenv("SSO_KEYCLOAK_DEPARTMENT_CLAIM", "")
	if err := os.Unsetenv("SSO_KEYCLOAK_DEPARTMENT_CLAIM"); err != nil {
		t.Fatal(err)
	}
	if got := keycloakDepartmentClaimEnv(); got != "department" {
		t.Fatalf("unset = %q, want the default claim", got)
	}
	t.Setenv("SSO_KEYCLOAK_DEPARTMENT_CLAIM", "  ")
	if got := keycloakDepartmentClaimEnv(); got != "" {
		t.Fatalf("set but empty = %q, want disabled", got)
	}
	t.Setenv("SSO_KEYCLOAK_DEPARTMENT_CLAIM", " attributes.department ")
	if got := keycloakDepartmentClaimEnv(); got != "attributes.department" {
		t.Fatalf("path = %q", got)
	}
}
