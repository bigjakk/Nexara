import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import {
  PVE_FEATURES,
  isPVEAtLeast,
  isPVEVersionKnown,
} from "@/lib/pve-version";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { useCluster } from "../api/cluster-queries";
import {
  useCreateMetricServer,
  useMetricServer,
  useUpdateMetricServer,
} from "../api/metric-server-queries";
import {
  METRIC_SERVER_TYPES,
  type MetricServerValues,
  checkMetricServerValues,
  defaultMetricServerPort,
  metricServerCreateBody,
  metricServerOptionShown,
  metricServerUpdateBody,
  metricServerValuesOf,
  newMetricServerValues,
  withOTelProtocol,
} from "../lib/metric-server-form";

/** What the dialog is open for: a new server, or one by its id and type. */
export type MetricServerTarget =
  { mode: "create" } | { mode: "edit"; id: string; type: string };

interface MetricServerDialogProps {
  clusterId: string;
  target: MetricServerTarget;
  onClose: () => void;
}

/** A field of a type's form, in the order of Proxmox's editor, by its key. */
interface FieldDef {
  key: string;
  /** Its label, a key of the clusters namespace. */
  labelKey: string;
  kind: "text" | "number" | "select" | "checkbox" | "secret" | "json";
  placeholder?: string;
  /** Each option's value and label; a label to translate is a key of the clusters namespace. */
  options?: readonly [value: string, label: string, translated?: true][];
  /** For JSON, write-only as a secret is. */
  secret?: true;
}

const FIELDS: Record<string, readonly FieldDef[]> = {
  influxdb: [
    {
      key: "influxdbproto",
      labelKey: "metricServerDialog.protocol",
      kind: "select",
      options: [
        ["udp", "UDP"],
        ["http", "HTTP"],
        ["https", "HTTPS"],
      ],
    },
    {
      key: "organization",
      labelKey: "metricServerDialog.organization",
      kind: "text",
      placeholder: "proxmox",
    },
    {
      key: "bucket",
      labelKey: "metricServerDialog.bucket",
      kind: "text",
      placeholder: "proxmox",
    },
    { key: "token", labelKey: "metricServerDialog.token", kind: "secret" },
    {
      key: "api-path-prefix",
      labelKey: "metricServerDialog.apiPathPrefix",
      kind: "text",
    },
    {
      key: "timeout",
      labelKey: "metricServerDialog.timeout",
      kind: "number",
      placeholder: "1",
    },
    {
      key: "max-body-size",
      labelKey: "metricServerDialog.batchSize",
      kind: "number",
      placeholder: "25000000",
    },
    {
      key: "mtu",
      labelKey: "metricServerDialog.mtu",
      kind: "number",
      placeholder: "1500",
    },
    {
      key: "verify-certificate",
      labelKey: "metricServerDialog.verifyCertificate",
      kind: "checkbox",
    },
  ],
  graphite: [
    {
      key: "path",
      labelKey: "metricServerDialog.path",
      kind: "text",
      placeholder: "proxmox",
    },
    {
      key: "proto",
      labelKey: "metricServerDialog.protocol",
      kind: "select",
      options: [
        ["udp", "UDP"],
        ["tcp", "TCP"],
      ],
    },
    {
      key: "mtu",
      labelKey: "metricServerDialog.mtu",
      kind: "number",
      placeholder: "1500",
    },
    {
      key: "timeout",
      labelKey: "metricServerDialog.tcpTimeout",
      kind: "number",
      placeholder: "1",
    },
  ],
  opentelemetry: [
    {
      key: "otel-protocol",
      labelKey: "metricServerDialog.protocol",
      kind: "select",
      options: [
        ["http", "HTTP"],
        ["https", "HTTPS"],
      ],
    },
    { key: "otel-path", labelKey: "metricServerDialog.path", kind: "text" },
    {
      key: "otel-timeout",
      labelKey: "metricServerDialog.timeout",
      kind: "number",
    },
    {
      key: "otel-max-body-size",
      labelKey: "metricServerDialog.maxBodySize",
      kind: "number",
    },
    {
      key: "otel-compression",
      labelKey: "metricServerDialog.compression",
      kind: "select",
      options: [
        ["none", "metricServerDialog.none", true],
        ["gzip", "Gzip"],
      ],
    },
    {
      key: "otel-verify-ssl",
      labelKey: "metricServerDialog.verifySSL",
      kind: "checkbox",
    },
    {
      key: "otel-headers",
      labelKey: "metricServerDialog.headers",
      kind: "json",
      secret: true,
      placeholder: '{"Authorization": "Bearer <token>"}',
    },
    {
      key: "otel-resource-attributes",
      labelKey: "metricServerDialog.resourceAttributes",
      kind: "json",
      placeholder: '{"environment": "production"}',
    },
  ],
};

const SELECT_CLASS =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/**
 * Add or edit an external metric server, as Proxmox's InfluxDB, Graphite and
 * OpenTelemetry editors do. An edit sends server and port, which Proxmox
 * requires, and what changed; a token or OpenTelemetry headers are never
 * shown, and left blank the stored ones stay. Mounted only while open.
 */
export function MetricServerDialog({
  clusterId,
  target,
  onClose,
}: MetricServerDialogProps) {
  const { t } = useTranslation("clusters");
  const editing = target.mode === "edit";
  const query = useMetricServer(clusterId, editing ? target.id : "");
  const create = useCreateMetricServer(clusterId);
  const update = useUpdateMetricServer(clusterId);
  // A save that lands once the dialog has closed is toasted.
  const settle = useSaveOutcome();
  // OpenTelemetry from Proxmox VE 9.0, or while the version is not known.
  const version = useCluster(clusterId).data?.pve_version ?? "";
  const otelOffered =
    !isPVEVersionKnown(version) ||
    isPVEAtLeast(version, PVE_FEATURES.METRIC_OTEL);

  const [id, setId] = useState("");
  const [type, setType] = useState(editing ? target.type : "influxdb");
  // What an edit opened with, from its own read; null until that is in.
  const [opened, setOpened] = useState<MetricServerValues | null>(null);
  const [values, setValues] = useState<MetricServerValues>(() =>
    newMetricServerValues("influxdb"),
  );
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [failure, setFailure] = useState<{
    text: string;
    keepHint: boolean;
  } | null>(null);

  // An edit fills the form from a fresh read, not a copy kept from an earlier
  // one, so what it sends is what moved from what Proxmox has now.
  useEffect(() => {
    if (!editing || opened !== null || !query.data || query.isFetching) return;
    const read = metricServerValuesOf(query.data);
    setType(query.data.type);
    setOpened(read);
    setValues(read);
  }, [editing, opened, query.data, query.isFetching]);

  const set = (key: string, value: string) => {
    setValues((v) =>
      key === "otel-protocol"
        ? withOTelProtocol(v, value)
        : { ...v, [key]: value },
    );
  };

  // A new type starts from its own defaults; a port left at the old type's
  // default moves to the new one's.
  const changeType = (next: string) => {
    const fresh = newMetricServerValues(next);
    const port = values["port"] ?? "";
    setValues({
      ...fresh,
      server: values["server"] ?? "",
      port:
        port === "" || port === String(defaultMetricServerPort(type))
          ? (fresh["port"] ?? "")
          : port,
    });
    setType(next);
    setErrors({});
  };

  const pending = create.isPending || update.isPending;
  const loading = editing && opened === null;
  const enabled = values["disable"] !== "1";
  // Proxmox tests an OpenTelemetry server's connection even when it is
  // disabled (OpenTelemetry.pm test_connection), the others' only when not.
  const testsAlways = type === "opentelemetry";

  const save = () => {
    if (loading || pending) return;
    const found = checkMetricServerValues(type, values);
    if (!editing && id.trim() === "")
      found["id"] = t("metricServerDialog.enterName");
    setErrors(found);
    if (Object.keys(found).length > 0) return;
    setFailure(null);
    // Proxmox's connection test refused it (Nexara answers 502 with its words):
    // a disabled server is saved without one, but for OpenTelemetry.
    const testable = enabled && !testsAlways;
    settle<unknown>(
      editing && opened !== null
        ? update.mutateAsync({
            id: target.id,
            body: metricServerUpdateBody(type, opened, values),
          })
        : create.mutateAsync(metricServerCreateBody(id, type, values)),
      {
        action: editing
          ? t("metricServerDialog.savingAction", { id: target.id })
          : t("metricServerDialog.addingAction", { id: id.trim() }),
        onSuccess: onClose,
        onError: (err) => {
          setFailure({
            text: describeError(err) || t("metricServerDialog.requestFailed"),
            keepHint:
              testable && err instanceof ApiClientError && err.status === 502,
          });
        },
      },
    );
  };

  const field = (def: FieldDef) => {
    if (!metricServerOptionShown(type, def.key, values)) return null;
    const htmlId = `metric-server-${def.key}`;
    const value = values[def.key] ?? "";
    const error = errors[def.key];
    if (def.kind === "checkbox") {
      return (
        <div key={def.key} className="flex items-center gap-2 sm:col-span-2">
          <Checkbox
            id={htmlId}
            checked={value !== "0"}
            onCheckedChange={(v) => {
              set(def.key, v === true ? "1" : "0");
            }}
          />
          <Label htmlFor={htmlId}>{t(def.labelKey)}</Label>
        </div>
      );
    }
    return (
      <div
        key={def.key}
        className={
          def.kind === "json" ? "space-y-1.5 sm:col-span-2" : "space-y-1.5"
        }
      >
        <Label htmlFor={htmlId}>{t(def.labelKey)}</Label>
        {def.kind === "json" ? (
          <Textarea
            id={htmlId}
            value={value}
            rows={3}
            spellCheck={false}
            autoComplete="off"
            className="font-mono text-xs"
            placeholder={def.placeholder}
            aria-invalid={error !== undefined}
            onChange={(e) => {
              set(def.key, e.target.value);
            }}
          />
        ) : def.kind === "select" ? (
          <select
            id={htmlId}
            className={SELECT_CLASS}
            value={value}
            onChange={(e) => {
              set(def.key, e.target.value);
            }}
          >
            {(def.options ?? []).map(([v, label, translated]) => (
              <option key={v} value={v}>
                {translated ? t(label) : label}
              </option>
            ))}
          </select>
        ) : (
          <Input
            id={htmlId}
            value={value}
            type={def.kind === "secret" ? "password" : undefined}
            // Browsers ignore "off" on a password field and offer the saved
            // Nexara login; "new-password" says this is no login field.
            autoComplete={def.kind === "secret" ? "new-password" : undefined}
            inputMode={def.kind === "number" ? "numeric" : undefined}
            placeholder={
              def.kind === "secret" && editing
                ? t("metricServerDialog.unchanged")
                : def.placeholder
            }
            aria-invalid={error !== undefined}
            onChange={(e) => {
              set(def.key, e.target.value);
            }}
          />
        )}
        {def.secret && editing && (
          <p className="text-xs text-muted-foreground">
            {t("metricServerDialog.headersHint")}
          </p>
        )}
        {def.key === "token" && editing && (
          <div className="flex items-center gap-2">
            <Checkbox
              id="metric-server-clear-token"
              checked={values["clear-token"] === "1"}
              disabled={value !== ""}
              onCheckedChange={(v) => {
                set("clear-token", v === true ? "1" : "");
              }}
            />
            <Label htmlFor="metric-server-clear-token">
              {t("metricServerDialog.clearToken")}
            </Label>
          </div>
        )}
        {error !== undefined && (
          <p className="text-xs text-destructive">{error}</p>
        )}
      </div>
    );
  };

  const typeLabel =
    METRIC_SERVER_TYPES.find((t) => t.value === type)?.label ?? type;
  const fieldError = (key: string) =>
    errors[key] !== undefined && (
      <p className="text-xs text-destructive">{errors[key]}</p>
    );

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {editing
              ? t("metricServerDialog.editTitle", { id: target.id })
              : t("metricServerDialog.addTitle")}
          </DialogTitle>
          <DialogDescription>
            {testsAlways
              ? t("metricServerDialog.testsAlways")
              : t("metricServerDialog.testsWhenEnabled")}
          </DialogDescription>
        </DialogHeader>
        {loading ? (
          query.isError ? (
            <p role="alert" className="text-sm text-destructive">
              {describeError(query.error) ||
                t("metricServerDialog.requestFailed")}
            </p>
          ) : (
            <Skeleton className="h-40 w-full" />
          )
        ) : (
          <form
            id="metric-server-form"
            noValidate
            onSubmit={(e) => {
              e.preventDefault();
              save();
            }}
            className="grid grid-cols-1 gap-3 sm:grid-cols-2"
          >
            <div className="space-y-1.5">
              <Label htmlFor="metric-server-id">{t("common:name")}</Label>
              {editing ? (
                <p id="metric-server-id" className="py-1.5 font-mono text-sm">
                  {target.id}
                </p>
              ) : (
                <Input
                  id="metric-server-id"
                  value={id}
                  aria-invalid={errors["id"] !== undefined}
                  onChange={(e) => {
                    setId(e.target.value);
                  }}
                />
              )}
              {fieldError("id")}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="metric-server-type">{t("common:type")}</Label>
              {editing ? (
                <p id="metric-server-type" className="py-1.5 text-sm">
                  {typeLabel}
                </p>
              ) : (
                <select
                  id="metric-server-type"
                  className={SELECT_CLASS}
                  value={type}
                  onChange={(e) => {
                    changeType(e.target.value);
                  }}
                >
                  {METRIC_SERVER_TYPES.filter(
                    (t) => t.value !== "opentelemetry" || otelOffered,
                  ).map((t) => (
                    <option key={t.value} value={t.value}>
                      {t.label}
                    </option>
                  ))}
                </select>
              )}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="metric-server-server">
                {t("metricServerDialog.server")}
              </Label>
              <Input
                id="metric-server-server"
                value={values["server"] ?? ""}
                aria-invalid={errors["server"] !== undefined}
                onChange={(e) => {
                  set("server", e.target.value);
                }}
              />
              {fieldError("server")}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="metric-server-port">
                {t("metricServerDialog.port")}
              </Label>
              <Input
                id="metric-server-port"
                value={values["port"] ?? ""}
                inputMode="numeric"
                aria-invalid={errors["port"] !== undefined}
                onChange={(e) => {
                  set("port", e.target.value);
                }}
              />
              {fieldError("port")}
            </div>
            <div className="flex items-center gap-2 sm:col-span-2">
              <Checkbox
                id="metric-server-enabled"
                checked={enabled}
                onCheckedChange={(v) => {
                  set("disable", v === true ? "0" : "1");
                }}
              />
              <Label htmlFor="metric-server-enabled">
                {t("common:enabled")}
              </Label>
            </div>
            {(FIELDS[type] ?? []).map(field)}
          </form>
        )}
        {failure !== null && (
          <p role="alert" className="text-sm text-destructive">
            {failure.text}
            {failure.keepHint && ` ${t("metricServerDialog.saveDisabledHint")}`}
          </p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            type="submit"
            form="metric-server-form"
            disabled={loading || pending}
          >
            {pending
              ? t("common:saving")
              : editing
                ? t("common:save")
                : t("common:add")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
