import { describe, expect, it } from "vitest";

import type { MetricServerConfig } from "../api/metric-server-queries";
import {
  checkMetricServerValues,
  metricServerCreateBody,
  metricServerUpdateBody,
  metricServerValuesOf,
  newMetricServerValues,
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
