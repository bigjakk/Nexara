/**
 * A container's runtime environment, as pve-container keeps it: `env`, a
 * NUL-separated list of NAME=value (src/PVE/LXC/Config.pm), written as one
 * lxc.environment.runtime line each. Read and built as Proxmox's editor does
 * (www/manager6/lxc/EnvEdit.js), with pve-container's own checks.
 */
export interface EnvVariable {
  name: string;
  value: string;
}

/**
 * What Nexara's config read answers in place of the environment for a caller
 * who may not read it (maskedConfigValue, internal/api/handlers/containers.go).
 * No environment reads so: each of its entries holds a "=".
 */
const MASKED_ENV = "**********";

/** Whether `env` is the mask, not an environment. */
export function isMaskedEnv(env: string): boolean {
  return env === MASKED_ENV;
}

/**
 * The variables of a stored env. EnvEdit.js splits it on runs of NULs, and each
 * entry at "=": here at the first one, so a value keeps an "=" of its own
 * (EnvEdit.js's split('=') drops what follows a second one).
 */
export function parseEnv(env: string): EnvVariable[] {
  return env
    .split(/\0+/)
    .filter((entry) => entry !== "")
    .map((entry) => {
      const at = entry.indexOf("=");
      return at < 0
        ? { name: entry, value: "" }
        : { name: entry.slice(0, at), value: entry.slice(at + 1) };
    });
}

/**
 * The env a Save sends, as EnvEdit.js's onGetValues: each variable that has a
 * name, NUL-joined; "" when none has one, which the Save sends as delete=env.
 */
export function buildEnv(vars: readonly EnvVariable[]): string {
  return vars
    .filter((v) => v.name !== "")
    .map((v) => `${v.name}=${v.value}`)
    .join("\0");
}

/** Whether two lists hold the same variables, in the same order. */
export function sameVariables(
  a: readonly EnvVariable[],
  b: readonly EnvVariable[],
): boolean {
  return (
    a.length === b.length &&
    a.every((v, i) => {
      const w = b[i];
      return w !== undefined && v.name === w.name && v.value === w.value;
    })
  );
}

/**
 * Why Proxmox would refuse these variables, or null. A value needs a name
 * (EnvEdit.js: a name may be blank only with its value). Then env's pattern
 * (src/PVE/LXC/Config.pm): a name is word characters, as Perl's Unicode \w
 * reads them, and a value holds no control character but a tab.
 */
export type EnvProblem = "nameMissing" | "name" | "value";

// Perl's \w on a decoded string: \p{Alnum}, \pM, \p{Pc} and \p{Join_Control}.
const ENV_NAME_RE = /^[\p{Alphabetic}\p{M}\p{Nd}\p{Pc}\p{Join_Control}]+$/u;

function hasRefusedControl(value: string): boolean {
  // An empty value needs pve-container 6.0.17 and a tab 6.0.18, both before 9.1.
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code <= 0x08 || (code >= 0x0a && code <= 0x1f) || code === 0x7f) {
      return true;
    }
  }
  return false;
}

export function envProblem(vars: readonly EnvVariable[]): EnvProblem | null {
  for (const { name, value } of vars) {
    if (name === "") {
      if (value !== "") return "nameMissing";
      continue;
    }
    if (!ENV_NAME_RE.test(name)) return "name";
    if (hasRefusedControl(value)) return "value";
  }
  return null;
}
