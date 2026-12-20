import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { apiClient } from "@/lib/api-client";
import { signOutForGood } from "@/test/late-toast-sessions";
import type { ClusterDirMapping } from "../api/mapping-queries";
import { DirMappingsCard } from "./DirMappingsCard";
import {
  CLUSTER,
  mappingRow,
  node,
  renderCard,
  setPermissions,
} from "./mappings-test-kit";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock(),
);
vi.mock("sonner", async () => (await import("@/test/mocks")).sonnerMock());

const mockedList = vi.mocked(apiClient.list);
const mockedPost = vi.mocked(apiClient.post);
const mockedPut = vi.mocked(apiClient.put);
const mockedDelete = vi.mocked(apiClient.delete);

const LIST_URL = `/api/v1/clusters/${CLUSTER}/dir-mappings`;

const share: ClusterDirMapping = {
  id: "share01",
  description: "Example share",
  digest: "d1",
  map: ["node=pve-01,path=/mnt/share"],
  node_checks: { "pve-01": [] },
  unchecked: {},
};

beforeEach(() => {
  vi.resetAllMocks();
  setPermissions(["view:cluster", "manage:cluster"]);
  mockedList.mockImplementation((path: string) =>
    path === LIST_URL
      ? Promise.resolve([share])
      : path === `/api/v1/clusters/${CLUSTER}/nodes`
        ? Promise.resolve([node("pve-01"), node("pve-02")])
        : Promise.reject(new Error(`unexpected list ${path}`)),
  );
  mockedPost.mockResolvedValue({ status: "ok" });
  mockedPut.mockResolvedValue({ status: "ok" });
  mockedDelete.mockResolvedValue({ status: "ok" });
});

afterEach(() => {
  signOutForGood();
});

// Without manage:cluster no row has an action, so the table keeps no column.
it("shows a viewer no Actions column", async () => {
  setPermissions(["view:cluster"]);
  renderCard(<DirMappingsCard clusterId={CLUSTER} />);
  await mappingRow("share01");
  expect(
    screen.queryByRole("columnheader", { name: "Actions" }),
  ).not.toBeInTheDocument();
});

// The writes go out as the server expects them: Add mapping posts the node
// and path, Add entry puts the WHOLE list with the listing's digest, and
// Remove entry on the last one deletes the mapping with that digest.
it("adds, extends and deletes a directory mapping", async () => {
  const user = userEvent.setup();
  renderCard(<DirMappingsCard clusterId={CLUSTER} />);
  await mappingRow("share01");

  await user.click(screen.getByRole("button", { name: /^Add mapping$/ }));
  let dialog = await screen.findByRole("dialog");
  await user.type(within(dialog).getByLabelText("Name"), "share02");
  await user.selectOptions(within(dialog).getByLabelText("Node"), "pve-02");
  // A system directory is refused before anything is sent.
  await user.type(within(dialog).getByLabelText("Path"), "/home/alice");
  expect(
    within(dialog).getByRole("button", { name: "Create mapping" }),
  ).toBeDisabled();
  await user.clear(within(dialog).getByLabelText("Path"));
  await user.type(within(dialog).getByLabelText("Path"), "/mnt/other");
  await user.click(
    within(dialog).getByRole("button", { name: "Create mapping" }),
  );
  await waitFor(() => {
    expect(mockedPost).toHaveBeenCalledWith(LIST_URL, {
      mapping_id: "share02",
      node: "pve-02",
      path: "/mnt/other",
    });
  });

  await user.click(
    within(await mappingRow("share01")).getByRole("button", {
      name: /Add entry/,
    }),
  );
  dialog = await screen.findByRole("dialog");
  await user.selectOptions(within(dialog).getByLabelText("Node"), "pve-02");
  await user.type(within(dialog).getByLabelText("Path"), "/srv/share");
  await user.click(within(dialog).getByRole("button", { name: "Save" }));
  await waitFor(() => {
    expect(mockedPut).toHaveBeenCalledWith(`${LIST_URL}/share01`, {
      map: ["node=pve-01,path=/mnt/share", "node=pve-02,path=/srv/share"],
      digest: "d1",
    });
  });

  // Removing the only entry of a mapping deletes the mapping.
  await user.click(screen.getByRole("button", { name: /Remove entry/ }));
  await user.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", {
      name: "Delete mapping",
    }),
  );
  await waitFor(() => {
    expect(mockedDelete).toHaveBeenCalledWith(`${LIST_URL}/share01?digest=d1`);
  });
});
