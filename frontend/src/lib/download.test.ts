import { afterEach, describe, expect, it, vi } from "vitest";
import { stubObjectUrls } from "@/test/object-url";
import { apiPath } from "@/lib/api-path";
import { saveTextFile, startDownload } from "./download";

describe("saveTextFile", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("clicks a temporary download link over a text blob, then revokes the URL", async () => {
    const { blobs } = stubObjectUrls();
    const revoke = vi.spyOn(URL, "revokeObjectURL");
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => {
        expect(revoke).not.toHaveBeenCalled();
      });
    saveTextFile("log.txt", "hello");
    const clicked = click.mock.contexts[0] as HTMLAnchorElement;
    expect(clicked.download).toBe("log.txt");
    expect(clicked.href).toBe("blob:test/1");
    expect(clicked.isConnected).toBe(false);
    expect(blobs[0]?.type).toBe("text/plain;charset=utf-8");
    expect(await blobs[0]?.text()).toBe("hello");
    expect(revoke).toHaveBeenCalledWith("blob:test/1");
  });
});

describe("startDownload", () => {
  it("clicks a temporary link to the ticket's path and holds nothing", () => {
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => undefined);
    startDownload(apiPath`/api/v1/downloads/${"abc_-123"}`);
    const clicked = click.mock.contexts[0] as HTMLAnchorElement;
    expect(clicked.getAttribute("href")).toBe("/api/v1/downloads/abc_-123");
    expect(clicked.hasAttribute("download")).toBe(true);
    expect(clicked.isConnected).toBe(false);
    click.mockRestore();
  });
});
