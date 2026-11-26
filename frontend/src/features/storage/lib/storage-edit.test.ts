import { describe, expect, it } from "vitest";
import { STORAGE_TYPE_FIELDS } from "../types/storage";
import { storageEditRequest } from "./storage-edit";

describe("storageEditRequest", () => {
  it.each([
    [
      "an option blanked is cleared",
      "nfs",
      { server: "192.0.2.5", options: "vers=4.2" },
      { server: "192.0.2.5", options: "" },
      { params: {}, delete: ["options"] },
    ],
    [
      "a select put back to Default is cleared",
      "nfs",
      { preallocation: "metadata" },
      { preallocation: "" },
      { params: {}, delete: ["preallocation"] },
    ],
    [
      "a changed value is sent, an unchanged one is not",
      "nfs",
      { options: "vers=4.2", preallocation: "off" },
      { options: "vers=4.1", preallocation: "off" },
      { params: { options: "vers=4.1" }, delete: [] },
    ],
    [
      "a blank password keeps the stored one",
      "cifs",
      { password: "x", domain: "realm01" },
      { password: "", domain: "realm01" },
      { params: {}, delete: [] },
    ],
    [
      "a fixed or required field is never cleared",
      "nfs",
      { server: "192.0.2.5", export: "/export/backups" },
      { server: "", export: "" },
      { params: {}, delete: [] },
    ],
  ] as const)("%s", (_name, type, opened, form, want) => {
    expect(
      storageEditRequest(opened, form, STORAGE_TYPE_FIELDS[type]),
    ).toEqual(want);
  });
});
