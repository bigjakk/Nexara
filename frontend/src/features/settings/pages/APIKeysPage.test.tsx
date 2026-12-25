import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { listOf } from "@/test/fetch-stub";
import { servePlainHttp } from "@/test/plain-http";
import type { APIKeyResponse } from "@/types/api";
import { APIKeysPage } from "./APIKeysPage";

function apiKey(id: string, name: string): APIKeyResponse {
  return {
    id,
    name,
    key_prefix: "nxra_0000",
    expires_at: null,
    last_used_at: null,
    last_used_ip: null,
    is_revoked: false,
    created_at: "2026-01-01T00:00:00Z",
  };
}

// The API as the page uses it: the list, a create that adds a key to it, and
// a revoke that marks a key revoked (its Revoke button then goes).
function stubKeys(
  initial: APIKeyResponse[],
  /** Fails the first read of the list; the next waits for this. */
  failedOnce?: Promise<void>,
) {
  let keys = initial;
  let reads = 0;
  const json = (body: unknown, status = 200) =>
    Promise.resolve(
      new Response(JSON.stringify(body), {
        status,
        headers: { "Content-Type": "application/json" },
      }),
    );
  vi.stubGlobal(
    "fetch",
    vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url =
        typeof input === "string"
          ? input
          : input instanceof URL
            ? input.href
            : input.url;
      const method = init?.method ?? "GET";
      if (url === "/api/v1/auth/refresh") {
        return Promise.resolve(new Response("{}", { status: 401 }));
      }
      if (url === "/api/v1/api-keys" && method === "GET") {
        reads += 1;
        if (failedOnce !== undefined) {
          return reads === 1
            ? json({ error: "internal", message: "Failed" }, 500)
            : failedOnce.then(() => json(listOf(keys)));
        }
        return json(listOf(keys));
      }
      if (url === "/api/v1/api-keys" && method === "POST") {
        const created = apiKey(`key${String(keys.length + 1)}`, "deploy02");
        keys = [...keys, created];
        return json({ ...created, key: "nxra_0000example" }, 201);
      }
      if (method === "DELETE" && url.startsWith("/api/v1/api-keys/")) {
        const id = url.slice("/api/v1/api-keys/".length);
        keys = keys.map((k) => (k.id === id ? { ...k, is_revoked: true } : k));
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      return json({ error: `unstubbed ${method} ${url}` }, 404);
    }),
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

type User = ReturnType<typeof userEvent.setup>;

async function createKey(user: User, from: string) {
  await user.click(await screen.findByRole("button", { name: from }));
  const form = await screen.findByRole("dialog");
  await user.type(within(form).getByLabelText("Name"), "deploy02");
  await user.click(within(form).getByRole("button", { name: "Create key" }));
  const created = await screen.findByRole("dialog", {
    name: "API key created",
  });
  await user.click(within(created).getByRole("button", { name: "Done" }));
}

describe("APIKeysPage — focus after its dialogs", () => {
  it("puts focus on the keys card once a revoked key's Revoke button has gone", async () => {
    stubKeys([apiKey("key1", "deploy01")]);
    const user = userEvent.setup();
    renderWithProviders(<APIKeysPage />);
    await user.click(await screen.findByRole("button", { name: /Revoke/ }));
    const confirm = await screen.findByRole("alertdialog");

    await user.click(
      within(confirm).getByRole("button", { name: "Revoke key" }),
    );

    await waitFor(() => {
      expect(
        screen.queryByRole("button", { name: /Revoke/ }),
      ).not.toBeInTheDocument();
    });
    await waitFor(() => {
      expect(document.activeElement).toBe(
        screen.getByRole("region", { name: "Your API keys" }),
      );
    });
  });

  // The key is shown in a dialog of its own, opened as the form closes: its
  // Done goes back to what opened the form.
  it("returns focus to Create API key from the key the form created", async () => {
    stubKeys([apiKey("key1", "deploy01")]);
    const user = userEvent.setup();
    renderWithProviders(<APIKeysPage />);

    await createKey(user, "Create API key");

    await waitFor(() => {
      expect(document.activeElement).toBe(
        screen.getByRole("button", { name: "Create API key" }),
      );
    });
  });

  it("puts focus on the keys card when the form was opened from the empty list, which the first key takes away", async () => {
    stubKeys([]);
    const user = userEvent.setup();
    renderWithProviders(<APIKeysPage />);

    await createKey(user, "Create your first API key");

    await waitFor(() => {
      expect(document.activeElement).toBe(
        screen.getByRole("region", { name: "Your API keys" }),
      );
    });
    expect(
      screen.queryByRole("button", { name: "Create your first API key" }),
    ).not.toBeInTheDocument();
  });
});

describe("APIKeysPage — revoked keys", () => {
  // A revoked key cannot be removed, so the list only ever grew.
  it("folds them away until asked for", async () => {
    stubKeys([
      apiKey("key1", "deploy01"),
      { ...apiKey("key2", "deploy02"), is_revoked: true },
    ]);
    const user = userEvent.setup();
    renderWithProviders(<APIKeysPage />);
    expect(await screen.findByText("deploy01")).toBeInTheDocument();
    expect(screen.queryByText("deploy02")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Show revoked (1)" }));
    expect(screen.getByText("deploy02")).toBeInTheDocument();
    expect(
      screen.getByRole("columnheader", { name: "Actions" }),
    ).toBeInTheDocument();
  });

  // A revoked key offers nothing, so revoked keys alone keep no empty column.
  it("shows no Actions column when every key shown is revoked", async () => {
    stubKeys([{ ...apiKey("key2", "deploy02"), is_revoked: true }]);
    const user = userEvent.setup();
    renderWithProviders(<APIKeysPage />);
    await user.click(
      await screen.findByRole("button", { name: "Show revoked (1)" }),
    );
    expect(screen.getByText("deploy02")).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Actions" })).toBeNull();
  });
});

describe("APIKeysPage — copying a new key", () => {
  // The create reads the list again; with nothing read before, that is a first
  // load, whose spinner took the page and the key with it.
  it("shows it when the list had failed to load", async () => {
    let answer: () => void = () => undefined;
    stubKeys(
      [],
      new Promise((resolve) => {
        answer = resolve;
      }),
    );
    const user = userEvent.setup();
    renderWithProviders(<APIKeysPage />);
    await screen.findByText("No API keys yet");
    await user.click(screen.getByRole("button", { name: "Create API key" }));
    const form = await screen.findByRole("dialog");
    await user.type(within(form).getByLabelText("Name"), "deploy02");
    await user.click(within(form).getByRole("button", { name: "Create key" }));
    await waitFor(() => {
      expect(screen.queryByText("No API keys yet")).toBeNull();
    });
    answer();
    expect(await screen.findByText("deploy02")).toBeInTheDocument();
    expect(screen.getByLabelText("API key")).toHaveValue("nxra_0000example");
  });

  // Shown once: on plain HTTP there is no navigator.clipboard, and the copy
  // comes from the dialog's own field, inside its focus trap. The dialog opens
  // on Copy, not the key: a screen reader would read it aloud.
  it("copies it on a plain-HTTP install", async () => {
    stubKeys([]);
    const user = userEvent.setup();
    renderWithProviders(<APIKeysPage />);
    await user.click(
      await screen.findByRole("button", { name: "Create API key" }),
    );
    const form = await screen.findByRole("dialog");
    await user.type(within(form).getByLabelText("Name"), "deploy02");
    await user.click(within(form).getByRole("button", { name: "Create key" }));
    const created = await screen.findByRole("dialog", {
      name: "API key created",
    });
    const copy = within(created).getByRole("button", { name: "Copy API key" });
    await waitFor(() => {
      expect(copy).toHaveFocus();
    });

    const http = servePlainHttp();
    try {
      await user.click(copy);
      expect(http.copied).toEqual(["nxra_0000example"]);
      expect(http.copiedFrom).toEqual([
        within(created).getByLabelText("API key"),
      ]);
      expect(within(created).queryByText(/Copy failed/)).toBeNull();
    } finally {
      http.restore();
    }
  });
});
