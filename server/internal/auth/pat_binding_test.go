package auth

import "testing"

func TestPATScopeFamilyAndBinding(t *testing.T) {
	for _, tc := range []struct {
		name            string
		scopes          []string
		publicWorkspace string
		workspace       string
		family          PATScopeFamily
		valid           bool
	}{
		{"legacy", nil, "", "", PATScopeFamilyLegacy, true},
		{"legacy application binding", nil, "", "workspace", PATScopeFamilyLegacy, true},
		{"public read", []string{"issues:read"}, "public-workspace", "", PATScopeFamilyPublicAPI, true},
		{"public grant list", []string{"issues:read", "comments:write"}, "public-workspace", "", PATScopeFamilyPublicAPI, true},
		{"full", []string{"full"}, "", "", PATScopeFamilyApplication, true},
		{"bound full", []string{"full"}, "", "workspace", PATScopeFamilyApplication, true},
		{"MCP read", []string{"mcp:read"}, "", "workspace", PATScopeFamilyApplication, true},
		{"MCP write", []string{"mcp:write"}, "", "", PATScopeFamilyApplication, true},
		{"missing public binding", []string{"issues:read"}, "", "", PATScopeFamilyPublicAPI, false},
		{"public in application column", []string{"issues:read"}, "", "workspace", PATScopeFamilyPublicAPI, false},
		{"both bindings", []string{"issues:read"}, "workspace", "workspace", PATScopeFamilyPublicAPI, false},
		{"MCP in public column", []string{"mcp:read"}, "workspace", "", PATScopeFamilyApplication, false},
		{"legacy with public binding", nil, "workspace", "", PATScopeFamilyLegacy, false},
		{"public plus full", []string{"issues:read", "full"}, "workspace", "", "", false},
		{"public plus MCP", []string{"issues:read", "mcp:read"}, "workspace", "", "", false},
		{"unknown plus full", []string{"full", "unknown"}, "", "", "", false},
		{"unknown", []string{"unknown"}, "", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family, err := ClassifyPATScopes(tc.scopes)
			if tc.family == "" {
				if err == nil {
					t.Fatalf("invalid scopes classified as %q", family)
				}
			} else if err != nil || family != tc.family {
				t.Fatalf("family=%q err=%v, want %q", family, err, tc.family)
			}
			if err := ValidatePATBinding(tc.scopes, tc.publicWorkspace, tc.workspace); (err == nil) != tc.valid {
				t.Fatalf("binding error=%v, valid=%t", err, tc.valid)
			}
		})
	}
}

func TestPATScopeFamiliesDoNotCrossSurfaces(t *testing.T) {
	for _, scopes := range [][]string{
		{"issues:read"}, {"comments:write"},
		{"full", "issues:read"}, {"mcp:read", "issues:read"}, {"full", "unknown"},
	} {
		if PATAllowsREST(scopes) || PATAllowsMCPRead(scopes) || PATAllowsMCPWrite(scopes) {
			t.Fatalf("non-application scopes admitted to application surface: %v", scopes)
		}
	}
	for _, scopes := range [][]string{{"mcp:read"}, {"mcp:write"}} {
		if PATAllowsREST(scopes) {
			t.Fatalf("MCP-only token admitted to REST: %v", scopes)
		}
	}
}
