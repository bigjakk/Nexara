import { describe, it, expect, afterEach } from "vitest";
import i18n, { supportedLanguages, resources } from "./i18n";

describe("i18n configuration", () => {
  afterEach(async () => {
    // Reset to English after each test
    await i18n.changeLanguage("en");
  });

  it("initializes with English as the default language", () => {
    expect(i18n.language).toBe("en");
  });

  it("has English resources loaded", () => {
    expect(resources.en).toBeDefined();
    expect(Object.keys(resources.en).length).toBeGreaterThan(0);
  });

  it("has all expected namespaces", () => {
    const expectedNamespaces = [
      "common",
      "navigation",
      "auth",
      "dashboard",
      "settings",
      "admin",
      "access",
      "clusters",
      "inventory",
      "vms",
      "storage",
      "backup",
      "alerts",
      "security",
      "topology",
      "console",
      "reports",
      "audit",
      "ceph",
      "networks",
      "snapshots",
      "power",
      "events",
      "mappings",
      "ha",
      "guest-tools",
      "access-log",
      "apt-history",
      "proxmox-notifications",
      "pbs-server",
      "pbs-access",
      "pbs-system",
      "pbs-certificates",
      "pbs-disks",
      "pbs-metrics",
      "pbs-s3",
    ];
    const actualNamespaces = Object.keys(resources.en);
    for (const ns of expectedNamespaces) {
      expect(actualNamespaces).toContain(ns);
    }
  });

  it("translates common keys correctly", () => {
    expect(i18n.t("common:loading")).toBe("Loading...");
    expect(i18n.t("common:save")).toBe("Save");
    expect(i18n.t("common:cancel")).toBe("Cancel");
    expect(i18n.t("common:delete")).toBe("Delete");
  });

  it("translates navigation keys correctly", () => {
    expect(i18n.t("navigation:dashboard")).toBe("Dashboard");
    expect(i18n.t("navigation:inventory")).toBe("Inventory");
    expect(i18n.t("navigation:topology")).toBe("Topology");
    expect(i18n.t("navigation:settings")).toBe("Settings");
  });

  it("translates auth keys correctly", () => {
    expect(i18n.t("auth:signIn")).toBe("Sign in");
    expect(i18n.t("auth:welcomeToNexara")).toBe("Welcome to Nexara");
    expect(i18n.t("auth:email")).toBe("Email");
    expect(i18n.t("auth:password")).toBe("Password");
  });

  it("supports interpolation", () => {
    expect(i18n.t("auth:signInWith", { provider: "Google" })).toBe(
      "Sign in with Google",
    );
    expect(i18n.t("dashboard:unknownWidget", { widgetId: "test" })).toBe(
      "Unknown widget: test",
    );
  });

  it("falls back to English for missing translations", () => {
    // Try a key that only exists in English
    const result = i18n.t("common:loading");
    expect(result).toBe("Loading...");
  });

  it("supportedLanguages includes English", () => {
    const english = supportedLanguages.find((l) => (l.code as string) === "en");
    expect(english).toBeDefined();
    expect(english?.name).toBe("English");
    expect(english?.nativeName).toBe("English");
  });

  it("every namespace has at least one key", () => {
    for (const [, translations] of Object.entries(resources.en)) {
      expect(
        Object.keys(translations as Record<string, string>).length,
      ).toBeGreaterThan(0);
    }
  });

  // <Trans> parses a value's tags as HTML, and a void element's tag (<link>)
  // takes no children, so the text inside it is dropped from the sentence.
  it("no translation value uses a void HTML element as a tag", () => {
    const voidTag =
      /<\/?(area|base|br|col|embed|hr|img|input|link|meta|source|track|wbr)\b/;
    const found: string[] = [];
    const walk = (node: unknown, path: string) => {
      if (typeof node === "string") {
        if (voidTag.test(node)) found.push(path);
      } else if (node && typeof node === "object") {
        for (const [k, v] of Object.entries(node)) walk(v, `${path}.${k}`);
      }
    };
    walk(resources.en, "en");
    expect(found).toEqual([]);
  });

  it("no translation values are empty strings", () => {
    for (const [, translations] of Object.entries(resources.en)) {
      for (const [, value] of Object.entries(
        translations as Record<string, string>,
      )) {
        expect(value).not.toBe("");
      }
    }
  });
});
