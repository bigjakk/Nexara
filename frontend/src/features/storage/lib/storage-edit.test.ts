import { describe, expect, it } from "vitest";
import {
  STORAGE_TYPE_DEFAULT_CONTENT,
  STORAGE_TYPE_FIELDS,
} from "../types/storage";
import type { StorageContentType, StorageType } from "../types/storage";
import {
  checkboxChecked,
  checkboxValue,
  fieldShown,
  own,
  nodeSupport,
  offeredContent,
  offeredFields,
  storageEditRequest,
} from "./storage-edit";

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
    expect(storageEditRequest(opened, form, STORAGE_TYPE_FIELDS[type])).toEqual(
      want,
    );
  });
});

describe("storageEditRequest — checkbox settings", () => {
  const field = (type: StorageType, key: string) => {
    const f = STORAGE_TYPE_FIELDS[type].find((x) => x.key === key);
    if (!f) throw new Error(key);
    return f;
  };

  it.each([
    [
      "Multipath unticked",
      "iscsi",
      "managed-multipath",
      "1",
      false,
      { params: {}, delete: ["managed-multipath"] },
    ],
    [
      "Discard ticked",
      "lvm",
      "on-volume-remove",
      "",
      true,
      { params: { "on-volume-remove": "discard=1" }, delete: [] },
    ],
    [
      "Discard unticked",
      "lvm",
      "on-volume-remove",
      "discard=1",
      false,
      { params: {}, delete: ["on-volume-remove"] },
    ],
    [
      "a volume chain on lvm unticked",
      "lvm",
      "snapshot-as-volume-chain",
      "1",
      false,
      { params: {}, delete: ["snapshot-as-volume-chain"] },
    ],
    [
      "Shared ticked",
      "dir",
      "shared",
      "",
      true,
      { params: { shared: "1" }, delete: [] },
    ],
  ] as const)("%s", (_n, type, key, was, ticked, want) => {
    const f = field(type, key);
    const form = { [key]: checkboxValue(f, ticked) };
    expect(storageEditRequest({ [key]: was }, form, [f])).toEqual(want);
  });

  it("never sends a volume chain on an nfs Edit", () => {
    const f = field("nfs", "snapshot-as-volume-chain");
    expect(
      storageEditRequest({}, { "snapshot-as-volume-chain": "1" }, [f]),
    ).toEqual({
      params: {},
      delete: [],
    });
  });
});

describe("version rule", () => {
  const nodes = (...v: string[]) => v.map((pve_version) => ({ pve_version }));
  it.each([
    ["every node knows it", ["pve-manager/9.3.1", "9.2.40"], "all"],
    ["some are older", ["9.3.1", "9.2.20"], "some"],
    ["every node is older", ["9.2.20", "9.2.21"], "none"],
    ["no version is known yet", ["", ""], "all"],
  ] as const)("%s", (_n, versions, want) => {
    expect(nodeSupport(nodes(...versions), "9.2.29")).toBe(want);
  });

  it("hides a field every node is older than, unless the storage uses it", () => {
    const fields = STORAGE_TYPE_FIELDS.iscsi;
    const old = nodes("9.2.20");
    const has = (stored: Record<string, string>) =>
      offeredFields(fields, old, stored).some(
        (f) => f.key === "managed-multipath",
      );
    expect(has({})).toBe(false);
    expect(has({ "managed-multipath": "1" })).toBe(true);
  });
});

// Each plugin's content (pve-storage *Plugin.pm plugindata) and what Proxmox's
// editor preselects (www/manager6/storage/*Edit.js); import needs 8.3.
describe("offered content", () => {
  const nodes = (...v: string[]) => v.map((pve_version) => ({ pve_version }));
  it.each<[StorageType, StorageContentType[], StorageContentType[]]>([
    [
      "dir",
      ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
      ["images"],
    ],
    ["cephfs", ["iso", "vztmpl", "backup", "snippets", "import"], ["backup"]],
    ["rbd", ["images", "rootdir"], ["images"]],
    ["lvm", ["images", "rootdir"], ["images", "rootdir"]],
  ])("%s", (type, offered, preselected) => {
    expect(offeredContent(type, nodes("9.3.1"), new Set())).toEqual(offered);
    expect(STORAGE_TYPE_DEFAULT_CONTENT[type]).toEqual(preselected);
  });

  it("leaves Import out where every node is older, unless the store has it", () => {
    const old = nodes("pve-manager/8.2.7/abcdef01");
    expect(offeredContent("nfs", old, new Set())).not.toContain("import");
    expect(offeredContent("nfs", old, new Set(["import"]))).toContain("import");
  });
});

// Write cache is the inverse of nowritecache (ZFSEdit.js submitWriteCache).
describe("an inverted checkbox and a provider-bound field", () => {
  const writeCache = STORAGE_TYPE_FIELDS.zfs.find(
    (f) => f.key === "nowritecache",
  );
  const lio = STORAGE_TYPE_FIELDS.zfs.find((f) => f.key === "lio_tpg");

  it.each([
    [undefined, true],
    ["", true],
    ["1", false],
  ])("nowritecache %j shows Write cache ticked: %s", (value, ticked) => {
    if (!writeCache) throw new Error("no nowritecache field");
    expect(checkboxChecked(writeCache, value)).toBe(ticked);
  });

  it("writes nowritecache=1 only when unticked, and nothing when ticked", () => {
    if (!writeCache) throw new Error("no nowritecache field");
    expect(checkboxValue(writeCache, false)).toBe("1");
    expect(checkboxValue(writeCache, true)).toBe("");
  });

  it("shows a provider's fields for that provider alone", () => {
    if (!lio) throw new Error("no lio_tpg field");
    expect(fieldShown(lio, { iscsiprovider: "LIO" })).toBe(true);
    expect(fieldShown(lio, { iscsiprovider: "comstar" })).toBe(false);
  });
});

describe("own", () => {
  it("reads an own value, and nothing for a name the object inherits", () => {
    expect(own({ a: "1" }, "a")).toBe("1");
    expect(own({}, "constructor")).toBeUndefined();
  });
});
