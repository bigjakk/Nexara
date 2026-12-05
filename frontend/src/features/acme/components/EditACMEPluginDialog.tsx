import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useACMEChallengeSchema,
  useACMEPlugin,
  useUpdateACMEPlugin,
  type ACMEPluginForEdit,
} from "@/features/acme/api/acme-queries";
import {
  needsPluginData,
  pluginUpdateBody,
  type PluginEditValues,
} from "@/features/acme/lib/plugin-edit";
import { getSchemaDataFields } from "@/features/acme/lib/schema-fields";

/** The body of the Edit plugin dialog: Plugin ID, validation delay, DNS API and its credentials. */
export function EditACMEPluginDialog({
  clusterId,
  id,
  onClose,
}: {
  clusterId: string;
  id: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("clusters");
  const query = useACMEPlugin(clusterId, id);
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <p role="alert" className="text-sm text-destructive">
        {describeError(query.error) || t("editACMEPluginDialog.readFailed")}
      </p>
    ) : (
      <Skeleton className="h-40 w-full" />
    );
  }
  return (
    <PluginForm
      key={generation}
      clusterId={clusterId}
      opened={opened}
      onClose={onClose}
      onReload={reload}
    />
  );
}

function PluginForm({
  clusterId,
  opened,
  onClose,
  onReload,
}: {
  clusterId: string;
  opened: ACMEPluginForEdit;
  onClose: () => void;
  onReload: () => Promise<boolean>;
}) {
  const { t } = useTranslation("clusters");
  const update = useUpdateACMEPlugin(clusterId);
  const settle = useSaveOutcome();
  const schemaQuery = useACMEChallengeSchema(clusterId);
  const sending = useRef(false);
  const [values, setValues] = useState<PluginEditValues>({
    api: opened.api ?? "",
    delay:
      opened["validation-delay"] === undefined
        ? ""
        : String(opened["validation-delay"]),
    dataFields: {},
    rawData: "",
  });
  const [failure, setFailure] = useState("");
  const [stale, setStale] = useState(false);
  const isDNS = opened.type === "dns";

  const dnsSchemas = (schemaQuery.data ?? [])
    .filter((s) => s.type === "dns")
    .sort((a, b) => a.name.localeCompare(b.name));
  const selected = dnsSchemas.find((s) => s.id === values.api);
  const fields = selected ? getSchemaDataFields(selected) : [];
  const held = isDNS && needsPluginData(opened, values);

  const onSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    if (sending.current || stale || held) return;
    const body = pluginUpdateBody(opened, values, opened.digest ?? "");
    if (body === null) {
      onClose();
      return;
    }
    sending.current = true;
    setFailure("");
    const sent = update.mutateAsync({ id: opened.plugin, body });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("editACMEPluginDialog.saving", { id: opened.plugin }),
      onSuccess: onClose,
      onError: (err) => {
        if (err instanceof ApiClientError && err.status === 409) {
          setStale(true);
        } else {
          setFailure(
            describeError(err) || t("editACMEPluginDialog.saveFailed"),
          );
        }
      },
    });
  };

  return (
    <form onSubmit={onSubmit} noValidate className="space-y-4">
      <div className="space-y-1">
        <Label>{t("editACMEPluginDialog.pluginId")}</Label>
        <p className="py-1.5 font-mono text-sm">{opened.plugin}</p>
      </div>
      <div className="space-y-2">
        <Label htmlFor="acme-edit-delay">
          {t("editACMEPluginDialog.delay")}
        </Label>
        <Input
          id="acme-edit-delay"
          type="number"
          min={0}
          max={172800}
          placeholder="30"
          value={values.delay}
          onChange={(e) => {
            setValues((v) => ({ ...v, delay: e.target.value }));
          }}
        />
      </div>
      {isDNS && (
        <>
          <div className="space-y-2">
            <Label>{t("editACMEPluginDialog.api")}</Label>
            <Select
              value={values.api}
              onValueChange={(api) => {
                setValues((v) => ({ ...v, api, dataFields: {}, rawData: "" }));
              }}
            >
              <SelectTrigger aria-label={t("editACMEPluginDialog.api")}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent className="max-h-[300px]">
                {dnsSchemas.map((s) => (
                  <SelectItem key={s.id} value={s.id}>
                    {s.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="panel space-y-3 rounded-[8px] px-3.5 py-3">
            <p className="text-xs text-muted-foreground">
              {t("editACMEPluginDialog.dataHint")}
            </p>
            {fields.map((f) => (
              <div key={f.key} className="space-y-1">
                <Label className="text-xs" htmlFor={`acme-edit-${f.key}`}>
                  {f.key}
                </Label>
                <Input
                  id={`acme-edit-${f.key}`}
                  type="password"
                  autoComplete="off"
                  value={values.dataFields[f.key] ?? ""}
                  placeholder={f.description}
                  onChange={(e) => {
                    setValues((v) => ({
                      ...v,
                      dataFields: { ...v.dataFields, [f.key]: e.target.value },
                    }));
                  }}
                />
              </div>
            ))}
            {values.api !== "" &&
              fields.length === 0 &&
              !schemaQuery.isLoading && (
                <div className="space-y-1">
                  <Label className="text-xs" htmlFor="acme-edit-raw">
                    {t("editACMEPluginDialog.apiData")}
                  </Label>
                  <Textarea
                    id="acme-edit-raw"
                    autoComplete="off"
                    rows={4}
                    value={values.rawData}
                    placeholder={"KEY=value\nKEY2=value2"}
                    onChange={(e) => {
                      setValues((v) => ({ ...v, rawData: e.target.value }));
                    }}
                  />
                </div>
              )}
            {held && (
              <p role="status" className="text-xs text-destructive">
                {t("editACMEPluginDialog.needsData")}
              </p>
            )}
          </div>
        </>
      )}
      {stale && (
        <div role="alert" className="space-y-2 text-sm text-destructive">
          <p>{t("editACMEPluginDialog.stale")}</p>
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => {
              void onReload();
            }}
          >
            {t("editACMEPluginDialog.reload")}
          </Button>
        </div>
      )}
      {failure !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {failure}
        </p>
      )}
      <DialogFooter>
        <Button type="submit" disabled={held || stale || update.isPending}>
          {t("editACMEPluginDialog.save")}
        </Button>
      </DialogFooter>
    </form>
  );
}
