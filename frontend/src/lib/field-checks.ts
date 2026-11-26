/**
 * A field's check: its trimmed value, or the message to show under it. An
 * empty field passes (it means unset) except where its dialog needs a value.
 */
export type Checked<T> = { ok: true; value: T } | { ok: false; error: string };

/**
 * An integer setting, then its range. The pattern is is_integer's
 * (src/PVE/JSONSchema.pm: m/^[+-]?\d+\z/) with ASCII digits only: the value
 * goes out as a JSON number, so a digit the browser cannot read as one is no
 * use however Proxmox would count it, and that is the one place this is
 * narrower than Proxmox. The bounds are $confdesc's (PVE/NodeConfig.pm):
 * startall-onboot-delay 0-300, ballooning-target 0-100, both inclusive. A
 * max of Infinity is no upper bound.
 */
export function checkInteger(
  text: string,
  min: number,
  max: number,
): Checked<number | null> {
  const trimmed = text.trim();
  if (trimmed === "") return { ok: true, value: null };
  const value = Number(trimmed);
  if (!/^[+-]?[0-9]+$/.test(trimmed) || value < min || value > max) {
    return {
      ok: false,
      error:
        max === Infinity
          ? `Enter a whole number, ${String(min)} or more.`
          : `Enter a whole number from ${String(min)} to ${String(max)}.`,
    };
  }
  // -0 is a number, and prints as "0"; keep one zero.
  return { ok: true, value: value === 0 ? 0 : value };
}

/**
 * pve_verify_mac_addr (src/PVE/JSONSchema.pm): m/^[a-f0-9][02468ace](?::[a-f0-9]{2}){5}\z/i.
 * Colons only, and unicast only: the I/G bit of the first byte is not set,
 * which is the second digit being even.
 */
const MAC_ADDRESS = /^[a-f0-9][02468ace](?::[a-f0-9]{2}){5}$/i;

export function checkMacAddress(text: string): Checked<string> {
  const value = text.trim();
  if (value !== "" && !MAC_ADDRESS.test(value)) {
    return {
      ok: false,
      error:
        "Enter a unicast MAC address in the form XX:XX:XX:XX:XX:XX, with an even first byte.",
    };
  }
  return { ok: true, value };
}
