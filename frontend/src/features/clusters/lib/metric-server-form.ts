import i18n from "@/lib/i18n";
import { checkInteger } from "@/lib/field-checks";
import { settle } from "@/lib/settle";
import type { MetricServerConfig } from "../api/metric-server-queries";

/**
 * The metric server dialog's rules, transcribed from Proxmox's editors
 * (pve-manager www/manager6/dc/MetricServerView.js) and the plugins' schemas
 * (PVE/Status/{Plugin,InfluxDB,Graphite,OpenTelemetry}.pm).
 */
export type MetricServerType = "influxdb" | "graphite" | "opentelemetry";

export const METRIC_SERVER_TYPES: readonly {
  value: MetricServerType;
  label: string;
}[] = [
  { value: "influxdb", label: "InfluxDB" },
  { value: "graphite", label: "Graphite" },
  { value: "opentelemetry", label: "OpenTelemetry" },
];

/**
 * A type's port when none is stored: the value its editor starts with. An
 * OpenTelemetry server's follows its protocol, as Proxmox reads it
 * (OpenTelemetry.pm _get_otlp_url).
 */
export function defaultMetricServerPort(
  type: string,
  otelProtocol?: string,
): number {
  if (type === "graphite") return 2003;
  if (type === "opentelemetry") return otelProtocol === "http" ? 4317 : 4318;
  return 8089;
}

/**
 * The dialog's values by Proxmox's key, as typed: a checkbox is "1" or "0", a
 * select its option's value. An option the type does not have is absent.
 */
export type MetricServerValues = Record<string, string>;

/** One option of a type, by Proxmox's key. */
interface OptionSpec {
  key: string;
  /** Whether the option applies to what the form holds; Proxmox's editor disables it otherwise. */
  applies?: (v: MetricServerValues) => boolean;
  /** What Proxmox reads as unset, for a select or a checkbox: back at it, the option is deleted. */
  unset?: string;
  /** The integer's bounds, for an integer option. */
  range?: [number, number];
  /** Write-only: never read back, sent only when typed, and never cleared. */
  secret?: true;
  /** JSON, which Proxmox stores as base64 and the dialog shows decoded. */
  json?: true;
}

const overHTTP = (v: MetricServerValues) =>
  v["influxdbproto"] === "http" || v["influxdbproto"] === "https";

/**
 * Each type's options beside server and port. The ranges are Proxmox's, but
 * for its editors' floor of 1 on a timeout and Nexara's caps on a timeout and
 * a batch size (internal/api/registry_metric_servers.go).
 */
const OPTIONS: Record<MetricServerType, readonly OptionSpec[]> = {
  influxdb: [
    { key: "disable", unset: "0" },
    { key: "influxdbproto", unset: "udp" },
    { key: "organization", applies: overHTTP },
    { key: "bucket", applies: overHTTP },
    { key: "token", applies: overHTTP, secret: true },
    { key: "api-path-prefix", applies: overHTTP },
    { key: "timeout", applies: overHTTP, range: [1, 86400] },
    {
      key: "verify-certificate",
      applies: (v) => v["influxdbproto"] === "https",
      unset: "1",
    },
    { key: "max-body-size", applies: overHTTP, range: [1, 2 ** 30] },
    { key: "mtu", applies: (v) => !overHTTP(v), range: [512, 65536] },
  ],
  graphite: [
    { key: "disable", unset: "0" },
    { key: "path" },
    { key: "proto", unset: "udp" },
    { key: "mtu", applies: (v) => v["proto"] !== "tcp", range: [512, 65536] },
    { key: "timeout", applies: (v) => v["proto"] === "tcp", range: [1, 86400] },
  ],
  // Proxmox VE 9.0. Its editor starts each from Proxmox's default, which is
  // what an option left unset reads as.
  opentelemetry: [
    { key: "disable", unset: "0" },
    { key: "otel-protocol", unset: "https" },
    { key: "otel-path", unset: "/v1/metrics" },
    { key: "otel-timeout", unset: "5", range: [1, 10] },
    { key: "otel-verify-ssl", unset: "1" },
    { key: "otel-max-body-size", unset: "10000000", range: [1024, Infinity] },
    { key: "otel-compression", unset: "gzip" },
    { key: "otel-headers", secret: true, json: true },
    { key: "otel-resource-attributes", json: true },
  ],
};

/** UTF-8 text as base64, as Proxmox's editor encodes it (Ext.util.Base64). */
function toBase64(text: string): string {
  let binary = "";
  for (const byte of new TextEncoder().encode(text)) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary);
}

/** Base64 of UTF-8 text decoded, or null for anything else. */
function fromBase64(value: string): string | null {
  try {
    const bytes = Uint8Array.from(atob(value), (c) => c.charCodeAt(0));
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return null;
  }
}

/** The options of a type, or none for a type this dialog does not edit. */
function optionsOf(type: string): readonly OptionSpec[] {
  const byType: Partial<Record<string, readonly OptionSpec[]>> = OPTIONS;
  return byType[type] ?? [];
}

const applies = (o: OptionSpec, values: MetricServerValues) =>
  o.applies?.(values) ?? true;

/** Whether the type has the option and it applies to the form as it is. */
export function metricServerOptionShown(
  type: string,
  key: string,
  values: MetricServerValues,
): boolean {
  const spec = optionsOf(type).find((o) => o.key === key);
  return spec !== undefined && applies(spec, values);
}

/** A new server's values: every option unset, enabled. */
export function newMetricServerValues(type: string): MetricServerValues {
  const values: MetricServerValues = {
    server: "",
    port: String(defaultMetricServerPort(type)),
  };
  for (const o of optionsOf(type)) values[o.key] = o.unset ?? "";
  return values;
}

/**
 * A stored server's values. A secret starts blank, since no read returns it:
 * left blank, the stored one stays. A port Proxmox does not store is the
 * type's.
 */
export function metricServerValuesOf(
  config: MetricServerConfig,
): MetricServerValues {
  const otelProtocol = config["otel-protocol"];
  const values: MetricServerValues = {
    server: config.server,
    port: String(
      config.port ||
        defaultMetricServerPort(
          config.type,
          typeof otelProtocol === "string" ? otelProtocol : undefined,
        ),
    ),
  };
  for (const o of optionsOf(config.type)) {
    const stored = o.secret ? undefined : config[o.key];
    const text =
      typeof stored === "string" || typeof stored === "number"
        ? String(stored)
        : (o.unset ?? "");
    // A value that is not base64 of text is shown as stored.
    values[o.key] = o.json && text !== "" ? (fromBase64(text) ?? text) : text;
  }
  return values;
}

/** What the option holds as Proxmox compares it: null for unset. */
function normalised(o: OptionSpec, value: string | undefined): string | null {
  const v = (value ?? "").trim();
  return v === "" || v === o.unset ? null : v;
}

/** Each field's message, by key; an empty object passes. */
export function checkMetricServerValues(
  type: string,
  values: MetricServerValues,
): Record<string, string> {
  const errors: Record<string, string> = {};
  if ((values["server"] ?? "").trim() === "") {
    errors["server"] = i18n.t("clusters:metricServerDialog.enterServer");
  }
  const port = checkInteger(values["port"] ?? "", 1, 65535);
  if (!port.ok) errors["port"] = port.error;
  else if (port.value === null) {
    errors["port"] = i18n.t("clusters:metricServerDialog.enterPort");
  }
  for (const o of optionsOf(type)) {
    if (!applies(o, values)) continue;
    const text = (values[o.key] ?? "").trim();
    if (o.range !== undefined) {
      const checked = checkInteger(text, o.range[0], o.range[1]);
      if (!checked.ok) errors[o.key] = checked.error;
    } else if (o.json && text !== "") {
      // Proxmox's editor takes any JSON; its schema, 1024 characters of base64.
      try {
        JSON.parse(text);
        if (toBase64(text).length > 1024) {
          errors[o.key] = i18n.t("clusters:metricServerDialog.tooLong");
        }
      } catch {
        errors[o.key] = i18n.t("clusters:metricServerDialog.invalidJSON");
      }
    }
  }
  return errors;
}

/** A value as the API takes it: an integer or a 0/1 flag as a number, JSON as base64. */
function wire(o: OptionSpec, value: string): string | number {
  if (o.json) return toBase64(value);
  return o.range !== undefined || o.unset === "0" || o.unset === "1"
    ? Number(value)
    : value;
}

/**
 * The values once the protocol changed: an OpenTelemetry port left at the old
 * protocol's default moves to the new one's, as Proxmox's editor moves it.
 */
export function withOTelProtocol(
  values: MetricServerValues,
  protocol: string,
): MetricServerValues {
  const was = String(
    defaultMetricServerPort("opentelemetry", values["otel-protocol"]),
  );
  return {
    ...values,
    "otel-protocol": protocol,
    port:
      values["port"] === was
        ? String(defaultMetricServerPort("opentelemetry", protocol))
        : (values["port"] ?? ""),
  };
}

/** What a create sends: each option that applies and is set. */
export function metricServerCreateBody(
  id: string,
  type: string,
  values: MetricServerValues,
): Record<string, string | number> {
  const body: Record<string, string | number> = {
    id: id.trim(),
    type,
    server: (values["server"] ?? "").trim(),
    port: Number(values["port"]),
  };
  for (const o of optionsOf(type)) {
    const now = applies(o, values) ? normalised(o, values[o.key]) : null;
    if (now !== null) body[o.key] = wire(o, now);
  }
  return body;
}

/**
 * What an edit sends: server and port always, which Proxmox requires on every
 * update; each option that applies and moved from what the dialog opened with,
 * or `delete` for one back at unset; and a secret only when one is typed.
 */
export function metricServerUpdateBody(
  type: string,
  opened: MetricServerValues,
  values: MetricServerValues,
): Record<string, string | number> {
  const body: Record<string, string | number> = {
    server: (values["server"] ?? "").trim(),
    port: Number(values["port"]),
  };
  const cleared: string[] = [];
  for (const o of optionsOf(type)) {
    if (!applies(o, values)) continue;
    const was = o.secret ? null : normalised(o, opened[o.key]);
    const outcome = settle(was, normalised(o, values[o.key]));
    if (outcome.kind === "set") body[o.key] = wire(o, outcome.value);
    else if (outcome.kind === "clear") cleared.push(o.key);
  }
  if (cleared.length > 0) body["delete"] = cleared.join(",");
  return body;
}
