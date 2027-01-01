import { describe, expect, it } from "vitest";
import { parseDeepLink } from "./deep-link";

describe("parseDeepLink", () => {
  it("parses the auth callback token", () => {
    expect(parseDeepLink("multica://auth/callback?token=jwt-123")).toEqual({
      kind: "auth-token",
      token: "jwt-123",
      nonce: null,
    });
  });

  it("carries the pending-login nonce to the main-owned callback verifier", () => {
    expect(parseDeepLink("multica://auth/callback?token=jwt-123&nonce=login%2Bnonce")).toEqual({
      kind: "auth-token",
      token: "jwt-123",
      nonce: "login+nonce",
    });
  });

  it("rejects an auth callback with no token", () => {
    expect(parseDeepLink("multica://auth/callback")).toBeNull();
  });

  it("parses an invitation id", () => {
    expect(parseDeepLink("multica://invite/inv-42")).toEqual({
      kind: "invite",
      invitationId: "inv-42",
    });
  });

  it("parses a workspace issue link", () => {
    expect(parseDeepLink("multica://acme/issues/MUL-123")).toEqual({
      kind: "issue",
      slug: "acme",
      issueId: "MUL-123",
    });
  });

  it("keeps an instance-bearing web issue URL for renderer validation", () => {
    const url = "multica://open/issue?url=" + encodeURIComponent("https://tasks.example/acme/issues/ACM-1#comment-c1");
    expect(parseDeepLink(url)).toEqual({ kind: "web-url", url });
  });

  it("keeps an instance-bearing chat URL for renderer validation", () => {
    const url = "multica://open/chat?url=" + encodeURIComponent("https://tasks.example/acme/chat?session=chat-1");
    expect(parseDeepLink(url)).toEqual({ kind: "web-url", url });
    expect(parseDeepLink("multica://open/chat/extra")).toBeNull();
  });

  it("keeps project, doc, and settings web URLs for renderer validation", () => {
    for (const path of ["project", "doc", "settings"]) {
      const url = `multica://open/${path}?url=` + encodeURIComponent("https://tasks.example/acme/projects/p1");
      expect(parseDeepLink(url)).toEqual({ kind: "web-url", url });
    }
  });

  it("keeps the open workspace's legacy issue destination distinct", () => {
    expect(parseDeepLink("multica://open/issues/ACM-1")).toEqual({
      kind: "issue", slug: "open", issueId: "ACM-1",
    });
    expect(parseDeepLink("multica://open/issue/extra")).toBeNull();
  });

  it("accepts hyphenated and numeric slugs", () => {
    expect(parseDeepLink("multica://acme-web-2/issues/abc")).toMatchObject({
      slug: "acme-web-2",
    });
  });

  it("folds host case so an uppercased link still resolves", () => {
    expect(parseDeepLink("multica://Acme/issues/MUL-1")).toMatchObject({
      kind: "issue",
      slug: "acme",
    });
  });

  it("decodes a percent-encoded issue id", () => {
    expect(parseDeepLink("multica://acme/issues/MUL%20123")).toMatchObject({
      issueId: "MUL 123",
    });
  });

  it("ignores extra query params on an issue link", () => {
    expect(parseDeepLink("multica://acme/issues/MUL-1?comment=c1")).toEqual({
      kind: "issue",
      slug: "acme",
      issueId: "MUL-1",
    });
  });

  it("returns null for an issue link with no id", () => {
    expect(parseDeepLink("multica://acme/issues")).toBeNull();
    expect(parseDeepLink("multica://acme/issues/")).toBeNull();
  });

  it("returns null for a workspace route we do not handle yet", () => {
    expect(parseDeepLink("multica://acme/projects/p-1")).toBeNull();
    expect(parseDeepLink("multica://acme/issues/MUL-1/comments")).toBeNull();
  });

  it("returns null for a host that cannot be a workspace slug", () => {
    expect(parseDeepLink("multica://Not_A_Slug/issues/1")).toBeNull();
    expect(parseDeepLink("multica://-acme/issues/1")).toBeNull();
  });

  it("does not let path traversal escape the issues route", () => {
    expect(parseDeepLink("multica://acme/issues/../../evil")).toBeNull();
  });

  it("returns null for another scheme or a malformed URL", () => {
    expect(parseDeepLink("https://acme/issues/MUL-1")).toBeNull();
    expect(parseDeepLink("not a url")).toBeNull();
    expect(parseDeepLink("multica://acme/issues/%E0%A4%A")).toBeNull();
  });
});
