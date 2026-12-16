import { classifyOS } from "@/lib/os-classify";

const FAMILY_KEYS: Record<string, "linux" | "windows" | "solaris"> = {
  linux: "linux",
  windows: "windows",
  solaris: "solaris",
};

/** The key under `os.` for Proxmox's ostype code (l26, win11, w2k19…), or "". */
export function osKey(code: string | undefined): string {
  if (code === undefined || code === "") return "";
  // Proxmox's own codes the classifier does not know.
  if (/^(l24|l26)$/.test(code)) return "linux";
  if (/^(win|w2k|wxp|w2k)/.test(code)) return "windows";
  return FAMILY_KEYS[classifyOS(code)] ?? "";
}
