import { afterEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type RFB from "@novnc/novnc";
import { renderWithProviders } from "@/test/test-utils";
import { FakeRfb } from "@/test/mocks";
import { ConsoleInputControls } from "./ConsoleInputControls";

function controls(rfb: FakeRfb) {
  return (
    <ConsoleInputControls
      rfb={rfb as unknown as RFB}
      name="linux01"
      className=""
      wordClassName=""
    />
  );
}

// A display whose focus goes to its canvas, as noVNC's does.
function display() {
  const rfb = new FakeRfb();
  const canvas = document.createElement("canvas");
  canvas.tabIndex = -1;
  document.body.append(canvas);
  rfb.focus.mockImplementation(() => {
    canvas.focus();
  });
  return { rfb, canvas };
}

afterEach(() => {
  FakeRfb.made.length = 0;
  for (const canvas of document.querySelectorAll("canvas")) canvas.remove();
});

async function openPaste() {
  const vnc = display();
  const user = userEvent.setup();
  renderWithProviders(controls(vnc.rfb));
  const paste = screen.getByRole("button", { name: "Paste text into console" });
  await user.click(paste);
  const dialog = await screen.findByRole("dialog");
  return { user, paste, dialog, ...vnc };
}

describe("ConsoleInputControls — paste", () => {
  // To go on typing into the guest. The dialog's focus trap undoes a focus()
  // made while it is still open, so it is made as the dialog closes.
  it("gives focus to the console once the text is sent", async () => {
    const { user, dialog, canvas } = await openPaste();
    await user.type(within(dialog).getByRole("textbox"), "ls");

    await user.click(within(dialog).getByRole("button", { name: "Send" }));

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    expect(document.activeElement).toBe(canvas);
  });

  it("gives focus back to the Paste button when cancelled", async () => {
    const { user, paste, dialog, rfb } = await openPaste();

    await user.click(within(dialog).getByRole("button", { name: "Cancel" }));

    await waitFor(() => {
      expect(document.activeElement).toBe(paste);
    });
    expect(rfb.focus).not.toHaveBeenCalled();
  });
});

/** A display as the consoles make one: scaled. */
function scaled() {
  const rfb = new FakeRfb();
  rfb.scaleViewport = true;
  rfb.resizeSession = false;
  return rfb;
}

describe("ConsoleInputControls — scale", () => {
  // A reconnect brings a new display, which the consoles start scaled.
  it("keeps the chosen mode on the next display", async () => {
    const user = userEvent.setup();
    const { rerender } = renderWithProviders(controls(scaled()));
    await user.click(screen.getByRole("button", { name: "Scale" }));

    const next = scaled();
    rerender(controls(next));

    expect(next).toMatchObject({ scaleViewport: false, resizeSession: true });
    expect(screen.getByRole("button", { name: "Resize" })).toBeInTheDocument();
  });

  // The staff window unmounts the controls while minimized; its display
  // stays in the mode it had.
  it("takes the mode of a display it mounts on", () => {
    const rfb = new FakeRfb();
    rfb.scaleViewport = false;
    rfb.resizeSession = true;
    renderWithProviders(controls(rfb));

    expect(rfb).toMatchObject({ scaleViewport: false, resizeSession: true });
    expect(screen.getByRole("button", { name: "Resize" })).toBeInTheDocument();
  });
});
