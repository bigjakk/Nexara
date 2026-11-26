import { useTranslation } from "react-i18next";
import { Panel } from "@/components/page/Panel";
import type { GuestNetworkInterface } from "../api/vm-queries";
import { useContainerInterfaces } from "../api/container-interfaces-queries";

/** How many interfaces the Overview lists before it says how many more. */
const INTERFACE_LIMIT = 3;

/**
 * A guest's network interfaces with their live addresses, as the guest
 * reports them: a VM's guest agent, or Proxmox reading a container's network
 * namespace (GET …/interfaces). Loopback is left out, and past the first three
 * it says how many more there are, as Proxmox's Summary panel shows only a few.
 */
export function GuestInterfacesTable({
  interfaces,
}: {
  interfaces: readonly GuestNetworkInterface[];
}) {
  const { t } = useTranslation("vms");
  const listed = interfaces.filter((iface) => iface.name !== "lo");
  const shown = listed.slice(0, INTERFACE_LIMIT);
  if (shown.length === 0) return null;
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[26rem] text-left text-sm">
        <caption className="pb-1.5 text-left font-semibold">
          {t("guestInterfaces.networkInterfaces")}
        </caption>
        <thead>
          <tr className="border-b">
            <th scope="col" className="py-1.5 pr-4 font-normal">
              {t("guestInterfaces.interface")}
            </th>
            <th scope="col" className="py-1.5 pr-4 font-normal">
              {t("guestInterfaces.macAddress")}
            </th>
            <th scope="col" className="py-1.5 font-normal">
              {t("guestInterfaces.addresses")}
            </th>
          </tr>
        </thead>
        <tbody>
          {shown.map((iface) => (
            <tr key={iface.name} className="border-b last:border-0">
              <td className="py-2 pr-4 align-top">{iface.name}</td>
              <td className="py-2 pr-4 align-top font-mono text-[12.5px] text-muted-foreground">
                {iface["hardware-address"] !== ""
                  ? iface["hardware-address"]
                  : "—"}
              </td>
              <td className="py-2 align-top">
                <div className="flex flex-wrap gap-1.5 font-mono text-[12.5px]">
                  {(iface["ip-addresses"] ?? []).map((ip) => (
                    <span
                      key={`${ip["ip-address"]}/${String(ip.prefix)}`}
                      className="rounded-[5px] bg-foreground/[0.07] px-1.5 py-0.5"
                    >
                      {ip["ip-address"]}/{String(ip.prefix)}
                    </span>
                  ))}
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {listed.length > shown.length && (
        <p className="pt-2 text-[12.5px] text-muted-foreground">
          {t("guestInterfaces.andMore", {
            count: listed.length - shown.length,
          })}
        </p>
      )}
    </div>
  );
}

/**
 * A running container's interfaces on its Overview, as Proxmox's Summary shows
 * them (IPView.js): read every 10 s while it runs, through the one query the
 * Resources tab's network list reads too.
 */
export function ContainerNetworkPanel({
  clusterId,
  ctId,
}: {
  clusterId: string;
  ctId: string;
}) {
  const { t } = useTranslation("vms");
  const interfaces = useContainerInterfaces(clusterId, ctId, true);
  const listed = (interfaces.data ?? []).filter((i) => i.name !== "lo");
  return (
    <Panel title={t("guestInterfaces.network")}>
      {interfaces.isPending ? (
        <p className="text-sm text-muted-foreground">
          {t("guestInterfaces.reading")}
        </p>
      ) : interfaces.isError ? (
        <p className="text-sm text-destructive">
          {t("guestInterfaces.couldNotRead", {
            message: interfaces.error.message,
          })}
        </p>
      ) : listed.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {t("guestInterfaces.noNetworkInformation")}
        </p>
      ) : (
        <GuestInterfacesTable interfaces={listed} />
      )}
    </Panel>
  );
}
