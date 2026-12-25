import { expect, it, vi } from "vitest";
import { act, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ApiClientError } from "@/lib/api-client";
import { renderWithProviders } from "@/test/test-utils";
import type { CreateAPIKeyResponse } from "@/types/api";
import { CreateAPIKeyDialog } from "./CreateAPIKeyDialog";

// The hooks behind it raise no toast, so a form closed early lost the failure,
// or showed it when it was next opened.
it("stays open while a create is out, and shows its failure", async () => {
  const user = userEvent.setup();
  const onOpenChange = vi.fn();
  let fail: (err: Error) => void = () => undefined;
  const create = () =>
    new Promise<CreateAPIKeyResponse>((_resolve, reject) => {
      fail = reject;
    });
  const dialog = (pending: boolean) => (
    <CreateAPIKeyDialog
      open
      onOpenChange={onOpenChange}
      create={create}
      pending={pending}
      fallbackFocus={() => null}
    />
  );
  const { rerender } = renderWithProviders(dialog(false));
  await user.type(screen.getByLabelText("Name"), "deploy01");
  await user.click(screen.getByRole("button", { name: "Create key" }));
  rerender(dialog(true));

  expect(screen.getByRole("button", { name: "Cancel" })).toBeDisabled();
  await user.keyboard("{Escape}");
  expect(onOpenChange).not.toHaveBeenCalled();

  await act(async () => {
    fail(
      new ApiClientError(409, { error: "conflict", message: "Too many keys" }),
    );
    await Promise.resolve();
  });
  expect(screen.getByText("Too many keys")).toBeVisible();
});
