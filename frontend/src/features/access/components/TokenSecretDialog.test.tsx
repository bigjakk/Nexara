import { describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { servePlainHttp } from "@/test/plain-http";
import { TokenSecretDialog } from "./TokenSecretDialog";

const SECRET = "00000000-0000-4000-8000-000000000001";

describe("TokenSecretDialog", () => {
  // On plain HTTP there is no navigator.clipboard: the copy comes from the
  // dialog's own field, as a field outside it would lose focus to the trap.
  // The dialog opens on Copy, not the field: a screen reader would read it.
  it("copies the secret on a plain-HTTP install", async () => {
    const user = userEvent.setup({ delay: null });
    render(
      <TokenSecretDialog
        fullTokenId="alice@pve!token01"
        secret={SECRET}
        onClose={vi.fn()}
      />,
    );

    const copy = screen.getByRole("button", { name: "Copy token secret" });
    await waitFor(() => {
      expect(copy).toHaveFocus();
    });

    const http = servePlainHttp();
    try {
      await user.click(copy);
      expect(http.copied).toEqual([SECRET]);
      expect(http.copiedFrom).toEqual([screen.getByLabelText("Token secret")]);
      expect(screen.queryByText(/Copy failed/)).toBeNull();
    } finally {
      http.restore();
    }
  });
});
