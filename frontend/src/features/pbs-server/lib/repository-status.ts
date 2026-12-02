import type { AptStandardRepo } from "@/types/api";

/** What PBS's Dashboard says of its repositories (widget-toolkit NodeInfoRepoStatus.js). */
export type RepositoryStatus =
  "ok" | "no-sub" | "non-production" | "no-repo" | "unknown";

/**
 * The repository status as PBS's Dashboard derives it from the standard
 * repositories' state and whether the subscription is active: the status is
 * not known until both are. A configured no-subscription or test repository is
 * non-production whatever the subscription; the enterprise one is ok with an
 * active subscription and no-sub without; no enterprise repository at all is
 * no-repo. `subscriptionActive` is undefined until the subscription is read.
 */
export function repositoryStatus(
  standardRepos: readonly AptStandardRepo[] | undefined,
  subscriptionActive: boolean | undefined,
): RepositoryStatus {
  if (standardRepos === undefined || subscriptionActive === undefined) {
    return "unknown";
  }
  const on = (handle: string) =>
    standardRepos.some((r) => r.handle === handle && r.status !== 0);
  const enterprise = on("enterprise");
  if (on("no-subscription") || on("test")) return "non-production";
  if (enterprise) return subscriptionActive ? "ok" : "no-sub";
  return "no-repo";
}
