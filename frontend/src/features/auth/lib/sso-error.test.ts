/// <reference types="vite/client" />
import { describe, expect, it } from "vitest";
import oidcGo from "../../../../../internal/api/handlers/oidc.go?raw";
import { SSO_ERROR_CODES } from "./sso-error";

// oidc.go's refusal codes (its oidcErr… constants) and the codes the login
// page has a sentence for are one set: a code only Go sends would read as the
// generic sentence, and one only listed here is never sent.
describe("the SSO refusal codes", () => {
  it("are the oidcErr… constants internal/api/handlers/oidc.go declares", () => {
    const sent = [
      ...oidcGo.matchAll(/^\s*(?:const\s+)?oidcErr\w+\s*=\s*"([^"]*)"/gm),
    ].map((m) => m[1]);
    expect(sent.sort()).toEqual([...SSO_ERROR_CODES].sort());
  });
});
