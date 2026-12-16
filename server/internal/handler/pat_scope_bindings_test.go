package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/middleware"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/db/bindingtx"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func TestPATIssuersRemainWithinScopeAndWorkspaceBoundary(t *testing.T) {
	for _, tc := range []struct {
		name            string
		scopes          []string
		publicWorkspace string
		workspace       string
		want            int
	}{
		{"public", []string{"issues:read"}, "workspace", "", http.StatusForbidden},
		{"MCP", []string{"mcp:read"}, "", "", http.StatusForbidden},
		{"bound full", []string{"full"}, "", "workspace", http.StatusForbidden},
		{"legacy", nil, "", "", http.StatusBadRequest},
		{"unbound full", []string{"full"}, "", "", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/tokens", strings.NewReader(`{"name":""}`))
			req.Header.Set("X-User-ID", "11111111-1111-4111-8111-111111111111")
			ctx := middleware.WithAuthCredential(req.Context(), middleware.AuthCredential{Kind: middleware.AuthCredentialPersonalAccess, Scopes: tc.scopes, ScopeWorkspaceID: tc.publicWorkspace})
			ctx = middleware.WithPersonalAccessToken(ctx, middleware.PATAuth{Scopes: tc.scopes, ScopeWorkspaceID: tc.publicWorkspace, WorkspaceID: tc.workspace})
			response := httptest.NewRecorder()
			(&Handler{}).CreatePersonalAccessToken(response, req.WithContext(ctx))
			if response.Code != tc.want {
				t.Fatalf("status=%d body=%s, want %d", response.Code, response.Body.String(), tc.want)
			}
			if tc.want == http.StatusBadRequest && !strings.Contains(response.Body.String(), "name is required") {
				t.Fatalf("allowed issuer did not reach request validation: %s", response.Body.String())
			}
		})
	}
}

func TestDeleteWorkspacePATsSelectsBothBindingsAndPreservesOthers(t *testing.T) {
	if testHandler == nil || testPool == nil {
		t.Skip("database not available")
	}
	ws := dbfx.Workspace(t, "PAT binding deletion", "pat-delete-"+uuid.NewString())
	other := dbfx.Workspace(t, "Other PAT binding", "pat-other-"+uuid.NewString())
	type tokenRow struct {
		id, hash string
		deleted  bool
	}
	rows := map[string]tokenRow{}
	for _, tc := range []struct {
		name, column, workspace string
		scopes                  []string
		deleted                 bool
	}{
		{"public", "scope_workspace_id", ws, []string{"issues:read"}, true},
		{"MCP", "workspace_id", ws, []string{"mcp:read"}, true},
		{"other public", "scope_workspace_id", other, []string{"issues:read"}, false},
		{"other full", "workspace_id", other, []string{"full"}, false},
		{"global", "", "", []string{}, false},
	} {
		hash := auth.HashToken("mul_fixture_" + uuid.NewString())
		cols := testutil.Cols{"user_id": testUserID, "name": tc.name, "token_hash": hash, "token_prefix": "mul_fixture", "scopes": tc.scopes}
		if tc.column != "" {
			cols[tc.column] = tc.workspace
		}
		rows[tc.name] = tokenRow{dbfx.Insert(t, "personal_access_token", cols), hash, tc.deleted}
	}
	ctx := context.Background()
	tx, err := bindingtx.Begin(ctx, testPool, bindingtx.Workspaces(parseUUID(ws)))
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	hashes, err := db.NewBinding(tx).DeleteWorkspacePersonalAccessTokens(ctx, parseUUID(ws))
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	returned := map[string]bool{}
	for _, hash := range hashes {
		returned[hash] = true
	}
	for name, row := range rows {
		if returned[row.hash] != row.deleted {
			t.Errorf("%s eviction hash returned=%t, want %t", name, returned[row.hash], row.deleted)
		}
		var exists bool
		dbfx.QueryRow(t, `SELECT EXISTS(SELECT 1 FROM personal_access_token WHERE id=$1)`, row.id).Scan(&exists)
		if exists == row.deleted {
			t.Errorf("%s exists=%t, deleted=%t", name, exists, row.deleted)
		}
	}
	// The retained NOT NULL column must still accept an omitted legacy scope.
	legacy, err := testHandler.Queries.CreatePersonalAccessToken(ctx, db.CreatePersonalAccessTokenParams{
		UserID: parseUUID(testUserID), Name: "empty scopes fixture", TokenHash: auth.HashToken("mul_empty_" + uuid.NewString()), TokenPrefix: "mul_empty",
	})
	if err != nil {
		t.Fatalf("empty scopes insert on fork schema: %v", err)
	}
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM personal_access_token WHERE id=$1`, legacy.ID) })
	if len(legacy.Scopes) != 0 || legacy.ScopeWorkspaceID.Valid || legacy.WorkspaceID.Valid {
		t.Fatalf("legacy insert acquired grants/bindings: %+v", legacy)
	}
}
