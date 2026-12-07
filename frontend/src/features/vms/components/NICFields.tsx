import { useTranslation } from "react-i18next";
import { Input } from "@/components/ui/input";
import { checkMacAddress } from "@/lib/field-checks";
import { nicProblem, type CTNetEdit } from "../lib/ct-net";
import { Check, Checks, Field, FieldGrid } from "./hardware/HardwareRows";
import { fieldInputClass, fieldSelectClass } from "./hardware/field-classes";

/** A container network interface's fields, as Proxmox's network editor has them (lxc/Network.js). */
export function NICFields({
  nic,
  onChange,
  bridges,
  macPending = false,
  hostManagedOffered,
}: {
  nic: CTNetEdit;
  onChange: (updated: CTNetEdit) => void;
  bridges: string[];
  /** Whether to show Host-managed (offersHostManaged). */
  hostManagedOffered: boolean;
  /**
   * A NIC that a Save just created, or rewrote, without a MAC, shown from
   * what that Save sent until Proxmox's own copy arrives with the MAC it gave
   * it. It is read only until then: pve-container's parse_lxc_network
   * (src/PVE/LXC/Config.pm) gives a value with no hwaddr a new random one,
   * so sent again without it the NIC would change its MAC.
   */
  macPending?: boolean;
}) {
  const { t } = useTranslation("vms");
  const mac = checkMacAddress(nic.hwaddr);
  // Saved without one, a NIC gets a new random MAC (parse_lxc_network).
  const macCleared = nic.order.includes("hwaddr") && nic.hwaddr === "";
  return (
    <fieldset disabled={macPending} className="min-w-0 space-y-3">
      <FieldGrid>
        <Field label={t("containerResourcesPanel.name")}>
          <Input
            value={nic.name}
            onChange={(e) => {
              onChange({ ...nic, name: e.target.value });
            }}
            placeholder="eth0"
            className={fieldInputClass}
          />
        </Field>
        <Field
          label={t("containerResourcesPanel.macAddress")}
          note={
            !mac.ok ? (
              <p className="mt-1 text-[12.5px] text-destructive">{mac.error}</p>
            ) : (
              macCleared && (
                <p className="mt-1 text-[12.5px] text-amber-700 dark:text-amber-400">
                  {t("containerResourcesPanel.proxmoxAssignsANewMAC")}
                </p>
              )
            )
          }
        >
          <Input
            value={nic.hwaddr}
            onChange={(e) => {
              onChange({ ...nic, hwaddr: e.target.value.trim() });
            }}
            placeholder="auto"
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.bridge")}>
          <select
            className={fieldSelectClass}
            value={nic.bridge}
            onChange={(e) => {
              onChange({ ...nic, bridge: e.target.value });
            }}
          >
            <option value="">—</option>
            {bridges.map((b) => (
              <option key={b} value={b}>
                {b}
              </option>
            ))}
            {nic.bridge && !bridges.includes(nic.bridge) && (
              <option value={nic.bridge}>{nic.bridge}</option>
            )}
          </select>
        </Field>
        <Field label={t("containerResourcesPanel.iPv4CIDROrDHCP")}>
          <Input
            value={nic.ip}
            onChange={(e) => {
              onChange({ ...nic, ip: e.target.value });
            }}
            placeholder={t("containerResourcesPanel.dhcpOr19202")}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.iPv4Gateway")}>
          <Input
            value={nic.gw}
            onChange={(e) => {
              onChange({ ...nic, gw: e.target.value });
            }}
            placeholder="192.0.2.1"
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.iPv6CIDROrDHCP")}>
          <Input
            value={nic.ip6}
            onChange={(e) => {
              onChange({ ...nic, ip6: e.target.value });
            }}
            placeholder={t("containerResourcesPanel.autoDhcpOr2001Db8")}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.iPv6Gateway")}>
          <Input
            value={nic.gw6}
            onChange={(e) => {
              onChange({ ...nic, gw6: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.vlanTag2")}>
          <Input
            type="number"
            min={1}
            max={4094}
            value={nic.tag}
            onChange={(e) => {
              onChange({ ...nic, tag: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.rateLimitMBS")}>
          <Input
            type="number"
            min={0}
            step={0.1}
            value={nic.rate}
            onChange={(e) => {
              onChange({ ...nic, rate: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
        <Field label={t("containerResourcesPanel.mtu")}>
          <Input
            type="number"
            min={68}
            max={65535}
            value={nic.mtu}
            onChange={(e) => {
              onChange({ ...nic, mtu: e.target.value });
            }}
            className={fieldInputClass}
          />
        </Field>
      </FieldGrid>
      <Checks>
        <Check
          label={t("containerResourcesPanel.firewall")}
          checked={nic.firewall}
          onCheckedChange={(v) => {
            onChange({ ...nic, firewall: v === true });
          }}
        />
        <Check
          label={t("containerResourcesPanel.disconnect")}
          checked={nic.linkDown}
          onCheckedChange={(v) => {
            onChange({ ...nic, linkDown: v === true });
          }}
        />
        {hostManagedOffered && (
          <Check
            label={t("containerResourcesPanel.hostManaged")}
            checked={nic.hostManaged}
            onCheckedChange={(v) => {
              onChange({ ...nic, hostManaged: v === true });
            }}
          />
        )}
      </Checks>
      {nicProblem(nic) === "slaac" && (
        <p className="text-[12.5px] text-destructive">
          {t("containerResourcesPanel.hostManagedSlaacRefused")}
        </p>
      )}
    </fieldset>
  );
}
