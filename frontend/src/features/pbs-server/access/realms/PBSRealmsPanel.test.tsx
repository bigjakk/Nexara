import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSRealmsPanel } from "./PBSRealmsPanel";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const REALMS = [
  { realm: "pam", type: "pam", comment: "c0", default: true },
  { realm: "realm01", type: "openid", comment: "c1" },
];

const OPENID = {
  realm: "realm01",
  "issuer-url": "https://192.0.2.50",
  "client-id": "client01",
  "client-key-set": true,
  comment: "c1",
  save_token: "v1.token01",
};

function mount() {
  grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(String(path).includes("/access/domains") ? REALMS : []),
  );
  vi.mocked(apiClient.get).mockResolvedValue(OPENID);
  vi.mocked(apiClient.put).mockResolvedValue({ status: "updated" });
  renderWithProviders(<PBSRealmsPanel pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSRealmsPanel", () => {
  it("lists the realms with no Remove on pam, and an OpenID edit sends the changed key and the save token", async () => {
    const user = userEvent.setup();
    mount();

    expect(await screen.findByText("Linux PAM")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove pam" })).toBeNull();

    await user.click(screen.getByRole("button", { name: "Edit realm01" }));
    const comment = await screen.findByLabelText("Comment");
    await waitFor(() => {
      expect(comment).toHaveValue("c1");
    });
    await user.clear(comment);
    await user.type(comment, "c2");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/domains/openid/realm01",
        { comment: "c2", save_token: "v1.token01" },
      );
    });
  });

  // As in Proxmox VE's editor: the Prompt is free text, and the stored key can be
  // removed, which also answers a moved issuer.
  it("sends a prompt of its own and removes the stored client key, even with a moved issuer", async () => {
    const user = userEvent.setup();
    mount();
    await user.click(
      await screen.findByRole("button", { name: "Edit realm01" }),
    );
    const issuer = await screen.findByLabelText("Issuer URL");
    await waitFor(() => {
      expect(issuer).toHaveValue("https://192.0.2.50");
    });
    await user.clear(issuer);
    await user.type(issuer, "https://192.0.2.51");
    await user.type(screen.getByLabelText("Prompt"), "login_hint01");
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(screen.getByLabelText("Remove the stored client key"));
    expect(screen.queryByText(/Enter the client key again/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/domains/openid/realm01",
        {
          "issuer-url": "https://192.0.2.51",
          prompt: "login_hint01",
          delete: ["client-key"],
          save_token: "v1.token01",
        },
      );
    });
  });
});
