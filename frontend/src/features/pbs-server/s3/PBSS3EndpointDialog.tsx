import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import {
  PBS_FEATURES,
  pbsOffers,
  usePBSVersion,
} from "@/features/backup/lib/pbs-version";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useSavePBSS3Endpoint, type PBSS3Endpoint } from "./pbs-s3-queries";
import {
  buildS3Save,
  s3FormValues,
  s3NeedsKeys,
  S3_QUIRKS,
  type S3FormValues,
} from "./s3-endpoint-form";

// An endpoint's id, S3_CLIENT_ID_SCHEMA: a PBS safe id of 3 to 32 characters.
const ID = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/;

/**
 * PBS's S3 endpoint editor (www/window/S3ClientEdit.js): id, endpoint, port,
 * path style, region, keys and fingerprint, and under Advanced the rate limits,
 * request limits, node proxy and provider quirks, each behind the PBS version
 * that has it. The keys are write-only: an edit shows "Unchanged" and sends a
 * key only when one is typed.
 */
export function PBSS3EndpointDialog({
  pbsId,
  endpoint,
  onClose,
}: {
  pbsId: string;
  /** The endpoint to change, with the save token it was read with; null adds one. */
  endpoint: PBSS3Endpoint | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-s3");
  const version = usePBSVersion(pbsId);
  const save = useSavePBSS3Endpoint(pbsId);
  const settle = useSaveOutcome();
  const base = useId();
  const creating = endpoint === null;
  const [id, setId] = useState(endpoint?.id ?? "");
  const [values, setValues] = useState<S3FormValues>(() =>
    s3FormValues(endpoint),
  );
  const [advanced, setAdvanced] = useState(false);
  const set = <K extends keyof S3FormValues>(
    key: K,
    value: S3FormValues[K],
  ) => {
    setValues((prev) => ({ ...prev, [key]: value }));
  };

  const offers = {
    quirks: pbsOffers(version, PBS_FEATURES.S3_PROVIDER_QUIRKS),
    rateLimits: pbsOffers(version, PBS_FEATURES.S3_RATE_LIMITS),
    requestLimits: pbsOffers(version, PBS_FEATURES.S3_REQUEST_LIMITS),
    nodeProxy: pbsOffers(version, PBS_FEATURES.S3_NODE_PROXY),
  };
  const quirks = S3_QUIRKS.filter(
    (q) =>
      q !== "delete-objects-via-delete-object" ||
      pbsOffers(version, PBS_FEATURES.S3_DELETE_OBJECTS_QUIRK),
  );
  // Pointing the stored keys somewhere new asks for both keys again.
  const keyAgain =
    !creating && s3NeedsKeys(buildS3Save(values, id, endpoint, offers));
  const idInvalid =
    creating &&
    id !== "" &&
    !(ID.test(id) && id.length >= 3 && id.length <= 32);
  const ready =
    id !== "" &&
    !idInvalid &&
    values.endpoint.trim() !== "" &&
    !keyAgain &&
    (!creating || (values.accessKey !== "" && values.secretKey !== ""));
  const showAdvanced =
    offers.quirks ||
    offers.rateLimits ||
    offers.requestLimits ||
    offers.nodeProxy;

  const submit = () => {
    if (!ready) return;
    settle(
      save.mutateAsync({
        create: creating,
        ...buildS3Save(values, id, endpoint, offers),
      }),
      {
        action: t("dialog.saveAction", { name: id }),
        onSuccess: onClose,
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  };

  const placeholder = creating ? undefined : t("dialog.unchanged");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {creating
              ? t("dialog.addTitle")
              : t("dialog.editTitle", { name: id })}
          </DialogTitle>
        </DialogHeader>
        <FieldGrid>
          <Field
            label={t("dialog.id")}
            htmlFor={`${base}-id`}
            error={idInvalid ? t("dialog.idInvalid") : undefined}
          >
            <Input
              id={`${base}-id`}
              value={id}
              disabled={!creating}
              maxLength={32}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                setId(e.target.value);
              }}
            />
          </Field>
          <Field label={t("dialog.region")} htmlFor={`${base}-region`}>
            <Input
              id={`${base}-region`}
              value={values.region}
              placeholder={t("dialog.regionDefault")}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                set("region", e.target.value);
              }}
            />
          </Field>
          <Field
            label={t("dialog.endpoint")}
            htmlFor={`${base}-endpoint`}
            hint={t("dialog.endpointHint", {
              bucket: "{{bucket}}",
              region: "{{region}}",
            })}
          >
            <Input
              id={`${base}-endpoint`}
              value={values.endpoint}
              placeholder="{{bucket}}.s3.{{region}}.amazonaws.com"
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                set("endpoint", e.target.value);
              }}
            />
          </Field>
          <Field label={t("dialog.port")} htmlFor={`${base}-port`}>
            <Input
              id={`${base}-port`}
              type="number"
              min={1}
              max={65535}
              value={values.port}
              placeholder={t("dialog.portDefault")}
              onChange={(e) => {
                set("port", e.target.value);
              }}
            />
          </Field>
          <Field
            label={t("dialog.accessKey")}
            htmlFor={`${base}-access`}
            {...(keyAgain ? { error: t("dialog.keyAgain") } : {})}
          >
            <Input
              id={`${base}-access`}
              type="password"
              value={values.accessKey}
              placeholder={placeholder}
              autoComplete="off"
              onChange={(e) => {
                set("accessKey", e.target.value);
              }}
            />
          </Field>
          <Field
            label={t("dialog.secretKey")}
            htmlFor={`${base}-secret`}
            {...(keyAgain ? { error: t("dialog.keyAgain") } : {})}
          >
            <Input
              id={`${base}-secret`}
              type="password"
              value={values.secretKey}
              placeholder={placeholder}
              autoComplete="new-password"
              onChange={(e) => {
                set("secretKey", e.target.value);
              }}
            />
          </Field>
          <Field
            label={t("dialog.fingerprint")}
            htmlFor={`${base}-fingerprint`}
            hint={t("dialog.fingerprintHint")}
            className="sm:col-span-2"
          >
            <Input
              id={`${base}-fingerprint`}
              value={values.fingerprint}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => {
                set("fingerprint", e.target.value);
              }}
            />
          </Field>
          <CheckField
            id={`${base}-path`}
            label={t("dialog.pathStyle")}
            hint={t("dialog.pathStyleHint")}
            checked={values.pathStyle}
            onCheckedChange={(on) => {
              set("pathStyle", on);
            }}
            className="sm:col-span-2"
          />
        </FieldGrid>
        {showAdvanced && (
          <div className="space-y-3">
            <Button
              variant="ghost"
              size="sm"
              aria-expanded={advanced}
              onClick={() => {
                setAdvanced(!advanced);
              }}
            >
              {t("dialog.advanced")}
            </Button>
            {advanced && (
              <FieldGrid>
                {offers.rateLimits &&
                  (
                    [
                      ["rateIn", "rateIn", "unlimited"],
                      ["rateOut", "rateOut", "unlimited"],
                      ["burstIn", "burstIn", "sameAsRate"],
                      ["burstOut", "burstOut", "sameAsRate"],
                    ] as const
                  ).map(([key, label, empty]) => (
                    <Field
                      key={key}
                      label={t(`dialog.${label}`)}
                      htmlFor={`${base}-${key}`}
                    >
                      <Input
                        id={`${base}-${key}`}
                        value={values[key]}
                        placeholder={t(`dialog.${empty}`)}
                        autoComplete="off"
                        onChange={(e) => {
                          set(key, e.target.value);
                        }}
                      />
                    </Field>
                  ))}
                {offers.requestLimits &&
                  (
                    [
                      ["limitActive", "limitActive"],
                      ["limitPassive", "limitPassive"],
                    ] as const
                  ).map(([key, label]) => (
                    <Field
                      key={key}
                      label={t(`dialog.${label}`)}
                      htmlFor={`${base}-${key}`}
                    >
                      <Input
                        id={`${base}-${key}`}
                        type="number"
                        min={1}
                        value={values[key]}
                        placeholder={t("dialog.unlimited")}
                        onChange={(e) => {
                          set(key, e.target.value);
                        }}
                      />
                    </Field>
                  ))}
                {offers.nodeProxy && (
                  <CheckField
                    id={`${base}-proxy`}
                    label={t("dialog.useNodeProxy")}
                    hint={t("dialog.useNodeProxyHint")}
                    checked={values.useNodeProxy}
                    onCheckedChange={(on) => {
                      set("useNodeProxy", on);
                    }}
                    className="sm:col-span-2"
                  />
                )}
                {offers.quirks &&
                  quirks.map((quirk) => (
                    <CheckField
                      key={quirk}
                      id={`${base}-${quirk}`}
                      label={t(`dialog.quirks.${quirk}`)}
                      checked={values.quirks.includes(quirk)}
                      onCheckedChange={(on) => {
                        set(
                          "quirks",
                          on
                            ? [...values.quirks, quirk]
                            : values.quirks.filter((q) => q !== quirk),
                        );
                      }}
                      className="sm:col-span-2"
                    />
                  ))}
              </FieldGrid>
            )}
          </div>
        )}
        {save.error !== null && (
          <p className="text-sm text-destructive">{save.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button onClick={submit} disabled={!ready || save.isPending}>
            {save.isPending ? t("dialog.saving") : t("common:save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
