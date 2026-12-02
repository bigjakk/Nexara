import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { PBSTokensTab } from "./PBSTokensTab";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const SECRET = "secret-sentinel-0001";

const SERVER = {
  id: "p1",
  name: "pbs01",
  api_url: "https://192.0.2.20:8007",
  token_id: "nexara@pbs!token01",
  tls_fingerprint: "",
  cluster_id: null,
  created_at: "",
  updated_at: "",
};

const USERS = [
  { userid: "alice@pbs", tokens: [{ tokenid: "alice@pbs!token02" }] },
  { userid: "nexara@pbs", tokens: [{ tokenid: "nexara@pbs!token01" }] },
];

function mount() {
  grantPermissions("view:pbs", "manage:pbs", "manage:access", "delete:pbs");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(
      String(path) === "/api/v1/pbs-servers" ? [SERVER] : USERS,
    ),
  );
  // The version the server answers: regenerate needs 3.3.7.
  vi.mocked(apiClient.get).mockResolvedValue({
    version: "4.2",
    release: "14",
    repoid: "0123abcd",
  });
  vi.mocked(apiClient.post).mockResolvedValue({
    status: "created",
    tokenid: "alice@pbs!token03",
    secret: SECRET,
  });
  vi.mocked(apiClient.put).mockResolvedValue({
    status: "regenerated",
    tokenid: "alice@pbs!token02",
    secret: SECRET,
  });
  return renderWithProviders(<PBSTokensTab pbsId="p1" />);
}

beforeEach(() => {
  vi.clearAllMocks();
});

describe("PBSTokensTab", () => {
  it("shows a new token's secret once and keeps it in no cache", async () => {
    const user = userEvent.setup();
    const { queryClient } = mount();

    await user.click(await screen.findByRole("button", { name: "Add" }));
    await user.type(screen.getByLabelText("Token name"), "token03");
    await user.click(screen.getByRole("button", { name: "Add" }));

    expect(await screen.findByText(SECRET)).toBeInTheDocument();
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/access/users/nexara%40pbs/token/token03",
      {},
    );

    await user.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByText(SECRET)).toBeNull();
    // The mutation that carried it is dropped with its dialog.
    await waitFor(() => {
      const held = JSON.stringify(
        queryClient
          .getMutationCache()
          .getAll()
          .map((m) => m.state.data),
      );
      expect(held).not.toContain(SECRET);
    });
  });

  it("regenerates another token after PBS's warning, and rotates Nexara's own instead", async () => {
    const user = userEvent.setup();
    const { queryClient } = mount();

    await user.click(
      await screen.findByRole("button", {
        name: "Regenerate secret alice@pbs!token02",
      }),
    );
    expect(
      screen.getByText(/All users of the previous token secret will lose access!/),
    ).toBeInTheDocument();
    expect(apiClient.put).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "Regenerate secret" }));
    expect(await screen.findByText(SECRET)).toBeInTheDocument();
    // The tab is still open and still observes the mutation: it holds no answer.
    await waitFor(() => {
      expect(
        JSON.stringify(
          queryClient
            .getMutationCache()
            .getAll()
            .map((m) => m.state.data),
        ),
      ).not.toContain(SECRET);
    });
    expect(apiClient.put).toHaveBeenCalledWith(
      "/api/v1/pbs-servers/p1/access/users/alice%40pbs/token/token02",
      { regenerate: true },
    );
    await user.click(screen.getByRole("button", { name: "Done" }));

    // Nexara's own token has Rotate and no Regenerate.
    expect(
      screen.queryByRole("button", {
        name: "Regenerate secret nexara@pbs!token01",
      }),
    ).toBeNull();
    await user.click(
      screen.getByRole("button", { name: "Rotate nexara@pbs!token01" }),
    );
    await user.click(screen.getByRole("button", { name: "Rotate" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/rotate-token",
      );
    });
  });

  // A stored expiry that is not midnight is the same day after the date input:
  // a comment-only edit sends the comment and no expiry.
  it("leaves an unchanged expiry out of a token edit", async () => {
    const user = userEvent.setup();
    mount();
    vi.mocked(apiClient.get).mockImplementation((path: unknown) =>
      Promise.resolve(
        String(path).includes("/token/")
          ? { tokenid: "alice@pbs!token02", expire: 1893456789, digest: "d1" }
          : { version: "4.2", release: "14", repoid: "0123abcd" },
      ),
    );

    await user.click(
      await screen.findByRole("button", { name: "Edit alice@pbs!token02" }),
    );
    const comment = await screen.findByLabelText("Comment");
    await user.type(comment, "c2");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => {
      expect(apiClient.put).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/access/users/alice%40pbs/token/token02",
        { comment: "c2", digest: "d1" },
      );
    });
  });
});
