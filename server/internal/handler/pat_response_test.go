package handler

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func TestPATResponsePreservesFamilyPresentationAndAddsBoundWorkspaceMetadata(t *testing.T) {
	workspace := parseUUID("11111111-1111-4111-8111-111111111111")
	for _, tc := range []struct {
		name                string
		scopes              []string
		public, application pgtype.UUID
		workspaceJSON       string
		metadata            bool
	}{
		{"legacy nil", nil, pgtype.UUID{}, pgtype.UUID{}, "", false},
		{"legacy empty", []string{}, pgtype.UUID{}, pgtype.UUID{}, "", false},
		{"public", []string{"issues:read", "comments:write"}, workspace, pgtype.UUID{}, `"11111111-1111-4111-8111-111111111111"`, true},
		{"full unbound", []string{"full"}, pgtype.UUID{}, pgtype.UUID{}, "null", false},
		{"MCP bound", []string{"mcp:read"}, pgtype.UUID{}, workspace, `"11111111-1111-4111-8111-111111111111"`, true},
		{"legacy bound", []string{}, pgtype.UUID{}, workspace, `"11111111-1111-4111-8111-111111111111"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pat := db.PersonalAccessToken{ID: workspace, Name: "Synthetic", TokenPrefix: "mul_fixture", Scopes: tc.scopes, ScopeWorkspaceID: tc.public, WorkspaceID: tc.application}
			before := append([]string(nil), pat.Scopes...)
			response := patToResponse(pat, map[string]patWorkspaceMeta{uuidToString(workspace): {Slug: "synthetic", Name: "Synthetic workspace"}})
			for _, created := range []bool{false, true} {
				var value any = response
				if created {
					value = CreatePATResponse{PersonalAccessTokenResponse: response, Token: "synthetic-token"}
				}
				body, err := json.Marshal(value)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(body, &fields); err != nil {
					t.Fatal(err)
				}
				wantScopes, _ := json.Marshal(append([]string{}, tc.scopes...))
				if string(fields["scopes"]) != string(wantScopes) {
					t.Errorf("scopes=%s, want %s", fields["scopes"], wantScopes)
				}
				if string(fields["workspace_id"]) != tc.workspaceJSON {
					t.Errorf("workspace_id=%s, want %s", fields["workspace_id"], tc.workspaceJSON)
				}
				if tc.metadata {
					if string(fields["workspace_slug"]) != `"synthetic"` || string(fields["workspace_name"]) != `"Synthetic workspace"` {
						t.Errorf("bound workspace metadata missing: %s", body)
					}
				} else if _, ok := fields["workspace_slug"]; ok {
					t.Errorf("unbound response acquired workspace metadata: %s", body)
				}
				if _, ok := fields["token"]; ok != created {
					t.Errorf("token presence=%t, created=%t: %s", ok, created, body)
				}
				if created && string(fields["token"]) != `"synthetic-token"` {
					t.Errorf("creation lost token: %s", body)
				}
			}
			if len(pat.Scopes) != len(before) || (len(before) > 0 && !reflect.DeepEqual(pat.Scopes, before)) {
				t.Fatal("presentation changed stored grants")
			}
		})
	}
}
