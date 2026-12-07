import { useTranslation } from "react-i18next";
import { Field, NativeSelect } from "@/components/page/Field";
import { DISK_IMAGE_FORMATS } from "@/features/storage/types/storage";
import type { CloneSource } from "../lib/useCloneSource";

interface CloneSnapshotFieldProps {
  id: string;
  source: CloneSource;
  full: boolean;
}

/** The Snapshot select, shown when there is a choice to make. */
export function CloneSnapshotField({
  id,
  source,
  full,
}: CloneSnapshotFieldProps) {
  const { template, running, snapNames, snapname, setSnapChoice } = source;
  if (template || (!running && snapNames.length === 0)) return null;
  return (
    <Field
      label="Snapshot"
      htmlFor={id}
      warning={
        running &&
        full &&
        snapname === "" &&
        "A running container can be cloned in full only from a snapshot. Take one first."
      }
    >
      <NativeSelect
        id={id}
        value={snapname}
        onChange={(e) => {
          setSnapChoice(e.target.value);
        }}
      >
        {!running && <option value="">current</option>}
        {snapNames.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </NativeSelect>
    </Field>
  );
}

/**
 * The clone options of Proxmox's Clone window, for Clone, Clone to template
 * and Deploy: Resource pool, Mode (a template only), Snapshot, Target storage
 * (full mode) and Format (a VM's full clone onto a file store).
 */
export function CloneOptionFields({
  idPrefix,
  source,
}: {
  idPrefix: string;
  source: CloneSource;
}) {
  const { t } = useTranslation("vms");
  return (
    <>
      <Field label={t("cloneForm.pool")} htmlFor={`${idPrefix}-pool`}>
        <NativeSelect
          id={`${idPrefix}-pool`}
          value={source.pool}
          onChange={(e) => {
            source.setPool(e.target.value);
          }}
        >
          <option value="">{t("cloneForm.noPool")}</option>
          {source.poolOptions.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </NativeSelect>
      </Field>
      {source.template && (
        <Field
          label={t("cloneForm.mode")}
          htmlFor={`${idPrefix}-mode`}
          hint={
            source.full ? t("cloneForm.fullHint") : t("cloneForm.linkedHint")
          }
        >
          <NativeSelect
            id={`${idPrefix}-mode`}
            value={source.mode}
            onChange={(e) => {
              source.setMode(e.target.value === "full" ? "full" : "linked");
            }}
          >
            <option value="linked">{t("cloneForm.linked")}</option>
            <option value="full">{t("cloneForm.full")}</option>
          </NativeSelect>
        </Field>
      )}
      <CloneSnapshotField
        id={`${idPrefix}-snapshot`}
        source={source}
        full={source.full}
      />
      {source.full && (
        <Field label={t("cloneForm.storage")} htmlFor={`${idPrefix}-storage`}>
          <NativeSelect
            id={`${idPrefix}-storage`}
            value={source.storage}
            onChange={(e) => {
              source.setStorage(e.target.value);
            }}
          >
            <option value="">{t("cloneForm.sameAsSource")}</option>
            {source.storageOptions.map((s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ))}
          </NativeSelect>
        </Field>
      )}
      {source.formatOffered && (
        <Field label={t("cloneForm.format")} htmlFor={`${idPrefix}-format`}>
          <NativeSelect
            id={`${idPrefix}-format`}
            value={source.format}
            onChange={(e) => {
              source.setFormat(e.target.value);
            }}
          >
            {source.formatChoices.map((f) => (
              <option key={f} value={f}>
                {DISK_IMAGE_FORMATS.find((d) => d.value === f)?.label ?? f}
              </option>
            ))}
          </NativeSelect>
        </Field>
      )}
    </>
  );
}
