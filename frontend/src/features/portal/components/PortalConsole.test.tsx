import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { renderWithProviders } from "@/test/test-utils";
import { stubApi } from "@/test/fetch-stub";
import {
  installMockWebSocket,
  MockWebSocket,
} from "@/features/console/console.mocks";
import { PortalConsole } from "./PortalConsole";

const { sessionEndedSpy } = vi.hoisted(() => ({ sessionEndedSpy: vi.fn() }));
vi.mock("@/features/console/lib/session-ended", async (importOriginal) => ({
  ...(await importOriginal<
    typeof import("@/features/console/lib/session-ended")
  >()),
  consoleSessionEnded: sessionEndedSpy,
}));

const { rfbs } = vi.hoisted(() => ({
  rfbs: [] as { disconnect: () => void }[],
}));
vi.mock("@novnc/novnc", () => ({
  default: class {
    scaleViewport = false;
    resizeSession = true;
    focusOnClick = false;
    disconnect = vi.fn();
    constructor() {
      rfbs.push(this);
    }
    addEventListener() {}
  },
}));

let mobile = false;
vi.mock("@/hooks/useIsMobile", () => ({ useIsMobile: () => mobile }));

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

async function openConsole() {
  const user = userEvent.setup({ delay: null });
  const rendered = renderWithProviders(
    <PortalConsole machineId="m1" running />,
  );
  await user.click(screen.getByRole("button", { name: "Open console" }));
  await waitFor(() => {
    expect(MockWebSocket.instances).toHaveLength(1);
  });
  const ws = MockWebSocket.instances[0];
  if (ws === undefined) throw new Error("no socket");
  return { ws, user, ...rendered };
}

beforeEach(() => {
  installMockWebSocket();
  rfbs.length = 0;
});
afterEach(() => {
  mobile = false;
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
    expect(rfbs).toHaveLength(1);
    // The display's box has a height, or autoscale fits the width only.
    expect(document.querySelector(".aspect-video > div")).toHaveClass("h-full");
  });

  it("refuses a socket path that is not the console's", async () => {
    stubMint({ ws_path: "//evil.example.com/ws/vnc?x=1" });
    const user = userEvent.setup({ delay: null });
    renderWithProviders(<PortalConsole machineId="m1" running />);
    await user.click(screen.getByRole("button", { name: "Open console" }));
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

  it("is not offered for a machine that is not running", () => {
    stubMint();
    renderWithProviders(<PortalConsole machineId="m1" running={false} />);
    expect(screen.getByRole("button", { name: "Open console" })).toBeDisabled();
    expect(
      screen.getByText("Start the machine to use its console."),
    ).toBeInTheDocument();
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

  it("keeps its own Close console on a desktop", async () => {
    stubMint();
    await openConsole();
    expect(
      screen.getAllByRole("button", { name: "Close console" }),
    ).toHaveLength(1);
    expect(document.querySelectorAll("[inert]")).toHaveLength(0);
  });
});
