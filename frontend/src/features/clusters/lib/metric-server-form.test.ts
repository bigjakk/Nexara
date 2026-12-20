import { describe, expect, it } from "vitest";

import type { MetricServerConfig } from "../api/metric-server-queries";
import {
  checkMetricServerValues,
  metricServerCreateBody,
  metricServerUpdateBody,
  metricServerValuesOf,
  newMetricServerValues,
  withOTelProtocol,
} from "./metric-server-form";

const HTTPS: MetricServerConfig = {
  id: "influx01",
  type: "influxdb",
  server: "192.0.2.10",
  port: 8086,
  influxdbproto: "https",
  organization: "org01",
  bucket: "bucket01",
  "verify-certificate": 0,
};

const GRAPHITE: MetricServerConfig = {
  id: "graphite01",
  type: "graphite",
  server: "192.0.2.11",
  port: 2003,
  disable: 1,
};

describe("metricServerUpdateBody", () => {
  // Proxmox requires server and port on every update; the rest goes out only
  // when it moved, and an option put back to unset is deleted.
  it.each<[string, MetricServerConfig, Record<string, string>, object]>([
    ["nothing changed, the token left blank", HTTPS, {}, {}],
    ["the bucket emptied", HTTPS, { bucket: "" }, { delete: "bucket" }],
    ["a token typed", HTTPS, { token: " t0ken " }, { token: "t0ken" }],
    [
      "the stored token removed",
      HTTPS,
      { "clear-token": "1" },
      { delete: "token" },
    ],
    [
      "back to UDP, which clears the protocol and leaves the HTTPS options",
      HTTPS,
      { influxdbproto: "udp" },
      { delete: "influxdbproto" },
    ],
    [
      "the certificate verified again, Proxmox's default",
      HTTPS,
      { "verify-certificate": "1" },
      { delete: "verify-certificate" },
    ],
    ["re-enabled", GRAPHITE, { disable: "0" }, { delete: "disable" }],
    [
      "over TCP with a timeout",
      GRAPHITE,
      { proto: "tcp", timeout: "3" },
      { proto: "tcp", timeout: 3 },
    ],
  ])("%s", (_, config, change, extra) => {
    const opened = metricServerValuesOf(config);
    const body = metricServerUpdateBody(config.type, opened, {
      ...opened,
      ...change,
    });
    expect(body).toEqual({
      server: config.server,
      port: config.port,
      ...extra,
    });
  });
});

describe("metricServerCreateBody", () => {
  it("sends no option at its default, and the token only over HTTP(S)", () => {
    const values = newMetricServerValues("influxdb");
    const body = (v: Record<string, string>) =>
      metricServerCreateBody(" influx02 ", "influxdb", {
        ...values,
        server: "192.0.2.12",
        ...v,
      });
    expect(body({ token: "t0ken" })).toEqual({
      id: "influx02",
      type: "influxdb",
      server: "192.0.2.12",
      port: 8089,
    });
    expect(
      body({ influxdbproto: "https", token: "t0ken", disable: "1" }),
    ).toEqual({
      id: "influx02",
      type: "influxdb",
      server: "192.0.2.12",
      port: 8089,
      influxdbproto: "https",
      token: "t0ken",
      disable: 1,
    });
  });
});

describe("checkMetricServerValues", () => {
  // Proxmox's MTU is 512 to 65536; an option that does not apply is not checked.
  it.each([
    ["an MTU below Proxmox's floor", { mtu: "100" }, ["mtu"]],
    ["an MTU over TCP, which has none", { proto: "tcp", mtu: "100" }, []],
    ["no server", { server: " " }, ["server"]],
  ])("%s", (_, change, keys) => {
    const values = { ...metricServerValuesOf(GRAPHITE), ...change };
    expect(Object.keys(checkMetricServerValues("graphite", values))).toEqual(
      keys,
    );
  });
});

describe("an OpenTelemetry server's body", () => {
  const b64 = (text: string) => btoa(text);
  const OTEL: MetricServerConfig = {
    id: "otel01",
    type: "opentelemetry",
    server: "192.0.2.10",
    port: 4318,
    "otel-timeout": 3,
    "otel-resource-attributes": b64('{"environment":"test"}'),
  };
  const opened = metricServerValuesOf(OTEL);
  const fresh = {
    ...newMetricServerValues("opentelemetry"),
    server: "192.0.2.10",
  };

  // Proxmox's defaults are what an option left unset reads as, so a create
  // sends none of them; JSON goes out as base64; the headers are write-only.
  it.each<[string, () => Record<string, string | number>, object]>([
    [
      "a create left at the defaults",
      () => metricServerCreateBody("otel01", "opentelemetry", fresh),
      { id: "otel01", type: "opentelemetry", server: "192.0.2.10", port: 4318 },
    ],
    [
      "a create over HTTP, with headers",
      () =>
        metricServerCreateBody("otel01", "opentelemetry", {
          ...withOTelProtocol(fresh, "http"),
          "otel-headers": '{"Authorization":"Bearer t0ken"}',
        }),
      {
        id: "otel01",
        type: "opentelemetry",
        server: "192.0.2.10",
        port: 4317,
        "otel-protocol": "http",
        "otel-headers": b64('{"Authorization":"Bearer t0ken"}'),
      },
    ],
    [
      "an edit leaving the headers blank and the attributes as read",
      () => metricServerUpdateBody("opentelemetry", opened, opened),
      { server: "192.0.2.10", port: 4318 },
    ],
    [
      "an edit removing the headers, the attributes and the timeout",
      () =>
        metricServerUpdateBody("opentelemetry", opened, {
          ...opened,
          "otel-headers": "{}",
          "otel-resource-attributes": "",
          "otel-timeout": "5",
          "otel-verify-ssl": "0",
        }),
      {
        server: "192.0.2.10",
        port: 4318,
        "otel-headers": b64("{}"),
        "otel-verify-ssl": 0,
        delete: "otel-timeout,otel-resource-attributes",
      },
    ],
  ])("%s", (_, body, want) => {
    expect(body()).toEqual(want);
  });

  it.each([
    ["JSON that does not parse", { "otel-headers": "{" }, "Enter valid JSON."],
    [
      "headers over Proxmox's 1024 characters of base64",
      { "otel-headers": JSON.stringify({ a: "x".repeat(800) }) },
      "Too long: Proxmox takes 1024 characters once it is base64.",
    ],
    [
      "a timeout over Proxmox's 10 seconds",
      { "otel-timeout": "11" },
      "Enter a whole number from 1 to 10.",
    ],
  ])("refuses %s", (_, change, message) => {
    expect(
      Object.values(
        checkMetricServerValues("opentelemetry", { ...opened, ...change }),
      ),
    ).toEqual([message]);
  });
});
