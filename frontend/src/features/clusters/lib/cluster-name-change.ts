import type { HealthIssue } from "@/types/api";

/**
 * The names a cluster_name_changed issue is about: the corosync cluster name
 * Nexara recorded, and the one the API URL answers with now, from the issue's
 * own fields (sent since v1.18.0); null without both, and no accept is offered.
 */
export function clusterNameChange(
  issue: HealthIssue,
): { recorded: string; reported: string } | null {
  if (issue.type !== "cluster_name_changed") return null;
  if (!issue.recorded_name || !issue.reported_name) return null;
  return { recorded: issue.recorded_name, reported: issue.reported_name };
}
