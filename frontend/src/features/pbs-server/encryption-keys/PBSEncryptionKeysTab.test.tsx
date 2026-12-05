import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { PBSEncryptionKeysTab } from "./PBSEncryptionKeysTab";
import { keyFileProblem } from "./key-file";
import type { PBSSyncKey } from "./pbs-key-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const DIGEST = "d".repeat(64);
const KEYS: PBSSyncKey[] = [
  { id: "hzkey01", created: 1, modified: 1, digest: DIGEST },
  {
    id: "hzkey02",
    created: 1,
    modified: 1,
    "archived-at": 5,
    digest: DIGEST,
  },
];
const SECRET = "c2VjcmV0LWtleS1tYXRlcmlhbA==";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:pbs", "manage:pbs", "delete:pbs", "delete:backup");
  vi.mocked(apiClient.list).mockResolvedValue(KEYS);
  vi.mocked(apiClient.post).mockResolvedValue({
    id: "hzkey03",
    key: { data: SECRET },
  });
});

describe("PBSEncryptionKeysTab", () => {
  // The key is shown once and only a Close dismisses it; the mutation cache
  // keeps no copy; Remove is offered for an archived key alone.
  it("shows an added key once, keeps no copy and offers Remove for archived keys only", async () => {
    const user = setupUser();
    const { queryClient } = renderWithProviders(
      <PBSEncryptionKeysTab pbsId="p1" />,
    );

    expect(
      await screen.findByRole("button", { name: "Remove key hzkey02" }),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Remove key hzkey01" }),
    ).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add" }));
    await user.type(await screen.findByLabelText("Key ID"), "hzkey03");
    await user.click(screen.getByRole("button", { name: "Add" }));

    const key = await screen.findByTestId("encryption-key");
    expect(key).toHaveValue(JSON.stringify({ data: SECRET }));
    // Only the Close button dismisses it: no X.
    expect(screen.getAllByRole("button", { name: "Close" })).toHaveLength(1);
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/encryption-keys",
      { key_id: "hzkey03" },
    );
    expect(
      screen.getByRole("button", { name: "Copy key" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Download" }),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(
        JSON.stringify(
          queryClient
            .getMutationCache()
            .getAll()
            .map((m) => m.state),
        ),
      ).not.toContain(SECRET);
    });

    await userEvent.keyboard("{Escape}");
    expect(screen.getByTestId("encryption-key")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByTestId("encryption-key")).not.toBeInTheDocument();
  });
});

describe("keyFileProblem", () => {
  // PBS's own check of an uploaded file: JSON, an object, with `data`.
  it.each([
    ['{"data":"x"}', null],
    ["not json", "json"],
    ['{"kdf":null}', "data"],
    ["[1]", "data"],
  ])("%s", (text, want) => {
    expect(keyFileProblem(text)).toBe(want);
  });
});
