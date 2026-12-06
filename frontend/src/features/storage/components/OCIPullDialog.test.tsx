import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { OCIPullDialog } from "./OCIPullDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

describe("OCIPullDialog, Query tags", () => {
  it("lists the repository's tags and pulls reference:tag", async () => {
    vi.mocked(apiClient.list).mockResolvedValue(["3.19", "latest"]);
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "", status: "ok" });
    const user = setupUser();
    renderWithProviders(
      <OCIPullDialog
        clusterId="c1"
        storageId="s1"
        open
        onOpenChange={vi.fn()}
      />,
    );

    await user.type(
      screen.getByLabelText("Image reference"),
      "docker.io/library/alpine",
    );
    await user.click(screen.getByRole("button", { name: "Query tags" }));
    await waitFor(() => {
      expect(apiClient.list).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/storage/s1/oci-tags?reference=docker.io%2Flibrary%2Falpine",
      );
    });
    await waitFor(() => {
      expect(document.querySelectorAll("#oci-tag-options option")).toHaveLength(
        2,
      );
    });
    await user.type(screen.getByLabelText("Tag"), "3.19");
    await user.click(screen.getByRole("button", { name: "Pull image" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/storage/s1/oci-pull",
        { reference: "docker.io/library/alpine:3.19" },
      );
    });
  });

  // Typing the placeholder must not split at the first colon: only leaving the field does.
  it("splits a typed repo:tag when the field is left, not while typing", async () => {
    vi.mocked(apiClient.post).mockResolvedValue({ upid: "", status: "ok" });
    const user = setupUser();
    renderWithProviders(
      <OCIPullDialog
        clusterId="c1"
        storageId="s1"
        open
        onOpenChange={vi.fn()}
      />,
    );
    const ref = screen.getByLabelText("Image reference");
    await user.type(ref, "docker.io/library/nginx:latest");
    expect(ref).toHaveValue("docker.io/library/nginx:latest");
    expect(screen.getByRole("button", { name: "Pull image" })).toBeDisabled();

    await user.tab();
    expect(ref).toHaveValue("docker.io/library/nginx");
    expect(screen.getByLabelText("Tag")).toHaveValue("latest");
    await user.click(screen.getByRole("button", { name: "Pull image" }));
    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/clusters/c1/storage/s1/oci-pull",
        { reference: "docker.io/library/nginx:latest" },
      );
    });
  });

  // A paste into a partly typed reference keeps all of it (a paste handler once kept the pasted part only).
  it("keeps a partly typed reference when text is pasted after it", async () => {
    const user = setupUser();
    renderWithProviders(
      <OCIPullDialog
        clusterId="c1"
        storageId="s1"
        open
        onOpenChange={vi.fn()}
      />,
    );
    const ref = screen.getByLabelText("Image reference");
    await user.type(ref, "ghcr.io/");
    await user.paste("owner/repo:v1");
    await user.tab();
    expect(ref).toHaveValue("ghcr.io/owner/repo");
    expect(screen.getByLabelText("Tag")).toHaveValue("v1");
  });
});
