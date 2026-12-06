// The windows a datastore's charts can look back over. Usage is read from the
// samples Nexara stores; I/O comes from the Proxmox Backup Server's own RRD,
// which keeps different windows. Plain values, kept out of the component
// files so those export components only.

export const USAGE_TIMEFRAMES = ["1h", "6h", "24h", "7d"] as const;
export type UsageTimeframe = (typeof USAGE_TIMEFRAMES)[number];

// PBS's own windows (widget-toolkit form/RRDTypeSelector.js); its RRD also
// keeps a decade, which only its API offers.
export const IO_TIMEFRAMES = [
  { value: "hour", label: "1h" },
  { value: "day", label: "24h" },
  { value: "week", label: "7d" },
  { value: "month", label: "30d" },
  { value: "year", label: "1y" },
] as const;
export type IOTimeframe = (typeof IO_TIMEFRAMES)[number]["value"];

// PBS's own month of usage, from the usage list (DataStoreListSummary.js), is
// one more window of a datastore's Usage chart beside Nexara's samples.
export const PBS_USAGE_MONTH = "pbs-30d";
export type UsageWindow = UsageTimeframe | typeof PBS_USAGE_MONTH;
