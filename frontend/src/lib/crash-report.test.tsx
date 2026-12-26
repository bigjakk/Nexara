import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ErrorBoundary } from "@/components/ErrorBoundary";
import { ApiClientError } from "@/lib/api-client";

vi.mock("@/lib/api-client", async () =>
  (await import("@/test/mocks")).apiClientMock({
    post: vi.fn().mockRejectedValue(new Error("the server is away")),
  }),
);

/** As main.tsx sets it up, for a fresh page load; what the window would tell it is handed over. */
async function pageLoad(resuming: Promise<unknown> = Promise.resolve()) {
  vi.resetModules();
  const { apiClient } = await import("@/lib/api-client");
  const report = await import("@/lib/crash-report");
  const post = vi.mocked(apiClient.post).mockClear();
  const heard: Record<string, EventListener> = {};
  const listen = vi
    .spyOn(window, "addEventListener")
    .mockImplementation((type, listener) => {
      heard[type] = listener as EventListener;
    });
  report.watchForCrashes(resuming);
  listen.mockRestore();
  return {
    post,
    ...report,
    uncaught: (error: unknown) =>
      heard["error"]?.(new ErrorEvent("error", { error })),
    unhandled: (reason: unknown) =>
      heard["unhandledrejection"]?.(
        Object.assign(new Event("unhandledrejection"), { reason }),
      ),
  };
}

/** Lets what waits for a promise run: a report is sent after the page's resume. */
const settled = () => new Promise((resolve) => setTimeout(resolve));

/** An error Nexara's own script raised, as a browser words its stack. */
function ourError(message: string, stack?: string) {
  const error = new TypeError(message);
  error.stack =
    stack ??
    `TypeError: ${message}\n    at P (${window.location.origin}/assets/x.js:1:2)`;
  return error;
}

describe("crash reports", () => {
  beforeEach(() => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    window.history.replaceState(null, "", "/clusters/1?token=secret");
  });

  it("tells the server what an error boundary caught, and where", async () => {
    const { post, crashReporting } = await pageLoad();
    const Broken = () => {
      throw ourError("x is undefined");
    };
    render(
      <ErrorBoundary>
        <Broken />
      </ErrorBoundary>,
      crashReporting,
    );
    expect(screen.getByRole("alert")).toHaveTextContent("x is undefined");
    await settled();
    expect(post).toHaveBeenCalledExactlyOnceWith("/api/v1/support/ui-crashes", {
      error: "TypeError: x is undefined",
      page: "/clusters/1",
      stack: expect.stringContaining("/assets/x.js:1:2") as string,
      component_stack: expect.stringContaining("Broken") as string,
    });
  });

  it("reports what no boundary catches, once each and five for a page load", async () => {
    const { post, uncaught, unhandled } = await pageLoad();
    const failure = ourError("in a promise");
    unhandled(failure);
    unhandled(failure);
    await settled();
    expect(post).toHaveBeenCalledTimes(1);
    for (let i = 0; i < 9; i++) uncaught(ourError(`failure ${String(i)}`));
    await settled();
    expect(post).toHaveBeenCalledTimes(5);
  });

  it("holds a report until the page has resumed its session, or failed to", async () => {
    let fail: (reason: Error) => void = () => undefined;
    const { post, uncaught } = await pageLoad(
      new Promise((_, reject) => {
        fail = reject;
      }),
    );
    uncaught(ourError("while starting"));
    await settled();
    expect(post).not.toHaveBeenCalled(); // it would ask for a token of its own
    fail(new Error("offline"));
    await settled();
    expect(post).toHaveBeenCalledTimes(1);
  });

  it("cuts a text to what the server takes", async () => {
    const { post, uncaught } = await pageLoad();
    uncaught(ourError("m".repeat(5000)));
    await settled();
    const sent = post.mock.calls[0]?.[1] as Record<string, string>;
    expect(sent["error"]).toHaveLength(1000);
    expect(sent["stack"]?.length).toBeLessThanOrEqual(8000);
  });

  it.each([
    ["an extension's error", ourError("x", "at y (chrome-extension://a/b.js)")],
    ["a ResizeObserver notice, which holds no error", undefined],
    [
      "a request the server refused",
      Object.assign(
        new ApiClientError(403, { error: "forbidden", message: "No" }),
        { stack: ourError("No").stack },
      ),
    ],
    [
      "a chunk a deploy replaced",
      ourError("Failed to fetch dynamically imported module: /assets/y.js"),
    ],
  ])("leaves out %s", async (_, error) => {
    const { post, uncaught } = await pageLoad();
    uncaught(error);
    await settled();
    expect(post).not.toHaveBeenCalled();
  });
});
