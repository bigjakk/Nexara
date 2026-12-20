import { beforeEach, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import { setupUser } from "@/test/user";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { apiClient } from "@/lib/api-client";
import { ImportVMDialog } from "./ImportVMDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

beforeEach(() => {
  vi.mocked(apiClient.list).mockResolvedValue([]);
});

// An import is offered on manage:vm_import and manage:vm, but a URL download
// into a store takes manage:storage even for an OVA, and so does adding the
// import content type the empty source list asks for. An upload, and
// registering an ESXi source, take manage:vm_import.
it.each<[string, string[], boolean]>([
  ["manage:vm_import", ["manage:vm_import"], false],
  ["manage:storage too", ["manage:vm_import", "manage:storage"], true],
])("for a role holding %s", async (_, grants, storage) => {
  grantPermissions(...grants);
  renderWithProviders(
    <ImportVMDialog open onOpenChange={vi.fn()} clusterId="c1" />,
  );

  const advice = await screen.findByText(/^No import-capable storage found\./);
  expect(advice).toHaveTextContent(/register an ESXi source/i);
  expect(screen.queryByText(/content type to a directory/) !== null).toBe(
    storage,
  );
  expect(
    screen.queryByRole("button", { name: "Download OVA from URL" }) !== null,
  ).toBe(storage);
  expect(
    screen.getByRole("button", { name: "Upload OVA" }),
  ).toBeInTheDocument();
});

// Proxmox imports a guest only from an OVA or OVF file or ESXi, so a bare
// disk image in the store is not offered as one, and the list says why.
it("offers no bare disk image as a source", async () => {
  grantPermissions("manage:vm_import");
  vi.mocked(apiClient.list).mockImplementation((path) =>
    Promise.resolve(
      String(path).includes("vm-import-sources")
        ? [
            {
              storage: "store01",
              type: "dir",
              content: "import",
              shared: true,
              node: "pve-01",
            },
          ]
        : [],
    ),
  );
  vi.mocked(apiClient.get).mockResolvedValue({
    node: "pve-01",
    storage: "store01",
    items: [
      { volid: "store01:import/linux01.ova", size: 0 },
      { volid: "store01:import/linux02.qcow2", size: 0 },
    ],
  });
  renderWithProviders(
    <ImportVMDialog open onOpenChange={vi.fn()} clusterId="c1" />,
  );
  const source = await screen.findByRole("option", {
    name: "store01 (shared)",
  });
  await setupUser().selectOptions(
    source.closest("select") as HTMLSelectElement,
    "store01 (shared)",
  );

  expect(
    await screen.findByRole("option", { name: "linux01.ova" }),
  ).toBeInTheDocument();
  expect(screen.queryByRole("option", { name: "linux02.qcow2" })).toBeNull();
  expect(screen.getByText(/Disk images aren't listed/)).toBeInTheDocument();
});
