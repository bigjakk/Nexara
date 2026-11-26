import { expect, it } from "vitest";
import type { PBSPruneJobConfig } from "../types/pbs-jobs";
import {
  newPruneJobDraft,
  pruneJobChange,
  pruneJobCreateBody,
  pruneJobDraft,
  type PruneJobDraft,
} from "./prune-job";

const opened: PBSPruneJobConfig = {
  id: "s-0000000a-0001",
  store: "datastore01",
  ns: "ns01",
  "max-depth": 0,
  schedule: "daily",
  "keep-last": 5,
  "keep-daily": 7,
};

const keep = (counts: Partial<PruneJobDraft["retention"]["keep"]>) => ({
  keepAll: false,
  keep: { ...pruneJobDraft(opened).retention.keep, ...counts },
});

// Enabled is PBS's disable inverted, sent either way as PBS's editor sends it;
// an emptied keep count, depth or namespace is cleared as a delete.
it.each<[string, Partial<PBSPruneJobConfig>, Partial<PruneJobDraft>, object]>([
  ["nothing moved", {}, {}, {}],
  ["Enabled unticked", {}, { enabled: false }, { disable: true }],
  [
    "Enabled ticked again",
    { disable: true },
    { enabled: true },
    { disable: false },
  ],
  [
    "an emptied keep count",
    {},
    { retention: keep({ "keep-daily": "" }) },
    { delete: ["keep-daily"] },
  ],
  [
    "the root namespace, every level",
    {},
    { ns: "", maxDepth: "" },
    { delete: ["ns", "max-depth"] },
  ],
])("pruneJobChange: %s", (_, from, edit, want) => {
  const job = { ...opened, ...from };
  expect(pruneJobChange(job, { ...pruneJobDraft(job), ...edit })).toEqual(want);
});

// A new job sends PBS's Add defaults (hourly, enabled) and its keep counts.
it.each<[string, Partial<PruneJobDraft>, object]>([
  [
    "PBS's defaults",
    {},
    { store: "datastore01", schedule: "hourly", disable: false },
  ],
  [
    "a disabled job keeping five",
    {
      enabled: false,
      ns: "ns01",
      maxDepth: "0",
      retention: keep({ "keep-daily": "" }),
    },
    {
      store: "datastore01",
      schedule: "hourly",
      disable: true,
      ns: "ns01",
      "max-depth": 0,
      "keep-last": 5,
    },
  ],
])("pruneJobCreateBody: %s", (_, edit, want) => {
  expect(
    pruneJobCreateBody({ ...newPruneJobDraft("datastore01"), ...edit }),
  ).toEqual(want);
});
