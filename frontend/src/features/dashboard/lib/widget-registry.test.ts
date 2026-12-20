import { describe, it, expect } from "vitest";
import {
  widgetTemplates,
  widgetAllowed,
  parseWidgetId,
  buildWidgetId,
  getTemplate,
  getWidgetLabel,
  getDefaultWidgetIds,
  getDefaultLayout,
  getAllAvailableWidgets,
  buildDefaultPreset,
  defaultPreset,
  fleetBoardRows,
  fitReportedHeights,
  rowsToFit,
  unpinFittedHeights,
  unplacedDefaultWidgets,
  appendWidgets,
  upgradeSavedPreset,
  type ClusterInfo,
  type DashboardPreset,
} from "./widget-registry";

const testClusters: ClusterInfo[] = [
  { id: "c1", name: "Prod Cluster" },
  { id: "c2", name: "Dev Cluster" },
];

describe("widgetTemplates", () => {
  it("contains at least one template", () => {
    expect(widgetTemplates.length).toBeGreaterThan(0);
  });

  it("contains expected template types", () => {
    const types = widgetTemplates.map((t) => t.type);
    expect(types).toContain("stats-overview");
    expect(types).toContain("cluster-cards");
    expect(types).toContain("cpu-chart");
    expect(types).toContain("memory-chart");
    expect(types).toContain("disk-chart");
    expect(types).toContain("network-chart");
    expect(types).toContain("live-metrics");
    expect(types).toContain("top-consumers");
  });

  it("each template has required fields", () => {
    for (const t of widgetTemplates) {
      expect(typeof t.type).toBe("string");
      expect(t.type.length).toBeGreaterThan(0);
      expect(typeof t.label).toBe("string");
      expect(typeof t.description).toBe("string");
      expect(t.defaultLayout.w).toBeGreaterThan(0);
      expect(t.defaultLayout.h).toBeGreaterThan(0);
      expect(["overview", "metrics", "cluster"]).toContain(t.category);
      expect(typeof t.perCluster).toBe("boolean");
    }
  });

  it("all template types are unique", () => {
    const types = widgetTemplates.map((t) => t.type);
    expect(new Set(types).size).toBe(types.length);
  });

  it("per-cluster templates include chart types and live-metrics", () => {
    const perCluster = widgetTemplates.filter((t) => t.perCluster);
    const types = perCluster.map((t) => t.type);
    expect(types).toContain("cpu-chart");
    expect(types).toContain("memory-chart");
    expect(types).toContain("live-metrics");
  });

  it("global templates include stats-overview and cluster-cards", () => {
    const global = widgetTemplates.filter((t) => !t.perCluster);
    const types = global.map((t) => t.type);
    expect(types).toContain("stats-overview");
    expect(types).toContain("cluster-cards");
  });
});

describe("parseWidgetId", () => {
  it("parses global widget ID", () => {
    expect(parseWidgetId("stats-overview")).toEqual({
      type: "stats-overview",
      clusterId: null,
    });
  });

  it("parses per-cluster widget ID", () => {
    expect(parseWidgetId("cpu-chart:abc123")).toEqual({
      type: "cpu-chart",
      clusterId: "abc123",
    });
  });

  it("handles widget ID with UUID cluster ID", () => {
    const id = "memory-chart:550e8400-e29b-41d4-a716-446655440000";
    const result = parseWidgetId(id);
    expect(result.type).toBe("memory-chart");
    expect(result.clusterId).toBe("550e8400-e29b-41d4-a716-446655440000");
  });
});

describe("buildWidgetId", () => {
  it("builds global widget ID", () => {
    expect(buildWidgetId("stats-overview", null)).toBe("stats-overview");
  });

  it("builds per-cluster widget ID", () => {
    expect(buildWidgetId("cpu-chart", "abc")).toBe("cpu-chart:abc");
  });
});

describe("getTemplate", () => {
  it("returns template for global widget ID", () => {
    const t = getTemplate("stats-overview");
    expect(t).toBeDefined();
    expect(t?.type).toBe("stats-overview");
  });

  it("returns template for per-cluster widget ID", () => {
    const t = getTemplate("cpu-chart:abc");
    expect(t).toBeDefined();
    expect(t?.type).toBe("cpu-chart");
  });

  it("returns undefined for unknown type", () => {
    expect(getTemplate("unknown-widget")).toBeUndefined();
  });
});

describe("getWidgetLabel", () => {
  const names = new Map([
    ["c1", "Prod"],
    ["c2", "Dev"],
  ]);

  it("returns template label for global widget", () => {
    expect(getWidgetLabel("stats-overview", names)).toBe("All clusters");
  });

  it("returns cluster-prefixed label for per-cluster widget", () => {
    expect(getWidgetLabel("cpu-chart:c1", names)).toBe(
      "Prod — CPU usage chart",
    );
  });

  it("falls back to 'Cluster' if cluster name not found", () => {
    expect(getWidgetLabel("cpu-chart:unknown", names)).toBe(
      "Cluster — CPU usage chart",
    );
  });
});

describe("getDefaultWidgetIds", () => {
  it("includes global widgets", () => {
    const ids = getDefaultWidgetIds(testClusters);
    expect(ids).toContain("fleet-board");
    expect(ids).toContain("top-consumers");
    // Fleet stands in for these two; they remain addable, not default.
    expect(ids).not.toContain("stats-overview");
    expect(ids).not.toContain("cluster-cards");
  });

  it("includes per-cluster widgets for each cluster", () => {
    const ids = getDefaultWidgetIds(testClusters);
    expect(ids).toContain("cpu-chart:c1");
    expect(ids).toContain("cpu-chart:c2");
    expect(ids).toContain("memory-chart:c1");
    expect(ids).toContain("memory-chart:c2");
    expect(ids).toContain("live-metrics:c1");
    expect(ids).toContain("live-metrics:c2");
  });

  it("returns only global widgets when no clusters", () => {
    const ids = getDefaultWidgetIds([]);
    expect(ids).toContain("fleet-board");
    expect(ids).toContain("top-consumers");
    expect(ids.some((id) => id.includes(":"))).toBe(false);
  });

  it("all IDs are unique", () => {
    const ids = getDefaultWidgetIds(testClusters);
    expect(new Set(ids).size).toBe(ids.length);
  });
});

describe("getDefaultLayout", () => {
  it("returns a layout item for every widget ID", () => {
    const ids = getDefaultWidgetIds(testClusters);
    const layouts = getDefaultLayout(ids);
    expect(layouts).toHaveLength(ids.length);
  });

  it("each layout item has valid fields", () => {
    const ids = getDefaultWidgetIds(testClusters);
    const layouts = getDefaultLayout(ids);
    for (const item of layouts) {
      expect(typeof item.i).toBe("string");
      expect(typeof item.x).toBe("number");
      expect(typeof item.y).toBe("number");
      expect(item.w).toBeGreaterThan(0);
      expect(item.h).toBeGreaterThan(0);
    }
  });

  it("layout positions are non-negative", () => {
    const ids = getDefaultWidgetIds(testClusters);
    const layouts = getDefaultLayout(ids);
    for (const item of layouts) {
      expect(item.x).toBeGreaterThanOrEqual(0);
      expect(item.y).toBeGreaterThanOrEqual(0);
    }
  });

  it("half-width widgets are placed side-by-side", () => {
    const ids = getDefaultWidgetIds(testClusters);
    const layouts = getDefaultLayout(ids);
    const halfWidth = layouts.filter((l) => l.w <= 6);
    const yValues = halfWidth.map((l) => l.y);
    const rowCounts = new Map<number, number>();
    for (const y of yValues) {
      rowCounts.set(y, (rowCounts.get(y) ?? 0) + 1);
    }
    const hasPairedRow = [...rowCounts.values()].some((count) => count >= 2);
    expect(hasPairedRow).toBe(true);
  });
});

describe("getAllAvailableWidgets", () => {
  it("returns global widgets", () => {
    const available = getAllAvailableWidgets(testClusters);
    const ids = available.map((w) => w.id);
    expect(ids).toContain("stats-overview");
    expect(ids).toContain("cluster-cards");
  });

  it("returns per-cluster widgets for each cluster", () => {
    const available = getAllAvailableWidgets(testClusters);
    const ids = available.map((w) => w.id);
    expect(ids).toContain("cpu-chart:c1");
    expect(ids).toContain("cpu-chart:c2");
  });

  it("labels include cluster name for per-cluster widgets", () => {
    const available = getAllAvailableWidgets(testClusters);
    const cpuC1 = available.find((w) => w.id === "cpu-chart:c1");
    expect(cpuC1?.label).toContain("Prod Cluster");
  });

  it("returns more widgets with more clusters", () => {
    const first = testClusters[0];
    if (!first) throw new Error("test setup error");
    const one = getAllAvailableWidgets([first]);
    const two = getAllAvailableWidgets(testClusters);
    expect(two.length).toBeGreaterThan(one.length);
  });
});

describe("buildDefaultPreset", () => {
  it("has name 'Default'", () => {
    const preset = buildDefaultPreset(testClusters);
    expect(preset.name).toBe("Default");
  });

  it("layouts match widgetIds count", () => {
    const preset = buildDefaultPreset(testClusters);
    expect(preset.layouts).toHaveLength(preset.widgetIds.length);
  });

  it("includes per-cluster widgets", () => {
    const preset = buildDefaultPreset(testClusters);
    expect(preset.widgetIds.some((id) => id.includes("c1"))).toBe(true);
    expect(preset.widgetIds.some((id) => id.includes("c2"))).toBe(true);
  });
});

describe("defaultPreset (static fallback)", () => {
  it("has name 'Default'", () => {
    expect(defaultPreset.name).toBe("Default");
  });

  it("has global widgets only (no clusters)", () => {
    expect(defaultPreset.widgetIds).toContain("fleet-board");
    expect(defaultPreset.widgetIds.every((id) => !id.includes(":"))).toBe(true);
  });
});

describe("widgetAllowed", () => {
  // The UPS widget reads routes that need a global view:ups; offering it
  // without one would add a widget whose every read is refused.
  it("needs a template's global grant, and nothing for the rest", () => {
    const ups = widgetTemplates.find((t) => t.type === "ups-status");
    const stats = widgetTemplates.find((t) => t.type === "stats-overview");
    if (ups === undefined || stats === undefined)
      throw new Error("missing template");
    const grants =
      (...held: string[]) =>
      (action: string, resource: string) =>
        held.includes(`${action}:${resource}`);
    expect(widgetAllowed(ups, grants())).toBe(false);
    expect(widgetAllowed(ups, grants("view:ups"))).toBe(true);
    expect(widgetAllowed(stats, grants())).toBe(true);
  });
});

describe("fleetBoardRows", () => {
  const cluster = (nodeCount: number): ClusterInfo => ({
    id: `c${String(nodeCount)}`,
    name: "cluster",
    nodeCount,
  });

  it.each([
    {
      name: "several clusters start closed: a row each",
      clusters: [cluster(3), cluster(30)],
      want: 4,
    },
    {
      name: "a lone cluster starts open: its node rows too",
      clusters: [cluster(3)],
      want: 6,
    },
  ])("$name", ({ clusters, want }) => {
    expect(fleetBoardRows(clusters)).toBe(want);
  });

  it("sizes the Fleet widget in the default layout", () => {
    const clusters = [cluster(3), cluster(3)];
    const layout = getDefaultLayout(getDefaultWidgetIds(clusters), clusters);
    expect(layout.find((l) => l.i === "fleet-board")?.h).toBe(4);
  });
});

// n rows are 30n px plus the 16 px gaps between them.
describe("rowsToFit", () => {
  it.each([
    { px: 0, want: 1 },
    { px: 76, want: 2 },
    { px: 77, want: 3 },
  ])("$px px takes $want rows", ({ px, want }) => {
    expect(rowsToFit(px)).toBe(want);
  });
});

describe("fitReportedHeights", () => {
  it("fits a widget that reported its height and pins it there, leaving the rest", () => {
    const layouts = [
      { i: "fleet-board", x: 0, y: 0, w: 12, h: 10, minH: 3 },
      { i: "top-consumers", x: 0, y: 10, w: 12, h: 5 },
    ];
    expect(
      fitReportedHeights(layouts, new Map([["fleet-board", 164]])),
    ).toEqual([
      { ...layouts[0], h: 4, minH: 4, maxH: 4, resizeHandles: ["e"] },
      layouts[1],
    ]);
  });

  it("is undone before a layout is saved, back to the template's minimum", () => {
    const heights = new Map([["fleet-board", 164]]);
    const layouts = [{ i: "fleet-board", x: 0, y: 0, w: 12, h: 10, minH: 3 }];
    expect(
      unpinFittedHeights(fitReportedHeights(layouts, heights), heights),
    ).toEqual([{ ...layouts[0], h: 4 }]);
  });
});

// What a saved layout is offered: never what it holds, never twice.
describe("unplacedDefaultWidgets", () => {
  const defaults = ["fleet-board", "cpu-chart:c1", "top-consumers"];
  it.each([
    {
      placed: ["top-consumers"],
      before: [],
      want: ["fleet-board", "cpu-chart:c1"],
    },
    {
      placed: ["top-consumers"],
      before: ["fleet-board"],
      want: ["cpu-chart:c1"],
    },
    { placed: defaults, before: [], want: [] },
  ])("placed $placed, offered before $before", ({ placed, before, want }) => {
    expect(unplacedDefaultWidgets(placed, defaults, before)).toEqual(want);
  });
});

describe("appendWidgets", () => {
  it("adds below the saved layout and leaves what is there alone", () => {
    const saved = {
      name: "Mine",
      widgetIds: ["top-consumers"],
      layouts: [{ i: "top-consumers", x: 6, y: 2, w: 6, h: 3 }],
    };
    const next = appendWidgets(
      saved,
      ["fleet-board", "top-consumers"],
      testClusters,
    );
    expect(next.widgetIds).toEqual(["top-consumers", "fleet-board"]);
    expect(next.layouts[0]).toEqual(saved.layouts[0]);
    expect(next.layouts[1]).toMatchObject({
      i: "fleet-board",
      x: 0,
      y: 5,
      w: 12,
    });
  });
});

// What v1.17.2 saved as dashboard.layout for one cluster, its default kept,
// as that release's buildDefaultPreset built it.
const V1_17_LAYOUT: DashboardPreset = {
  name: "Default",
  widgetIds: [
    "stats-overview",
    "cluster-cards",
    "cpu-chart:c1",
    "memory-chart:c1",
    "disk-chart:c1",
    "network-chart:c1",
    "live-metrics:c1",
    "top-consumers",
  ],
  layouts: [
    { i: "stats-overview", x: 0, y: 0, w: 12, h: 4, minW: 6, minH: 3 },
    { i: "cluster-cards", x: 0, y: 4, w: 12, h: 4, minW: 6, minH: 3 },
    { i: "cpu-chart:c1", x: 0, y: 8, w: 6, h: 8, minW: 4, minH: 6 },
    { i: "memory-chart:c1", x: 6, y: 8, w: 6, h: 8, minW: 4, minH: 6 },
    { i: "disk-chart:c1", x: 0, y: 16, w: 6, h: 8, minW: 4, minH: 6 },
    { i: "network-chart:c1", x: 6, y: 16, w: 6, h: 8, minW: 4, minH: 6 },
    { i: "live-metrics:c1", x: 0, y: 24, w: 12, h: 4, minW: 6, minH: 3 },
    { i: "top-consumers", x: 0, y: 28, w: 12, h: 5, minW: 6, minH: 3 },
  ],
};

describe("upgradeSavedPreset", () => {
  const clustersAt = (h: number, version?: number): DashboardPreset => ({
    ...V1_17_LAYOUT,
    layouts: V1_17_LAYOUT.layouts.map((l) =>
      l.i === "cluster-cards" ? { ...l, h } : l,
    ),
    ...(version === undefined ? {} : { version }),
  });

  it.each([
    { saved: "the v1.17.2 default", preset: V1_17_LAYOUT, rows: 5 },
    { saved: "a v1.17 card resized to 3", preset: clustersAt(3), rows: 3 },
    { saved: "a card at 4 in version 2", preset: clustersAt(4, 2), rows: 4 },
  ])(
    "$saved: the Clusters card gets $rows rows, and nothing else changes",
    ({ preset, rows }) => {
      const upgraded = upgradeSavedPreset(preset);
      expect(upgraded.version).toBe(2);
      expect(upgraded.layouts).toEqual(clustersAt(rows).layouts);
    },
  );

  it("grows a stats card saved before its trend strips", () => {
    const stats = { i: "stats-overview", x: 0, y: 0, w: 12, h: 3, minH: 2 };
    const upgraded = upgradeSavedPreset({ ...V1_17_LAYOUT, layouts: [stats] });
    expect(upgraded.layouts).toEqual([{ ...stats, h: 4, minH: 3 }]);
  });
});
