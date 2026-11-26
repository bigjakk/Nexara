import { describe, expect, it } from "vitest";
import type { PBSSyncJobConfig } from "../types/pbs-sync";
import {
  newSyncJobForm,
  syncJobChange,
  syncJobCreateBody,
  syncJobForm,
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
  ])("%s", (_, next, change) => {
    expect(syncJobChange(opened, next)).toEqual(change);
  });
});
