package main

import (
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestResearchModeEnabled(t *testing.T) {
	t.Setenv("XHS_RESEARCH_ONLY", "true")
	if !researchModeEnabled() {
		t.Fatal("expected research mode to be enabled")
	}

	t.Setenv("XHS_RESEARCH_ONLY", "0")
	if researchModeEnabled() {
		t.Fatal("expected research mode to be disabled")
	}

	_ = os.Unsetenv("XHS_RESEARCH_ONLY")
}

func TestAuthenticationRequiredResultIsActionable(t *testing.T) {
	result := authenticationRequiredResult()
	if !result.IsError {
		t.Fatal("authentication warning must be an MCP error result")
	}
	if len(result.Content) != 1 {
		t.Fatalf("expected one warning content item, got %d", len(result.Content))
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected text warning, got %T", result.Content[0])
	}
	for _, required := range []string{"AUTHENTICATION_REQUIRED", "get_login_qrcode", "check_login_status"} {
		if !strings.Contains(text.Text, required) {
			t.Fatalf("warning missing %q: %s", required, text.Text)
		}
	}
}
