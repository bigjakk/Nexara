import { describe, expect, it } from "vitest";
import {
  checkEndpointValues,
  endpointCreateBody,
  endpointUpdateBody,
  endpointValuesOf,
  secretNeeded,
  type EndpointRead,
  type EndpointType,
} from "./endpoint-form";

// Each read is as Proxmox answers it: no secret, a webhook's secrets by name,
// header values and body in base64 ("X-Token: abc" and "{}").
const READS: Record<EndpointType, EndpointRead> = {
  sendmail: { mailto: ["a@example.com"], comment: "mail" },
  smtp: {
    server: "192.0.2.25",
    mode: "starttls",
    username: "alice",
    "from-address": "nexara@example.com",
    "mailto-user": ["alice@pve"],
  },
  gotify: { server: "http://192.0.2.30", comment: "push" },
  webhook: {
    url: "https://example.com/hook",
    method: "post",
    header: ["name=X-Token,value=YWJj"],
    body: "e30=",
    secret: ["name=key"],
  },
};

const TYPES = Object.keys(READS) as EndpointType[];

describe("endpointUpdateBody", () => {
  it.each(TYPES)("%s: an unchanged edit sends nothing", (type) => {
    const opened = endpointValuesOf(READS[type]);
    expect(endpointUpdateBody(type, opened, { ...opened }, "d1")).toEqual({});
  });

  it.each(TYPES)("%s: a cleared comment is delete=comment", (type) => {
    const opened = endpointValuesOf({ ...READS[type], comment: "old" });
    expect(
      endpointUpdateBody(type, opened, { ...opened, comment: "" }, "d1"),
    ).toEqual({ delete: ["comment"], digest: "d1" });
  });

  it("smtp: an untouched password is not sent, a typed one is", () => {
    const opened = endpointValuesOf(READS.smtp);
    const body = (password: string) =>
      endpointUpdateBody(
        "smtp",
        opened,
        { ...opened, comment: "x", password },
        "d1",
      );
    expect(body("")).not.toHaveProperty("password");
    expect(body("hunter2")).toHaveProperty("password", "hunter2");
  });

  it("smtp: Authenticate off deletes username and password, as Proxmox's editor does", () => {
    const opened = endpointValuesOf(READS.smtp);
    expect(
      endpointUpdateBody("smtp", opened, { ...opened, authenticate: false }, "d"),
    ).toEqual({ delete: ["username", "password"], digest: "d" });
  });

  it("webhook: a changed header goes out as base64 and the body too", () => {
    const opened = endpointValuesOf(READS.webhook);
    const body = endpointUpdateBody(
      "webhook",
      opened,
      {
        ...opened,
        headers: [{ name: "X-Token", value: "é" }],
        body: "hi",
      },
      "d",
    );
    expect(body["header"]).toEqual(["name=X-Token,value=w6k="]);
    expect(body["body"]).toBe("aGk=");
  });

  it("webhook: a stored secret is kept by name, a typed one sent with its value", () => {
    const opened = endpointValuesOf(READS.webhook);
    const body = endpointUpdateBody(
      "webhook",
      opened,
      {
        ...opened,
        secrets: [{ name: "key", value: "s3", stored: true }],
      },
      "d",
    );
    expect(body["secret"]).toEqual(["name=key,value=czM="]);
    const kept = endpointUpdateBody(
      "webhook",
      opened,
      {
        ...opened,
        secrets: [
          { name: "key", value: "", stored: true },
          { name: "new", value: "", stored: false },
        ],
      },
      "d",
    );
    expect(kept["secret"]).toEqual(["name=key", "name=new"]);
  });
});

describe("secretNeeded (the server's refusal to keep a secret across a moved address)", () => {
  const rows: [string, EndpointType, Record<string, unknown>, string | null][] = [
    ["gotify server moved", "gotify", { server: "http://192.0.2.31" }, "token"],
    ["gotify token typed", "gotify", { server: "http://192.0.2.31", token: "t" }, null],
    ["smtp port moved", "smtp", { port: "2525" }, "password"],
    ["smtp port made explicit, same address", "smtp", { port: "587" }, null],
    ["smtp moved, authentication off", "smtp", { server: "x", authenticate: false }, null],
    ["webhook URL moved, secret kept", "webhook", { url: "https://example.com/other" }, "secrets"],
    [
      "webhook URL moved, secret typed again",
      "webhook",
      {
        url: "https://example.com/other",
        secrets: [{ name: "key", value: "s", stored: true }],
      },
      null,
    ],
    ["webhook comment only", "webhook", { comment: "c" }, null],
  ];
  it.each(rows)("%s", (_label, type, change, expected) => {
    const opened = endpointValuesOf(READS[type]);
    expect(secretNeeded(type, opened, { ...opened, ...change })).toBe(expected);
  });
});

describe("create", () => {
  it("sends only the keys that are set, with base64 values", () => {
    const opened = endpointValuesOf({});
    const values = {
      ...opened,
      url: "https://example.com/hook",
      headers: [{ name: "A", value: "b" }],
      secrets: [{ name: "k", value: "v", stored: false }],
    };
    expect(checkEndpointValues("webhook", true, "hook01", values)).toEqual({});
    expect(endpointCreateBody("webhook", "hook01", values)).toEqual({
      name: "hook01",
      url: "https://example.com/hook",
      method: "post",
      header: ["name=A,value=Yg=="],
      secret: ["name=k,value=dg=="],
    });
  });

  // Proxmox templates put spaces in a URL; an unchanged stored URL is never re-checked.
  it.each([
    ["https://example.com/{{ secrets.channel }}/{{ url-encode fields.hello }}", undefined, {}],
    ["https://192.0.2.5:8443/hook", undefined, {}],
    ["ftp://example.com/x", undefined, { url: true }],
    ["https://exa mple.com/x", undefined, { url: true }],
    ["not a url", "not a url", {}],
  ])("webhook URL %s", (url, openedUrl, expected) => {
    const values = { ...endpointValuesOf({}), url };
    expect(checkEndpointValues("webhook", false, "", values, openedUrl)).toEqual(expected);
  });

  // The API refuses these characters in a header or secret name, and so does the dialog.
  it.each([
    ["X-Token", {}],
    ["a,b", { pairs: true }],
    ["a=b", { pairs: true }],
    ['a"b', { pairs: true }],
  ])("webhook header name %s", (name, expected) => {
    const values = {
      ...endpointValuesOf({}),
      url: "https://example.com/hook",
      headers: [{ name, value: "v" }],
    };
    expect(checkEndpointValues("webhook", false, "", values)).toEqual(expected);
  });

  it("sendmail needs a recipient", () => {
    const values = endpointValuesOf({});
    expect(checkEndpointValues("sendmail", true, "mail01", values)).toEqual({
      recipients: true,
    });
  });
});
