import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import {
  installMockWebSocket,
  MockWebSocket,
} from "@/features/console/console.mocks";
import { FakeRfb } from "@/test/mocks";
import { PortalConsole } from "./PortalConsole";

const { sessionEndedSpy } = vi.hoisted(() => ({ sessionEndedSpy: vi.fn() }));
vi.mock("@/features/console/lib/session-ended", async (importOriginal) => ({
  ...(await importOriginal<
    typeof import("@/features/console/lib/session-ended")
  >()),
  consoleSessionEnded: sessionEndedSpy,
}));

vi.mock("@novnc/novnc", async () => (await import("@/test/mocks")).rfbMock());

let mobile = false;
vi.mock("@/hooks/useIsMobile", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useIsMobile")>()),
  useIsMobile: () => mobile,
}));

function setVisibility(value: string) {
  Object.defineProperty(document, "visibilityState", {
    value,
    configurable: true,
  });
}

const MINT = "/api/v1/portal/machines/m1/console-token";
const TOKEN = "jwt-secret-value";

function stubMint(over: Record<string, unknown> = {}) {
  return stubApi(
    {},
    {
      [`POST ${MINT}`]: {
        token: TOKEN,
        expires_in: 60,
        ws_path: "/ws/vnc?portal_machine_id=m1",
        ...over,
      },
    },
  );
}

/** A console in a tab of its own, its controls in the page's toolbar. */
function InItsOwnTab() {
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  return (
    <>
      <header ref={setSlot} />
      <PortalConsole machineId="m1" running variant="page" toolbarSlot={slot} />
    </>
  );
}

/** A desktop's console dials by itself; a phone's waits for the tap. */
async function openConsole() {
  const user = userEvent.setup({ delay: null });
  const rendered = renderWithProviders(
    <PortalConsole machineId="m1" running />,
  );
  if (mobile) {
    await user.click(screen.getByRole("button", { name: "Open console" }));
  }
  await waitFor(() => {
    expect(MockWebSocket.instances).toHaveLength(1);
  });
  const ws = MockWebSocket.instances[0];
  if (ws === undefined) throw new Error("no socket");
  return { ws, user, ...rendered };
}

beforeEach(() => {
  installMockWebSocket();
  FakeRfb.made.length = 0;
});
afterEach(() => {
  mobile = false;
  Reflect.deleteProperty(document, "visibilityState");
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("PortalConsole", () => {
  it("opens the server's path with the token in the subprotocols only, and keeps it out of the cache", async () => {
    stubMint();
    const { ws, queryClient } = await openConsole();

    expect(ws.url).toMatch(/\/ws\/vnc\?portal_machine_id=m1$/);
    expect(ws.url).not.toContain(TOKEN);
    expect(ws.protocols).toEqual(["nexara.token", `nexara.token.${TOKEN}`]);
    expect(
      JSON.stringify([
        queryClient
          .getQueryCache()
          .getAll()
          .map((q) => q.state.data),
        queryClient
          .getMutationCache()
          .getAll()
          .map((m) => m.state.data),
      ]),
    ).not.toContain(TOKEN);

    act(() => {
      ws.deliverConnected();
    });
    expect(FakeRfb.made).toHaveLength(1);
    // The display's box has a height, or autoscale fits the width only.
    expect(document.querySelector(".aspect-video > div")).toHaveClass("h-full");
  });

  it("refuses a socket path that is not the console's", async () => {
    stubMint({ ws_path: "//evil.example.com/ws/vnc?x=1" });
    renderWithProviders(<PortalConsole machineId="m1" running />);
    expect(
      await screen.findByText("The console could not be opened."),
    ).toBeInTheDocument();
    expect(MockWebSocket.instances).toHaveLength(0);
  });

  it("says access was removed on 3003 and neither reconnects nor signs out", async () => {
    stubMint();
    const { ws } = await openConsole();
    act(() => {
      ws.deliverConnected();
      ws.deliverClose(3003);
    });

    expect(
      await screen.findByText("Your access to this console was removed."),
    ).toBeInTheDocument();
    expect(sessionEndedSpy).not.toHaveBeenCalled();
    // No way back in: not a Reconnect, not a new socket.
    expect(
      screen.queryByRole("button", { name: /Reconnect|Open console/ }),
    ).toBeNull();
    expect(MockWebSocket.instances).toHaveLength(1);
  });

  it.each([
    ["its code", { code: "too_many_consoles", message: "reworded" }],
    ["its text", { message: "Too many consoles are open. Close one." }],
  ])(
    "says when the machine has too many consoles open, by %s",
    async (_n, frame) => {
      stubMint();
      const { ws } = await openConsole();
      act(() => {
        ws.onmessage?.({
          data: JSON.stringify({ type: "error", ...frame }),
        } as MessageEvent);
      });
      expect(
        await screen.findByText(
          "Too many consoles are open for this machine. Close one and try again.",
        ),
      ).toBeInTheDocument();
    },
  );

  it("asks the app to check its session on 3000", async () => {
    stubMint();
    const { ws } = await openConsole();
    act(() => {
      ws.deliverClose(3000);
    });
    await waitFor(() => {
      expect(sessionEndedSpy).toHaveBeenCalledTimes(1);
    });
  });

  it.each([
    [
      "in its bar on a computer",
      false,
      <PortalConsole machineId="m1" running />,
    ],
    [
      "above it, full screen on a phone",
      true,
      <PortalConsole machineId="m1" running />,
    ],
    ["in the toolbar of its own tab", false, <InItsOwnTab />],
  ])(
    "sends the keys a keyboard cannot once it is up, %s",
    async (_n, phone, ui) => {
      mobile = phone;
      stubMint();
      const user = userEvent.setup({ delay: null });
      renderWithProviders(ui);
      if (phone) {
        await user.click(screen.getByRole("button", { name: "Open console" }));
      }
      await waitFor(() => {
        expect(MockWebSocket.instances).toHaveLength(1);
      });
      expect(screen.queryByRole("button", { name: "Keys" })).toBeNull();

      act(() => {
        MockWebSocket.instances[0]?.deliverConnected();
        FakeRfb.made[0]?.fire("connect");
      });
      await user.click(screen.getByRole("button", { name: "Keys" }));
      await user.click(screen.getByRole("menuitem", { name: "Ctrl+Alt+Del" }));
      expect(FakeRfb.made[0]?.sendCtrlAltDel).toHaveBeenCalledTimes(1);
    },
  );

  it("is not offered for a machine that is not running", () => {
    stubMint();
    renderWithProviders(<PortalConsole machineId="m1" running={false} />);
    expect(screen.getByRole("button", { name: "Open console" })).toBeDisabled();
    // On a computer it says so on the console's own dark screen.
    expect(
      screen
        .getByText("Start the machine to use its console.")
        .closest(".aspect-video"),
    ).not.toBeNull();
  });

  it("has one Close console for a screen reader while a phone's console is full screen", async () => {
    mobile = true;
    stubMint();
    await openConsole();
    expect(
      screen.getAllByRole("button", { name: "Close console" }),
    ).toHaveLength(1);
    // Still there in the page's own copy, only out of the a11y tree.
    expect(document.querySelectorAll("[inert]")).toHaveLength(1);
  });

  it("keeps the keyboard's place through Close and Open on a desktop", async () => {
    stubMint();
    const { user } = await openConsole();
    screen.getByRole("button", { name: "Close console" }).focus();
    await user.keyboard("{Enter}");
    expect(document.activeElement).toHaveTextContent("Open console");
    await user.keyboard("{Enter}");
    expect(document.activeElement).toHaveTextContent("Close console");
  });

  it("keeps its own Close console on a desktop", async () => {
    stubMint();
    await openConsole();
    expect(
      screen.getAllByRole("button", { name: "Close console" }),
    ).toHaveLength(1);
    expect(document.querySelectorAll("[inert]")).toHaveLength(0);
  });
  it.each([
    ["on a phone, until the tap", () => (mobile = true), {}],
    [
      "in a tab not looked at yet",
      () => {
        setVisibility("hidden");
      },
      {},
    ],
    ["while its panel is off screen", () => undefined, { active: false }],
  ])("does not dial by itself %s", async (_n, arrange, props) => {
    arrange();
    stubMint();
    renderWithProviders(<PortalConsole machineId="m1" running {...props} />);
    expect(
      await screen.findByRole("button", { name: "Open console" }),
    ).toBeEnabled();
    expect(MockWebSocket.instances).toHaveLength(0);
  });

  it("dials when first looked at", async () => {
    setVisibility("hidden");
    stubMint();
    renderWithProviders(<PortalConsole machineId="m1" running />);
    setVisibility("visible");
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    await waitFor(() => {
      expect(MockWebSocket.instances).toHaveLength(1);
    });
  });

  it.each([
    [
      "too many consoles",
      "Too many consoles are open for this machine. Close one and try again.",
      (ws: MockWebSocket) => {
        ws.onmessage?.({
          data: JSON.stringify({ type: "error", code: "too_many_consoles" }),
        } as MessageEvent);
      },
    ],
    [
      "its access removed",
      "Your access to this console was removed.",
      (ws: MockWebSocket) => {
        ws.deliverClose(3003);
      },
    ],
  ])(
    "stays down after %s, through a start and a settled request",
    async (_n, text, refuse) => {
      stubMint();
      const { ws, rerender } = await openConsole();
      act(() => {
        refuse(ws);
      });
      expect(await screen.findByText(text)).toBeInTheDocument();

      rerender(<PortalConsole machineId="m1" running wake={1} />);
      rerender(<PortalConsole machineId="m1" running={false} wake={1} />);
      rerender(<PortalConsole machineId="m1" running wake={1} />);
      // A dial would show "Connecting…" at once, before any socket.
      expect(screen.queryByText("Connecting…")).toBeNull();
      expect(screen.getByText(text)).toBeInTheDocument();
      expect(MockWebSocket.instances).toHaveLength(1);
    },
  );

  it("dials again when the machine starts and when a power request settles, until closed", async () => {
    stubMint();
    const user = userEvent.setup({ delay: null });
    const { rerender } = renderWithProviders(
      <PortalConsole machineId="m1" running={false} />,
    );
    expect(MockWebSocket.instances).toHaveLength(0);

    rerender(<PortalConsole machineId="m1" running />);
    await waitFor(() => {
      expect(MockWebSocket.instances).toHaveLength(1);
    });
    // A container's restart drops its console without the machine being seen stopped.
    act(() => {
      MockWebSocket.instances[0]?.deliverConnected();
      FakeRfb.made[0]?.fire("connect");
      FakeRfb.made[0]?.fire("disconnect");
    });
    expect(await screen.findByText("The console closed.")).toBeInTheDocument();
    rerender(<PortalConsole machineId="m1" running wake={1} />);
    await waitFor(() => {
      expect(MockWebSocket.instances).toHaveLength(2);
    });

    await user.click(screen.getByRole("button", { name: "Close console" }));
    rerender(<PortalConsole machineId="m1" running wake={2} />);
    rerender(<PortalConsole machineId="m1" running={false} wake={2} />);
    rerender(<PortalConsole machineId="m1" running wake={2} />);
    expect(screen.getByRole("button", { name: "Open console" })).toBeEnabled();
    expect(MockWebSocket.instances).toHaveLength(2);
  });

  it("moves the console to a tab of its own, and back on Open here", async () => {
    stubMint();
    const { ws, user } = await openConsole();
    const link = screen.getByRole("link", { name: "Open in new tab" });
    expect(link).toHaveAttribute("href", "/portal/machines/m1/console");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener");
    // jsdom cannot open the tab; the page's own handler still runs.
    link.addEventListener("click", (e) => {
      e.preventDefault();
    });

    await user.click(link);
    expect(ws.close).toHaveBeenCalled();
    expect(
      screen.getByText("The console is open in another tab."),
    ).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Open here" }));
    await waitFor(() => {
      expect(MockWebSocket.instances).toHaveLength(2);
    });
    // A middle click opens the tab as well.
    act(() => {
      screen
        .getByRole("link", { name: "Open in new tab" })
        .dispatchEvent(
          new MouseEvent("auxclick", { bubbles: true, button: 1 }),
        );
    });
    expect(
      screen.getByText("The console is open in another tab."),
    ).toBeInTheDocument();
  });
});
