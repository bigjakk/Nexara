import { beforeEach, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { renderWithProviders } from "@/test/test-utils";
import { fill, setupUser } from "@/test/user";
import { apiClient } from "@/lib/api-client";
import { EsxiSourceForm } from "./EsxiSourceForm";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

beforeEach(() => {
  vi.mocked(apiClient.post).mockResolvedValue({ status: "created" });
});

// ESXIEdit.js splits "server:port" and sends the port as its own setting.
it("sends the port typed after the server as port", async () => {
  const user = setupUser();
  renderWithProviders(
    <EsxiSourceForm clusterId="c1" onRegistered={vi.fn()} onCancel={vi.fn()} />,
  );
  fill(screen.getByLabelText("Storage ID"), "esxi01");
  fill(screen.getByLabelText("Server"), "esxi.example.com:8443");
  fill(screen.getByLabelText("Username"), "root");
  fill(screen.getByLabelText("Password"), "not-a-real-password");
  await user.click(screen.getByRole("button", { name: "Register source" }));
  await waitFor(() => {
    expect(apiClient.post).toHaveBeenCalledWith(
      "/api/v1/clusters/c1/vm-import-sources/esxi",
      expect.objectContaining({ server: "esxi.example.com", port: 8443 }),
    );
  });
});
