import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { setupUser } from "@/test/user";
import { PBSRemotesTab } from "./PBSRemotesTab";
import { buildRemoteSave, remoteFormValues } from "./remote-form";
import type { PBSRemoteRead } from "./pbs-remote-queries";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const REMOTE: PBSRemoteRead = {
  name: "remote01",
  host: "192.0.2.10",
  "auth-id": "alice@pbs",
  comment: "site",
  save_token: "v1.token01",
};

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:backup", "manage:pbs", "delete:pbs");
  vi.mocked(apiClient.list).mockResolvedValue([REMOTE]);
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(
      path.endsWith("/remotes/remote01")
        ? REMOTE
        : { version: "4.2", release: "14" },
    ),
  );
  vi.mocked(apiClient.put).mockResolvedValue({});
});

describe("PBSRemotesTab", () => {
  // A changed host keeps Save off until the password is typed again; the PUT
  // carries only what changed, the password and the save token, the name in the path.
  it("asks for the password when the host changes and sends only the changes", async () => {
    const user = setupUser();
    renderWithProviders(<PBSRemotesTab pbsId="p1" />);

    await user.click(await screen.findByRole("button", { name: "Edit" }));
    const host = await screen.findByLabelText("Host");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.clear(host);
    await user.type(host, "192.0.2.11:8008");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.type(screen.getByLabelText("Password"), "password-value-01");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/remotes/remote01",
        {
          host: "192.0.2.11",
          port: 8008,
          password: "password-value-01",
          save_token: "v1.token01",
        },
      );
    });
  });
});

describe("buildRemoteSave", () => {
  // An emptied port, comment and fingerprint are cleared with delete.
  it("clears emptied fields and leaves unchanged ones out", () => {
    const original = { ...REMOTE, port: 8008, fingerprint: "AA" };
    const values = {
      ...remoteFormValues(original),
      host: "192.0.2.10",
      comment: "",
      fingerprint: "",
    };
    expect(buildRemoteSave(values, "remote01", original, true)).toEqual({
      name: "remote01",
      delete: ["port", "fingerprint", "comment"],
      save_token: "v1.token01",
    });
  });
});
