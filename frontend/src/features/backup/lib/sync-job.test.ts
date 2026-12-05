import { describe, expect, it } from "vitest";
import type { PBSSyncJobConfig } from "../types/pbs-sync";
import {
  newSyncJobForm,
  parseGroupFilter,
  printGroupFilters,
  syncJobChange,
  syncJobCreateBody,
  syncJobForm,
  type GroupFilterRow,
} from "./sync-job";

const TOKEN = "nexara@pbs!token01";

const opened: PBSSyncJobConfig = {
  id: "s-0000000a-0001",
  store: "datastore01",
  remote: "remote01",
  "remote-store": "datastore02",
  ns: "ns01",
  "max-depth": 1,
  owner: TOKEN,
  "rate-in": "10 MiB",
  schedule: "hourly",
  comment: "copy",
  "group-filter": ["type:vm"],
};
const keyed: PBSSyncJobConfig = {
  ...opened,
  "sync-direction": "push",
  "active-encryption-key": "hzkey01",
  "associated-key": ["hzkey02", "hzkey03"],
};
const filled = {
  ...newSyncJobForm("pull", TOKEN),
  store: "datastore01",
  remote: "remote01",
  remoteStore: "datastore02",
  rate: "10 MiB",
};

// A new job names what was filled in, under PBS's names: the direction only
// for a push, the rate limit the direction takes, and for a local job neither
// a remote nor a rate, as PBS's editor disables both.
describe("syncJobCreateBody", () => {
  it.each([
    [
      "a pull from a remote",
      filled,
      {
        store: "datastore01",
        remote: "remote01",
        "remote-store": "datastore02",
        owner: TOKEN,
        schedule: "hourly",
        "rate-in": "10 MiB",
      },
    ],
    [
      "a push",
      { ...filled, direction: "push" as const, ns: "ns01", maxDepth: "0" },
      {
        "sync-direction": "push",
        store: "datastore01",
        ns: "ns01",
        "max-depth": 0,
        remote: "remote01",
        "remote-store": "datastore02",
        owner: TOKEN,
        schedule: "hourly",
        "rate-out": "10 MiB",
      },
    ],
    [
      "a push with keys",
      {
        ...filled,
        direction: "push" as const,
        activeKey: "hzkey01",
        associatedKeys: ["hzkey02"],
      },
      {
        "sync-direction": "push",
        store: "datastore01",
        remote: "remote01",
        "remote-store": "datastore02",
        owner: TOKEN,
        schedule: "hourly",
        "rate-out": "10 MiB",
        "active-encryption-key": "hzkey01",
        "associated-key": ["hzkey02"],
      },
    ],
    [
      "a local pull, run manually",
      { ...filled, local: true, remoteStore: "datastore03", schedule: "" },
      { store: "datastore01", "remote-store": "datastore03", owner: TOKEN },
    ],
  ])("%s", (_, form, body) => {
    expect(syncJobCreateBody(form)).toEqual(body);
  });
});

// A change names only what moved; what was emptied goes in delete, as PBS's
// editor deletes an emptied rate, remote, schedule or max depth.
describe("syncJobChange", () => {
  const form = syncJobForm(opened);
  it.each([
    ["nothing moved", form, {}],
    [
      "a comment",
      { ...form, comment: "copy again" },
      { comment: "copy again" },
    ],
    [
      "an emptied namespace, schedule and rate",
      { ...form, ns: "", schedule: "", rate: "" },
      { delete: ["ns", "schedule", "rate-in"] },
    ],
    [
      "a switch to a local pull",
      { ...form, local: true, remoteStore: "datastore03" },
      { "remote-store": "datastore03", delete: ["remote", "rate-in"] },
    ],
    [
      "every level, and remove vanished",
      { ...form, maxDepth: "", removeVanished: true },
      { "remove-vanished": true, delete: ["max-depth"] },
    ],
    [
      "an emptied group filter",
      { ...form, groupFilters: [] },
      { delete: ["group-filter"] },
    ],
  ])("%s", (_, next, change) => {
    expect(syncJobChange(opened, next)).toEqual(change);
  });
});

// A push job's keys are sent as set, its active key cleared with delete, and the
// associated ones as the set they are, however they are ordered.
describe("syncJobChange keys", () => {
  const form = syncJobForm(keyed);
  it.each([
    [
      "set on a job without",
      syncJobForm({ ...keyed, "associated-key": [] }),
      { ...form, associatedKeys: ["hzkey03", "hzkey02"] },
      { "associated-key": ["hzkey03", "hzkey02"] },
    ],
    [
      "cleared",
      form,
      { ...form, activeKey: "", associatedKeys: [] },
      { delete: ["active-encryption-key", "associated-key"] },
    ],
    [
      "reordered",
      form,
      { ...form, associatedKeys: ["hzkey03", "hzkey02"] },
      {},
    ],
  ])("%s", (_, was, next, change) => {
    const base = { ...keyed, "associated-key": was.associatedKeys };
    expect(syncJobChange(base, next)).toEqual(change);
  });
});

// PBS's editor reads a filter with or without "include:", and prints the
// includes plain, then the excludes; a row with no value is left out, and a
// filter written twice is sent once.
describe("group filters", () => {
  it.each<[string, GroupFilterRow | null]>([
    ["type:vm", { behavior: "include", kind: "type", value: "vm" }],
    [
      "include:group:vm/101",
      { behavior: "include", kind: "group", value: "vm/101" },
    ],
    [
      "exclude:regex:^ct/1.*",
      { behavior: "exclude", kind: "regex", value: "^ct/1.*" },
    ],
    ["exclude:vm/101", null],
  ])("reads %s", (filter, row) => {
    expect(parseGroupFilter(filter)).toEqual(row);
  });

  it("prints the includes, then the excludes, each once", () => {
    expect(
      printGroupFilters([
        { behavior: "exclude", kind: "group", value: "vm/101" },
        { behavior: "include", kind: "type", value: "vm" },
        { behavior: "include", kind: "regex", value: "" },
        { behavior: "include", kind: "type", value: "vm" },
      ]),
    ).toEqual(["type:vm", "exclude:group:vm/101"]);
  });
});
