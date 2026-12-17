import { afterEach, describe, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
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

describe("ConsoleInputControls — device keyboard", () => {
  // jsdom matches no media query; a touch screen matches this one.
  function touchScreen() {
    vi.stubGlobal(
      "matchMedia",
      vi.fn().mockImplementation((query: string) => ({
        matches: query === "(pointer: coarse)",
        media: query,
        addEventListener: () => undefined,
        removeEventListener: () => undefined,
      })),
    );
  }

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it.each([
    ["without", false],
    ["with", true],
  ])("is offered %s a touch screen", (_n, touch) => {
    if (touch) touchScreen();
    renderWithProviders(controls(scaled()));
    expect(
      screen.queryByRole("button", { name: "Show keyboard" }) !== null,
    ).toBe(touch);
  });

  // A phone reports text only as the field's new value; named keys come as
  // keys. While it is up, a tap on the screen must not take the focus, and
  // the full-screen consoles fit above it.
  it("types what the device's keyboard enters into the console", async () => {
    touchScreen();
    vi.stubGlobal(
      "visualViewport",
      Object.assign(new EventTarget(), { height: 400 }),
    );
    const rfb = scaled();
    rfb.focusOnClick = true;
    const user = userEvent.setup();
    renderWithProviders(controls(rfb));
    const height = () =>
      document.documentElement.style.getPropertyValue(
        "--console-visible-height",
      );

    await user.click(screen.getByRole("button", { name: "Show keyboard" }));
    const field = document.activeElement;
    if (!(field instanceof HTMLTextAreaElement)) throw new Error("no field");
    expect(rfb.focusOnClick).toBe(false);
    expect(height()).toBe("400px");

    fireEvent.change(field, { target: { value: `${field.value}ls` } });
    fireEvent.change(field, { target: { value: field.value.slice(0, -1) } });
    expect(fireEvent.keyDown(field, { key: "Enter" })).toBe(false);
    // A hardware keyboard's shortcut goes to the guest with its modifier.
    expect(
      fireEvent.keyDown(field, { key: "c", code: "KeyC", ctrlKey: true }),
    ).toBe(false);
    expect(rfb.sendKey.mock.calls).toEqual([
      [0x6c, "KeyL", true],
      [0x6c, "KeyL", false],
      [0x73, "KeyS", true],
      [0x73, "KeyS", false],
      [0xff08, "Backspace", true],
      [0xff08, "Backspace", false],
      [0xff0d, "Enter", true],
      [0xff0d, "Enter", false],
      [0xffe3, "ControlLeft", true],
      [0x63, "KeyC", true],
      [0x63, "KeyC", false],
      [0xffe3, "ControlLeft", false],
    ]);

    await user.click(screen.getByRole("button", { name: "Hide keyboard" }));
    expect(document.activeElement).not.toBe(field);
    expect(rfb.focusOnClick).toBe(true);
    expect(height()).toBe("");
    // What was typed (a password at a login prompt) is not kept.
    expect(field.value).toMatch(/^_+$/);
  });

  // Android's Back puts the keyboard away without taking the focus. A refill
  // refocuses the field with the keyboard up, and may dip it: not a Back.
  it.each([
    ["after the keyboard covered it", 1, [0.5, 1], false],
    ["when it was up as the field took focus", 0.5, [1], true],
  ])(
    "takes a whole screen as the keyboard put away only %s",
    async (_n, start, steps, stillShown) => {
      touchScreen();
      const viewport = Object.assign(new EventTarget(), {
        height: window.innerHeight * start,
      });
      vi.stubGlobal("visualViewport", viewport);
      const user = userEvent.setup();
      renderWithProviders(controls(scaled()));
      await user.click(screen.getByRole("button", { name: "Show keyboard" }));

      for (const step of steps) {
        viewport.height = window.innerHeight * step;
        act(() => {
          viewport.dispatchEvent(new Event("resize"));
        });
      }

      expect(
        screen.getByRole("button", {
          name: stillShown ? "Hide keyboard" : "Show keyboard",
        }),
      ).toBeInTheDocument();
    },
  );
});
