import type { PBSDNSRead } from "../api/system-queries";

/** What the dialog's form changes from the read it opened on: only those keys, an emptied resolver as a clear. */
export function dnsChange(
  was: PBSDNSRead,
  now: { search: string; dns1: string; dns2: string; dns3: string },
) {
  const body: {
    search?: string;
    dns1?: string;
    dns2?: string;
    dns3?: string;
    delete?: string[];
    digest?: string;
  } = {};
  if (was.digest !== "") body.digest = was.digest;
  const clear: string[] = [];
  if (now.search !== (was.config.search ?? "")) body.search = now.search;
  for (const key of ["dns1", "dns2", "dns3"] as const) {
    if (now[key] === (was.config[key] ?? "")) continue;
    if (now[key] === "") clear.push(key);
    else body[key] = now[key];
  }
  if (clear.length > 0) body.delete = clear;
  return body;
}
