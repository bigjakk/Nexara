import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import type { usePBSEncryptionKeys } from "@/features/pbs-server/encryption-keys/pbs-key-queries";
import { renderWithProviders } from "@/test/test-utils";
import { newSyncJobForm } from "../lib/sync-job";
import { SyncJobEncryptionTab } from "./SyncJobEncryptionTab";

const keys = {
  data: [{ id: "hzkey01", created: 1, modified: 1, digest: "d" }],
  isError: false,
} as unknown as ReturnType<typeof usePBSEncryptionKeys>;

describe("SyncJobEncryptionTab", () => {
  // Keys are manage:pbs's: without it the pickers are shut and say why.
  it.each([
    [true, false],
    [false, true],
  ])("with manage:pbs %s the checkbox is disabled: %s", (canManage, shut) => {
    renderWithProviders(
      <SyncJobEncryptionTab
        form={newSyncJobForm("pull", "")}
        keys={keys}
        canManage={canManage}
        onChange={() => undefined}
      />,
    );
    const box = screen.getByRole("checkbox");
    expect(box.hasAttribute("disabled")).toBe(shut);
    expect(screen.queryByText(/needs manage:pbs/) !== null).toBe(shut);
  });
});
