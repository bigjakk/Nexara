import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { ReassignDialog } from "./ReassignDialog";

const guests = [
  { id: "g1", vmid: 101, name: "linux01", node_id: "n1", template: false },
  { id: "g2", vmid: 102, name: "linux02", node_id: "n1", template: false },
  { id: "g3", vmid: 103, name: "linux03", node_id: "n1", template: true },
  { id: "g4", vmid: 104, name: "linux04", node_id: "n2", template: false },
];

describe("ReassignDialog", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  // One wiring test for both kinds: the target list is Proxmox's filter, the
  // key is the lowest free one on the target, and both digests are sent.
  it.each([
    ["vm", "qemu", "scsi0", "scsi", "disks/reassign", "disk", "target_disk"],
    ["ct", "lxc", "mp0", "mp", "volumes/reassign", "volume", "target_volume"],
  ] as const)(
    "a %s sends both digests and the first free key",
    async (kind, type, key, family, route, sourceField, targetField) => {
      vi.spyOn(apiClient, "list").mockResolvedValue(
        guests.map((g) => ({ ...g, type })),
      );
      vi.spyOn(apiClient, "get").mockImplementation((path: string) =>
        Promise.resolve(
          path.includes("/g2/")
            ? { [`${family}0`]: "store01:a", digest: "bb" }
            : { [key]: "store01:b", digest: "later" },
        ),
      );
      const post = vi
        .spyOn(apiClient, "post")
        .mockResolvedValue({ upid: "", status: "dispatched" });
      const user = userEvent.setup();
      renderWithProviders(
        <ReassignDialog
          kind={kind}
          clusterId="c1"
          guestId="g1"
          diskKey={key}
          digest="aa"
        />,
      );
      await user.click(screen.getByRole("button", { name: /^Reassign /i }));

      // Itself, a template and a guest on another node are not offered.
      const select = await screen.findByLabelText("Target guest");
      await screen.findByRole("option", { name: "linux02 (102)" });
      expect(screen.queryByRole("option", { name: /linux0[134]/ })).toBeNull();
      await user.selectOptions(select, "g2");
      const submit = screen.getByRole("button", {
        name: /^Reassign (disk|volume)$/,
      });
      await vi.waitFor(() => {
        expect(submit).toBeEnabled();
      });
      await user.click(submit);

      const path = `/api/v1/clusters/c1/${kind === "vm" ? "vms" : "containers"}/g1/${route}`;
      expect(post).toHaveBeenCalledWith(path, {
        target_vmid: 102,
        digest: "aa",
        target_digest: "bb",
        [sourceField]: key,
        [targetField]: `${family}1`,
      });
    },
  );

  // A refused digest is not retried with the cached ones: Reload reads both
  // configs again and closes, to be reopened from the refreshed row.
  it("offers Reload on a 409 and closes", async () => {
    vi.spyOn(apiClient, "list").mockResolvedValue(
      guests.map((g) => ({ ...g, type: "qemu" })),
    );
    const get = vi
      .spyOn(apiClient, "get")
      .mockResolvedValue({ scsi0: "store01:a", digest: "bb" });
    vi.spyOn(apiClient, "post").mockRejectedValue(
      new ApiClientError(409, {
        error: "conflict",
        message: "detected modified configuration",
      }),
    );
    const user = userEvent.setup();
    renderWithProviders(
      <ReassignDialog
        kind="vm"
        clusterId="c1"
        guestId="g1"
        diskKey="scsi0"
        digest="aa"
      />,
    );
    await user.click(screen.getByRole("button", { name: /^Reassign /i }));
    await screen.findByRole("option", { name: "linux02 (102)" });
    await user.selectOptions(screen.getByLabelText("Target guest"), "g2");
    const submit = screen.getByRole("button", { name: "Reassign disk" });
    await vi.waitFor(() => {
      expect(submit).toBeEnabled();
    });
    await user.click(submit);
    await user.click(await screen.findByRole("button", { name: /Reload/ }));
    await vi.waitFor(() => {
      expect(screen.queryByLabelText("Target guest")).toBeNull();
    });
    expect(get).toHaveBeenCalled();
  });
});
