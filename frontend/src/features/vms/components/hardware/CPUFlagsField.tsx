import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown } from "lucide-react";
import { cpuFlags as fallbackCpuFlags } from "../../lib/vm-config-constants";
import {
  useClusterNodes,
  useCPUFlags,
} from "@/features/clusters/api/cluster-queries";
import { useClusterCPUFlags } from "@/features/clusters/api/cpu-model-queries";
import { cn } from "@/lib/utils";
import { fieldSelectClass } from "./field-classes";
import type { CPUFlagState } from "../../lib/vm-config-parsers";

/** The flags set by hand: absent means Proxmox's default. */
export type CPUFlagStates = Record<string, Exclude<CPUFlagState, "default">>;

/**
 * The CPU flag list of Proxmox's processor editor: each flag Default, On or
 * Off, with the nodes that support it. Shared by the Hardware tab and the
 * Create VM wizard. A flag in knownNames that Proxmox no longer lists keeps a
 * row, or saving any other CPU change would strip it.
 */
export function CPUFlagsField({
  clusterId,
  nodeName,
  states,
  onChange,
  knownNames = [],
  readOnly = false,
  allFlags = false,
}: {
  clusterId: string;
  nodeName: string;
  states: CPUFlagStates;
  onChange: (next: CPUFlagStates) => void;
  knownNames?: readonly string[];
  readOnly?: boolean;
  /**
   * Every flag QEMU understands, for a custom CPU model, instead of the set a
   * VM may name (Proxmox's restrictToVMFlags: false). Support is then the
   * cluster's: nodeName is not asked about.
   */
  allFlags?: boolean;
}) {
  const { t } = useTranslation("vms");
  const cpuFlagStates = states;
  const setCpuFlagCount = Object.keys(states).length;
  const nodeFlags = useCPUFlags(clusterId, allFlags ? "" : nodeName);
  const clusterFlags = useClusterCPUFlags(clusterId, allFlags);
  const rawCpuFlags = allFlags ? clusterFlags.data : nodeFlags.data;
  // A custom model may run on any node: its flags are asked of every one.
  const clusterNodes = useClusterNodes(allFlags ? clusterId : "");
  const everyNode = useMemo(
    () => (clusterNodes.data ?? []).map((n) => n.name),
    [clusterNodes.data],
  );
  const cpuFlagList = useMemo(() => {
    // Falls back to the built-in list when the cluster predates the endpoint.
    // Nothing is then known about per-node support: null, not "no node".
    if (!rawCpuFlags || rawCpuFlags.length === 0)
      return fallbackCpuFlags.map((f) => ({
        name: f.name,
        description: f.description,
        supportedOn: null as string[] | null,
      }));
    // Deliberately not re-sorted: Proxmox hoists nested-virt to the front and
    // pushes flags no node supports to the back (query_available_cpu_flags).
    return rawCpuFlags.map((f) => ({
      name: f.name,
      description: f.description ?? "",
      supportedOn: f.supported_on,
    }));
  }, [rawCpuFlags]);
  const known = knownNames.join(",");
  const cpuFlagRows = useMemo(() => {
    const listed = new Set(cpuFlagList.map((f) => f.name));
    const extras = (known === "" ? [] : known.split(","))
      .filter((n) => !listed.has(n))
      .sort()
      .map((name) => ({
        name,
        description: "",
        supportedOn: null as string[] | null,
      }));
    return [...cpuFlagList, ...extras];
  }, [cpuFlagList, known]);

  return (
    <details className="group">
      <summary className="flex cursor-pointer list-none items-center gap-1.5 text-[13px] font-medium text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
        <ChevronDown
          aria-hidden="true"
          className="h-3.5 w-3.5 -rotate-90 transition-transform group-open:rotate-0"
        />
        {t("hardwarePanel.cpuFlags")}
        {setCpuFlagCount > 0 && (
          <span className="font-normal">
            {t("hardwarePanel.setCpuFlagCountSet", {
              setCpuFlagCount,
            })}
          </span>
        )}
      </summary>
      <div className="mt-2 divide-y">
        {cpuFlagRows.map((flag) => {
          const state = cpuFlagStates[flag.name] ?? "default";
          // Three outcomes, not two: null is "Proxmox did not say"
          // (old cluster or the fallback list), an empty list is
          // "checked, and no node supports it", and a list without this
          // node is "supported in the cluster, but not here" — for a
          // custom model, a list without some node.
          const on = flag.supportedOn;
          const support: "unknown" | "nowhere" | "elsewhere" | "some" | "here" =
            on === null
              ? "unknown"
              : on.length === 0
                ? "nowhere"
                : allFlags
                  ? everyNode.every((n) => on.includes(n))
                    ? "here"
                    : "some"
                  : on.includes(nodeName)
                    ? "here"
                    : "elsewhere";
          return (
            <div key={flag.name} className="space-y-0.5 py-2">
              {/* Name and control share one row; the description spans
                      the full width beneath, so a long one does not squeeze
                      the name into a one-word-per-line column. */}
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <code className="text-[12.5px]">{flag.name}</code>
                  {support === "elsewhere" && (
                    <span
                      className="text-xs text-amber-700 dark:text-amber-400"
                      title={t(
                        "hardwarePanel.notSupportedOnNodeNameAvailable",
                        {
                          nodeName,
                          supportedOn: (flag.supportedOn ?? []).join(", "),
                        },
                      )}
                    >
                      {t("hardwarePanel.unsupportedHere")}
                    </span>
                  )}
                  {support === "some" && (
                    <span
                      className="text-xs text-amber-700 dark:text-amber-400"
                      title={t("hardwarePanel.supportedOnlyOn", {
                        supportedOn: (on ?? []).join(", "),
                      })}
                    >
                      {t("hardwarePanel.unsupportedOnSomeNodes")}
                    </span>
                  )}
                  {support === "nowhere" && (
                    <span
                      className="text-xs text-red-700 dark:text-red-400"
                      title={t("hardwarePanel.noNodeInThisCluster", {
                        name: flag.name,
                      })}
                    >
                      {t("hardwarePanel.unsupportedOnAnyNode")}
                    </span>
                  )}
                </div>
                <select
                  // cn(), not concatenation: the shared class carries
                  // w-full, and only tailwind-merge lets w-24 win.
                  className={cn(fieldSelectClass, "w-24 shrink-0")}
                  value={state}
                  disabled={readOnly}
                  aria-label={t("hardwarePanel.nameCPUFlag", {
                    name: flag.name,
                  })}
                  onChange={(e) => {
                    const v = e.target.value as CPUFlagState;
                    // Rebuilt by filter rather than delete: "default" means absent
                    // from flags=, not a stored value.
                    const next = Object.fromEntries(
                      Object.entries(states).filter(
                        ([name]) => name !== flag.name,
                      ),
                    );
                    if (v !== "default") next[flag.name] = v;
                    onChange(next);
                  }}
                >
                  <option value="default">{t("hardwarePanel.default")}</option>
                  <option value="on">{t("hardwarePanel.on")}</option>
                  <option value="off">{t("hardwarePanel.off")}</option>
                </select>
              </div>
              {flag.description && (
                <p className="text-xs leading-snug text-muted-foreground">
                  {flag.description}
                </p>
              )}
            </div>
          );
        })}
      </div>
    </details>
  );
}
