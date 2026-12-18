import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import { useState, type ReactElement } from "react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { setupUser } from "@/test/user";
import { CloneDialog } from "./CloneDialog";
import { CloneToTemplateDialog } from "./CloneToTemplateDialog";
import { CreateCTDialog } from "./CreateCTDialog";
import { CreateVMDialog } from "./CreateVMDialog";
import { DeployTemplateDialog } from "./DeployTemplateDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);

const CLUSTER = "cluster01";
const close = () => undefined;
const guest = {
  clusterId: CLUSTER,
  resourceId: "guest-01",
  kind: "vm" as const,
  sourceName: "linux01",
};

function proxmoxSuggests5000() {
  vi.mocked(apiClient.get).mockImplementation((path) =>
    Promise.resolve(String(path).endsWith("/next-vmid") ? { vmid: 5000 } : []),
  );
  vi.mocked(apiClient.list).mockResolvedValue([]);
}

// Every dialog that makes a guest fills in Proxmox's suggestion (useSuggestedVMID), not
// the lowest ID the inventory leaves free, which is 100 here. `name`: the label of the
// name it suggests as well.
describe.each<{
  dialog: string;
  label: string;
  name?: string;
  element: ReactElement;
}>([
  {
    dialog: "CreateVMDialog",
    label: "VMID",
    element: <CreateVMDialog open onOpenChange={close} clusterId={CLUSTER} />,
  },
  {
    dialog: "CreateCTDialog",
    label: "VMID",
    element: <CreateCTDialog open onOpenChange={close} clusterId={CLUSTER} />,
  },
  {
    dialog: "CloneDialog",
    label: "New VMID",
    element: <CloneDialog open onOpenChange={close} {...guest} />,
  },
  {
    dialog: "CloneToTemplateDialog",
    label: "New VMID",
    name: "Template name",
    element: <CloneToTemplateDialog open onOpenChange={close} {...guest} />,
  },
  {
    dialog: "DeployTemplateDialog",
    label: "New VMID",
    name: "Name",
    element: (
      <DeployTemplateDialog
        open
        onOpenChange={close}
        clusterId={CLUSTER}
        vmId="guest-01"
        kind="vm"
        templateName="linux01"
      />
    ),
  },
])("$dialog", ({ label, name, element }) => {
  it("fills in the VMID Proxmox suggests", async () => {
    proxmoxSuggests5000();
    renderWithProviders(element);
    await waitFor(() => {
      expect(screen.getByLabelText(label)).toHaveValue(5000);
    });
  });

  // An emptied field was filled again at once, so what was typed next went after
  // the suggestion: Deploy's name came out as "<template>-clone" + the name typed.
  it("keeps what the user types in place of its suggestions", async () => {
    proxmoxSuggests5000();
    const user = setupUser();
    renderWithProviders(element);
    await waitFor(() => {
      expect(screen.getByLabelText(label)).toHaveValue(5000);
    });
    const typed: [string, string][] = [[label, "123"]];
    if (name) typed.push([name, "linux02"]);
    for (const [field, text] of typed) {
      await user.clear(screen.getByLabelText(field));
      await user.type(screen.getByLabelText(field), text);
      expect(screen.getByLabelText(field)).toHaveDisplayValue(text);
    }
  });
});

// Cancel resets Deploy's fields, so a reopen fills in Proxmox's new answer. The parent
// owns `open`, as the detail page and the context menu do.
it("DeployTemplateDialog fills in a fresh VMID when reopened after Cancel", async () => {
  let next = 5000;
  vi.mocked(apiClient.get).mockImplementation((path) =>
    Promise.resolve(String(path).endsWith("/next-vmid") ? { vmid: next } : []),
  );
  vi.mocked(apiClient.list).mockResolvedValue([]);
  function Parent() {
    const [open, setOpen] = useState(true);
    return (
      <>
        <button
          onClick={() => {
            setOpen(true);
          }}
        >
          Deploy
        </button>
        <DeployTemplateDialog
          open={open}
          onOpenChange={setOpen}
          clusterId={CLUSTER}
          vmId="guest-01"
          kind="vm"
          templateName="linux01"
        />
      </>
    );
  }
  const user = setupUser();
  renderWithProviders(<Parent />);
  await waitFor(() => {
    expect(screen.getByLabelText("New VMID")).toHaveValue(5000);
  });
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  next = 5001;
  await user.click(screen.getByRole("button", { name: "Deploy" }));
  await waitFor(() => {
    expect(screen.getByLabelText("New VMID")).toHaveValue(5001);
  });
});
