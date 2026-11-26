import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown } from "lucide-react";
import { Input } from "@/components/ui/input";
import { Check, Checks, Field, FieldGrid } from "./HardwareRows";
import { fieldInputClass, fieldSelectClass } from "./field-classes";
import { busTakes, cacheModes } from "../../lib/vm-config-constants";
import {
  AIO_MODES,
  DRIVE_LIMITS,
  aioNativeNeedsDirectCache,
  driveLimitProblemText,
  type DriveLimitProblem,
  type DriveOptions,
} from "../../lib/drive-options";

/**
 * The options of one hard disk, as Proxmox's disk editor lays them out
 * (www/manager6/qemu/HDEdit.js): Cache, Async IO, the flags, and the
 * bandwidth limits. Values and labels only: the panel owns the state and
 * builds what is sent (lib/drive-options).
 */
export function DriveOptionsFields({
  idPrefix,
  bus,
  value,
  stored,
  running = false,
  lead,
  problem = null,
  onChange,
}: {
  /** Prefixes the checkboxes' ids. */
  idPrefix: string;
  bus: string;
  value: DriveOptions;
  /** The options as stored, kept in the selects after another pick. */
  stored?: DriveOptions;
  running?: boolean;
  /** Fields shown before Cache, in the same grid. */
  lead?: ReactNode;
  /** What Proxmox refuses in the limits as they now stand (driveLimitProblem). */
  problem?: DriveLimitProblem | null;
  onChange: (next: DriveOptions) => void;
}) {
  const { t } = useTranslation("vms");
  const update = (partial: Partial<DriveOptions>) => {
    onChange({ ...value, ...partial });
  };
  const limitsSet = DRIVE_LIMITS.filter(
    (l) => value.limits[l.key].trim() !== "",
  ).length;
  const storedCache =
    stored?.cache && !cacheModes.some((c) => c.value === stored.cache)
      ? stored.cache
      : "";
  const storedAio =
    stored?.aio && !(AIO_MODES as readonly string[]).includes(stored.aio)
      ? stored.aio
      : "";
  const flags = [
    { key: "discard", label: t("hardwarePanel.discard2"), takes: true },
    {
      key: "iothread",
      label: t("hardwarePanel.ioThread"),
      takes: busTakes(bus, "iothread"),
    },
    {
      key: "ssd",
      label: t("hardwarePanel.ssdEmulation"),
      takes: busTakes(bus, "ssd"),
    },
    {
      key: "ro",
      label: t("hardwarePanel.readOnly"),
      takes: busTakes(bus, "ro"),
    },
  ] as const;

  return (
    <>
      <FieldGrid>
        {lead}
        <Field label={t("hardwarePanel.cache")}>
          <select
            className={fieldSelectClass}
            value={value.cache}
            onChange={(e) => {
              update({ cache: e.target.value });
            }}
          >
            <option value="">{t("hardwarePanel.default")}</option>
            {storedCache && (
              <option value={storedCache}>
                {t("hardwarePanel.valueCurrent", { value: storedCache })}
              </option>
            )}
            {cacheModes.map((c) => (
              <option key={c.value} value={c.value}>
                {c.label}
              </option>
            ))}
          </select>
        </Field>
        <Field label={t("hardwarePanel.asyncIO")}>
          <select
            className={fieldSelectClass}
            value={value.aio}
            onChange={(e) => {
              update({ aio: e.target.value });
            }}
          >
            <option value="">{t("hardwarePanel.aioDefault")}</option>
            {storedAio && (
              <option value={storedAio}>
                {t("hardwarePanel.valueCurrent", { value: storedAio })}
              </option>
            )}
            {AIO_MODES.map((mode) => (
              <option key={mode} value={mode}>
                {mode}
              </option>
            ))}
          </select>
        </Field>
      </FieldGrid>
      <Checks>
        {flags.map((flag) => (
          <Check
            key={flag.key}
            id={`${idPrefix}-${flag.key}`}
            label={flag.label}
            checked={value[flag.key] && flag.takes}
            disabled={!flag.takes}
            onCheckedChange={(v) => {
              update({ [flag.key]: v === true });
            }}
          />
        ))}
        <Check
          id={`${idPrefix}-backup`}
          label={t("hardwarePanel.backup")}
          checked={value.backup}
          onCheckedChange={(v) => {
            update({ backup: v === true });
          }}
        />
        <Check
          id={`${idPrefix}-noreplicate`}
          label={t("hardwarePanel.skipReplication")}
          checked={value.noReplicate}
          onCheckedChange={(v) => {
            update({ noReplicate: v === true });
          }}
        />
      </Checks>
      {aioNativeNeedsDirectCache(value) && (
        <p className="text-[12.5px] text-amber-700 dark:text-amber-400">
          {t("hardwarePanel.aioNativeNeedsDirectCache")}
        </p>
      )}
      <details className="group">
        <summary className="flex cursor-pointer list-none items-center gap-1.5 text-[13px] font-medium text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
          <ChevronDown
            aria-hidden="true"
            className="h-3.5 w-3.5 -rotate-90 transition-transform group-open:rotate-0"
          />
          {t("hardwarePanel.bandwidthLimits")}
          {limitsSet > 0 && (
            <span className="font-normal">
              {t("hardwarePanel.limitsSet", { count: limitsSet })}
            </span>
          )}
        </summary>
        <FieldGrid className="mt-2 grid-cols-2">
          {DRIVE_LIMITS.map((limit) => (
            <Field
              key={limit.key}
              label={limit.label}
              note={
                problem?.field === limit.key && (
                  <p className="mt-1 text-[12.5px] text-destructive">
                    {driveLimitProblemText(problem)}
                  </p>
                )
              }
            >
              <Input
                type="number"
                min={limit.min}
                step={limit.step}
                value={value.limits[limit.key]}
                onChange={(e) => {
                  update({
                    limits: { ...value.limits, [limit.key]: e.target.value },
                  });
                }}
                placeholder={
                  limit.key.endsWith("_max")
                    ? t("hardwarePanel.default")
                    : t("hardwarePanel.unlimited")
                }
                className={fieldInputClass}
              />
            </Field>
          ))}
        </FieldGrid>
        {problem && problem.field === null && (
          <p className="mt-2 text-[12.5px] text-destructive">
            {driveLimitProblemText(problem)}
          </p>
        )}
      </details>
      {running && (
        <p className="text-[12.5px] text-muted-foreground">
          {t("hardwarePanel.limitsApplyAtOnce")}
        </p>
      )}
    </>
  );
}
