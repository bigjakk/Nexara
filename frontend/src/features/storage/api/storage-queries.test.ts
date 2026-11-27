import { describe, expect, it } from "vitest";
import { uploadForm } from "./storage-queries";

// The server reads the upload's fields up to the file and never after it
// (UploadFile), so Proxmox's checksum has to come ahead of the file.
describe("uploadForm", () => {
  it("sends the checksum between the file size and the file", () => {
    const file = new File(["test"], "linux01.iso");
    const form = uploadForm({
      content: "iso",
      file,
      checksumAlgorithm: "sha256",
      checksum: "abc123",
    });
    expect([...form.keys()]).toEqual([
      "content",
      "filesize",
      "checksum-algorithm",
      "checksum",
      "file",
    ]);
    expect(form.get("checksum-algorithm")).toBe("sha256");
    expect(form.get("checksum")).toBe("abc123");
  });
});
