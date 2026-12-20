import { beforeEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import { apiClient } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import { grantPermissions } from "@/test/permissions";
import { fill, setupUser } from "@/test/user";
import { AddDatastoreDialog } from "./AddDatastoreDialog";
import { RemoveDatastoreDialog } from "./RemoveDatastoreDialog";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const UPID =
  "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:create-datastore:datastore01:root@pam:";

beforeEach(() => {
  vi.clearAllMocks();
  grantPermissions("view:pbs", "manage:pbs", "delete:pbs", "delete:backup");
  vi.mocked(apiClient.list).mockImplementation((path: unknown) =>
    Promise.resolve(
      String(path).includes("/s3-endpoints/")
        ? [{ name: "bucket01" }]
        : String(path).endsWith("/s3-endpoints")
          ? [{ id: "endpoint01", endpoint: "s3.example.com" }]
          : [],
    ),
  );
  vi.mocked(apiClient.get).mockResolvedValue({ version: "4.2", release: "14" });
  vi.mocked(apiClient.post).mockResolvedValue({ upid: UPID });
  vi.mocked(apiClient.delete).mockResolvedValue({ upid: UPID });
});

describe("AddDatastoreDialog", () => {
  // An S3 datastore names its endpoint and bucket as PBS's backend string, and
  // the task the create started is handed on. The fields are filled, not typed:
  // the dialog redraws whole on each keystroke, which took a loaded run past 15 s.
  it("adds an S3 datastore with its backend and follows the task", async () => {
    const user = setupUser();
    const onStarted = vi.fn();
    renderWithProviders(
      <AddDatastoreDialog pbsId="p1" onClose={vi.fn()} onStarted={onStarted} />,
    );

    fill(await screen.findByLabelText("Name"), "datastore01");
    await user.click(screen.getByRole("combobox", { name: "Datastore Type" }));
    await user.click(await screen.findByRole("option", { name: "S3" }));
    fill(screen.getByLabelText("Local Cache"), "/mnt/cache01");
    await user.click(screen.getByRole("combobox", { name: "S3 Endpoint ID" }));
    await user.click(await screen.findByRole("option", { name: "endpoint01" }));
    fill(screen.getByLabelText("Bucket"), "bucket01");
    await user.click(screen.getByRole("button", { name: "Add" }));

    await waitFor(() => {
      expect(apiClient.post).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/datastores",
        {
          name: "datastore01",
          path: "/mnt/cache01",
          backend: "type=s3,client=endpoint01,bucket=bucket01",
          "gc-schedule": "daily",
          "prune-schedule": "daily",
          "notification-mode": "notification-system",
        },
      );
    });
    await waitFor(() => {
      expect(onStarted).toHaveBeenCalledWith(UPID, "datastore01");
    });
  });
});

describe("RemoveDatastoreDialog", () => {
  // Nothing is sent before the name is typed, and destroy-data only when ticked.
  it("sends destroy-data only when ticked, after the typed name", async () => {
    const user = setupUser();
    renderWithProviders(
      <RemoveDatastoreDialog
        pbsId="p1"
        store="datastore01"
        s3
        onStarted={vi.fn()}
      />,
    );

    await user.click(await screen.findByRole("button", { name: "Remove" }));
    const dialog = await screen.findByRole("alertdialog");
    // Without manage:access the jobs and permissions PBS removes are not ours to remove.
    expect(
      within(dialog).getByText(/needs delete:backup and manage:access/),
    ).toBeInTheDocument();
    const confirm = within(dialog).getByRole("button", { name: "Remove" });
    expect(confirm).toBeDisabled();
    await user.type(within(dialog).getByRole("textbox"), "datastore01");
    await user.click(
      within(dialog).getByRole("checkbox", { name: /Remove data from S3/ }),
    );
    await user.click(confirm);

    await waitFor(() => {
      expect(apiClient.delete).toHaveBeenCalledWith(
        "/api/v1/pbs-servers/p1/datastores/datastore01?destroy-data=true",
      );
    });
  });
});
