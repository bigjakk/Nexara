import { lazy, type ComponentType, type LazyExoticComponent } from "react";
import type { PBS_FEATURES } from "@/features/backup/lib/pbs-version";
import type { PBSServerCan } from "./hooks/usePBSServerCan";
import { PBSShellButton } from "./components/PBSShellButton";

export interface PBSHeaderItem {
  id: string;
  /** Position among the header's items: 10, 20, 30… */
  order: number;
  can: (c: PBSServerCan) => boolean;
  minVersion?: keyof typeof PBS_FEATURES;
  /** Takes the server's id only; a lazy component is fine. */
  component:
    | ComponentType<{ pbsId: string }>
    | LazyExoticComponent<ComponentType<{ pbsId: string }>>;
}

/**
 * The server page's header items, block-shared like tabs.ts: a group adds
 * entries in its own block. `actions` are buttons beside Edit and Delete (a
 * power menu, the system report, Shell); `banners` sit under the title (a
 * certificate about to expire) and render nothing when they have nothing to say.
 */
export const PBS_HEADER_ITEMS: {
  actions: readonly PBSHeaderItem[];
  banners: readonly PBSHeaderItem[];
} = {
  actions: [
    // B: status (BS3 power, BS5 system report)
    {
      id: "power",
      order: 10,
      can: (c) => c.server("manage", "pbs"),
      component: lazy(() =>
        import("./status/PBSPowerActions").then((m) => ({
          default: m.PBSPowerActions,
        })),
      ),
    },
    {
      id: "system-report",
      order: 20,
      can: (c) => c.server("manage", "pbs"),
      component: lazy(() =>
        import("./status/PBSReportButton").then((m) => ({
          default: m.PBSReportButton,
        })),
      ),
    },
    // C: Shell (CH4), the console permission decides `can`
    {
      id: "shell",
      order: 90,
      can: (c) => c.server("console", "pbs"),
      component: PBSShellButton,
    },
  ],
  banners: [
    // C: certificate banner (CC1)
    {
      id: "certificate",
      order: 10,
      can: (c) => c.server("view", "pbs"),
      component: lazy(() =>
        import("./certificates/PBSCertificateBanner").then((m) => ({
          default: m.PBSCertificateBanner,
        })),
      ),
    },
  ],
};
