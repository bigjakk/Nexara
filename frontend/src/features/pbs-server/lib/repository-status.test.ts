import { expect, it } from "vitest";
import type { AptStandardRepo } from "@/types/api";
import { repositoryStatus } from "./repository-status";

const repo = (handle: string, status: 0 | 1): AptStandardRepo => ({
  handle,
  name: handle,
  status,
  description: "",
});

// PBS's Dashboard line (widget-toolkit NodeInfoRepoStatus.js): a no-subscription
// or test repository is non-production whatever the subscription, the enterprise
// one is ok with an active subscription, and nothing is known before both reads.
it.each([
  {
    name: "enterprise with a subscription",
    repos: [repo("enterprise", 1)],
    active: true,
    want: "ok",
  },
  {
    name: "enterprise without one",
    repos: [repo("enterprise", 1)],
    active: false,
    want: "no-sub",
  },
  {
    name: "no-subscription on",
    repos: [repo("enterprise", 0), repo("no-subscription", 1)],
    active: true,
    want: "non-production",
  },
  {
    name: "test on",
    repos: [repo("enterprise", 1), repo("test", 1)],
    active: true,
    want: "non-production",
  },
  {
    name: "none on",
    repos: [repo("enterprise", 0), repo("no-subscription", 0)],
    active: false,
    want: "no-repo",
  },
  {
    name: "the subscription unread",
    repos: [repo("enterprise", 1)],
    active: undefined,
    want: "unknown",
  },
  {
    name: "the repositories unread",
    repos: undefined,
    active: true,
    want: "unknown",
  },
])("with $name the status is $want", ({ repos, active, want }) => {
  expect(repositoryStatus(repos, active)).toBe(want);
});
