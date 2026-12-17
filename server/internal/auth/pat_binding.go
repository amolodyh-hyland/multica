package auth

import (
	"fmt"

	publicapiv1 "github.com/multica-ai/multica/server/pkg/publicapi/v1"
)

type PATScopeFamily string

const (
	PATScopeFamilyLegacy      PATScopeFamily = "legacy"
	PATScopeFamilyPublicAPI   PATScopeFamily = "public_api"
	PATScopeFamilyApplication PATScopeFamily = "application"
)

// ClassifyPATScopes accepts one declared family without translating grants
// between the member Public API and the application/MCP surfaces.
func ClassifyPATScopes(scopes []string) (PATScopeFamily, error) {
	if len(scopes) == 0 {
		return PATScopeFamilyLegacy, nil
	}
	if _, err := publicapiv1.ValidateUserScopes(scopes); err == nil {
		return PATScopeFamilyPublicAPI, nil
	}
	if _, err := NormalizePATScopes(scopes); err == nil {
		return PATScopeFamilyApplication, nil
	}
	return "", fmt.Errorf("unsupported or mixed personal access token scopes")
}

// ValidatePATBinding keeps each scope family on its own binding column. A
// contradictory row is refused rather than repaired or interpreted as full.
func ValidatePATBinding(scopes []string, publicWorkspaceID, workspaceID string) error {
	family, err := ClassifyPATScopes(scopes)
	if err != nil {
		return err
	}
	if family == PATScopeFamilyPublicAPI {
		if publicWorkspaceID == "" || workspaceID != "" {
			return fmt.Errorf("Public API token requires only a Public API workspace binding")
		}
		return nil
	}
	if publicWorkspaceID != "" {
		return fmt.Errorf("application token cannot carry a Public API workspace binding")
	}
	return nil
}
