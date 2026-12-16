// @vitest-environment node
import { afterEach, describe, expect, it, vi } from "vitest";
import { noopLogger } from "../logger";
import { ApiClient } from "./client";
import { setSchemaLogger } from "./schema";
import { PersonalAccessTokenSchema } from "./schemas";

const base = { id: "pat-1", name: "Synthetic", token_prefix: "mul_fixture", expires_at: null, last_used_at: null, created_at: "2026-12-15T00:00:00Z" };
afterEach(() => { vi.unstubAllGlobals(); setSchemaLogger(noopLogger); });

describe("personal access token response families", () => {
  it("preserves legacy/public arrays and additive workspace metadata", async () => {
    const rows = [
      { ...base, scopes: [] },
      { ...base, id: "public", scopes: ["issues:read"], workspace_id: "workspace", workspace_slug: "synthetic", workspace_name: "Synthetic workspace" },
      { ...base, id: "full", scopes: ["full"], workspace_id: null },
      { ...base, id: "future", scopes: ["future:read"] },
    ];
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify(rows), { status: 200 })));
    await expect(new ApiClient("https://api.example.test").listPersonalAccessTokens()).resolves.toEqual(rows);
    expect(PersonalAccessTokenSchema.parse(base).scopes).toEqual([]);
    expect(PersonalAccessTokenSchema.safeParse({ ...base, scopes: "full" }).success).toBe(false);
  });

  it("falls back for malformed lists", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify([{ ...base, workspace_id: 42 }]), { status: 200 })));
    await expect(new ApiClient("https://api.example.test").listPersonalAccessTokens()).resolves.toEqual([]);
  });

  it("retains a valid creation secret without rewriting requested grants", async () => {
    const request = { name: "Synthetic", scopes: ["issues:read"], workspace_id: "workspace" };
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ ...base, scopes: request.scopes, workspace_id: request.workspace_id, token: "synthetic-token" }), { status: 201 }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(new ApiClient("https://api.example.test").createPersonalAccessToken(request)).resolves.toMatchObject({ scopes: ["issues:read"], token: "synthetic-token" });
    expect(JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body))).toEqual(request);
  });

  it("rejects malformed creation data without logging the bearer secret", async () => {
    const warn = vi.fn();
    setSchemaLogger({ ...noopLogger, warn });
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(JSON.stringify({ ...base, scopes: false, token: "synthetic-secret-to-redact" }), { status: 201 })));
    await expect(new ApiClient("https://api.example.test").createPersonalAccessToken({ name: "Synthetic" })).rejects.toThrow("Invalid personal access token response");
    expect(warn).toHaveBeenCalledOnce();
    expect(JSON.stringify(warn.mock.calls)).not.toContain("synthetic-secret-to-redact");
  });
});
