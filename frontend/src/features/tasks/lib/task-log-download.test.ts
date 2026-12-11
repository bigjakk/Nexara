import { afterEach, describe, expect, it, vi } from "vitest";
import { listOf, stubApi } from "@/test/fetch-stub";
import { stubObjectUrls } from "@/test/object-url";
import { downloadTaskLog } from "./task-log-download";

const UPID =
  "UPID:pve-01:0000A1B2:00000001:6A8CE407:qmstart:100:nexara@pve!tok01:";

describe("downloadTaskLog", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  // The route answers 5000 lines at most: the file is every page joined, under
  // Proxmox's name, task-<node>-<type>-<start in UTC>.log (Tasks.pm).
  it("joins pages of 5000 and 2 lines into one file named from the UPID", async () => {
    const log = `/api/v1/clusters/c1/tasks/${encodeURIComponent(UPID)}/log`;
    const lines = (from: number, count: number) =>
      Array.from({ length: count }, (_, i) => ({
        n: from + i + 1,
        t: `line ${String(from + i + 1)}`,
      }));
    const { sent } = stubApi({
      [log]: listOf(lines(0, 5000)),
      [`${log}?start=5000`]: listOf(lines(5000, 2)),
    });
    const { blobs } = stubObjectUrls();
    const click = vi
      .spyOn(HTMLAnchorElement.prototype, "click")
      .mockImplementation(() => undefined);

    await downloadTaskLog("c1", UPID);

    expect(sent).toEqual([`GET ${log}`, `GET ${log}?start=5000`]);
    expect((click.mock.contexts[0] as HTMLAnchorElement).download).toBe(
      "task-pve-01-qmstart-2026-08-25T00:38:31Z.log",
    );
    const text = (await blobs[0]?.text()) ?? "";
    expect(text.split("\n").slice(0, -1)).toHaveLength(5002);
    expect(text.endsWith("line 5001\nline 5002\n")).toBe(true);
  });

  // Proxmox answers an empty log with one placeholder line, not a file's lines.
  it("saves an empty file for a log Proxmox reports as no content", async () => {
    const log = `/api/v1/clusters/c1/tasks/${encodeURIComponent(UPID)}/log`;
    stubApi({ [log]: listOf([{ n: 1, t: "no content" }]) });
    const { blobs } = stubObjectUrls();
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(
      () => undefined,
    );

    await downloadTaskLog("c1", UPID);

    expect(await blobs[0]?.text()).toBe("");
  });
});
