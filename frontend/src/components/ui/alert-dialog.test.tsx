import { useState } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogTitle,
} from "./alert-dialog";

/** An alert dialog whose Delete is disabled while its request is out. */
function HeldDialog() {
  const [pending, setPending] = useState(false);
  return (
    <AlertDialog open>
      <AlertDialogContent>
        <AlertDialogTitle>Delete linux01?</AlertDialogTitle>
        <AlertDialogDescription>It cannot be undone.</AlertDialogDescription>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction
            disabled={pending}
            onClick={(e) => {
              e.preventDefault();
              setPending(true);
            }}
          >
            Delete
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}

describe("AlertDialogAction", () => {
  // A disabled button is a place the focus trap cannot return to, so focus
  // that got out would stay out; the dialog itself always takes it back.
  it("hands focus to its dialog when it is disabled while focused", async () => {
    const user = userEvent.setup();
    render(<HeldDialog />);

    const action = screen.getByRole("button", { name: "Delete" });
    await user.click(action);

    expect(action).toBeDisabled();
    expect(screen.getByRole("alertdialog")).toHaveFocus();
  });
});
