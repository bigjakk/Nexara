import { epochToDateInput } from "@/lib/format";

/**
 * The datacenter token policy (pve-cluster DataCenterConfig.pm
 * $token_policy_format), as GET …/access/token-policy returns it: every key
 * present, a boolean false and a max-lifetime of 0 for one that is not set.
 */
export interface TokenPolicy {
  "require-expiry": boolean;
  "max-lifetime": number;
  "default-to-max-lifetime": boolean;
  "disallow-expiry-extension": boolean;
  "allow-extension-on-regenerate": boolean;
  "require-privilege-separation": boolean;
}

/** The route's answer: the policy, null when none is set, and Nexara's clock. */
export interface TokenPolicyRead {
  token_policy: TokenPolicy | null;
  /** Seconds since the epoch, by the server's clock. */
  now: number;
}

/**
 * Seconds a prefilled lifetime keeps inside the maximum, for a clock that runs
 * ahead of the cluster's, as onboarding does (bootstrap.go
 * tokenExpirySkewMargin): Proxmox measures the lifetime by its own clock. A
 * prefilled day needs none: its midnight is already inside the maximum.
 */
export const TOKEN_EXPIRY_SKEW_MARGIN = 600;

const DAY = 86_400;

/** What the token dialog asks for under a policy, after TokenEdit.js. */
export interface TokenPolicyRules {
  /** An expiry is required: require-expiry, which max-lifetime implies. */
  expiryRequired: boolean;
  /** Add may leave the expiry empty: Proxmox gives the maximum (default-to-max-lifetime). */
  apiFillsExpiry: boolean;
  /** The maximum lifetime, in seconds. */
  maxLifetime: number | undefined;
  /** The latest expiry the maximum allows from now, in seconds since the epoch. */
  maxExpire: number | undefined;
  /** A lifetime in seconds replaces the day: the maximum is under a day, or holds no midnight. */
  useLifetimeField: boolean;
  /** Add's seconds field starts at the maximum, less TOKEN_EXPIRY_SKEW_MARGIN (or all of a shorter one). */
  defaultLifetime: number | undefined;
  /** Add's day starts at the day of now + the maximum, as TokenEdit.js prefills it; "" for none. */
  defaultDay: string;
  /** Edit: the expiry may not move later or be removed (disallow-expiry-extension, on a token with one). */
  noExtension: boolean;
  /** Edit: Regenerate Secret is offered, and lifts noExtension (allow-extension-on-regenerate). */
  regenerateExtends: boolean;
  /** Privilege separation cannot be turned off: on Add, and on Edit once it is on. */
  privsepLocked: boolean;
}

/**
 * The rules for a token dialog: `stored` is the token an Edit opens on, null
 * for Add, and `now` the server's clock in seconds. Proxmox enforces the policy
 * in any case; these guide the form (TokenEdit.js applyPolicyOnCreate,
 * applyPolicyOnEdit).
 */
export function tokenPolicyRules(
  policy: TokenPolicy | null,
  now: number,
  stored: { expire: number; privsep: boolean } | null,
): TokenPolicyRules {
  const maxLifetime =
    policy !== null && policy["max-lifetime"] > 0
      ? policy["max-lifetime"]
      : undefined;
  const maxExpire = maxLifetime === undefined ? undefined : now + maxLifetime;
  // The date field holds midnights: a maximum under a day, or one that holds
  // no midnight (a one-day maximum on a 25-hour day), takes seconds instead.
  const nextMidnight = new Date(now * 1000);
  nextMidnight.setHours(24, 0, 0, 0);
  const useLifetimeField =
    maxLifetime !== undefined &&
    maxExpire !== undefined &&
    (maxLifetime < DAY || nextMidnight.getTime() / 1000 > maxExpire);
  const flag = (key: Exclude<keyof TokenPolicy, "max-lifetime">): boolean =>
    policy?.[key] ?? false;
  const noExtension =
    stored !== null && stored.expire > 0 && flag("disallow-expiry-extension");
  const requireSeparation = flag("require-privilege-separation");
  return {
    expiryRequired: flag("require-expiry") || maxLifetime !== undefined,
    apiFillsExpiry:
      maxLifetime !== undefined && flag("default-to-max-lifetime"),
    maxLifetime,
    maxExpire,
    useLifetimeField,
    defaultDay:
      maxExpire !== undefined && !useLifetimeField
        ? epochToDateInput(maxExpire)
        : "",
    defaultLifetime:
      maxLifetime === undefined
        ? undefined
        : maxLifetime > TOKEN_EXPIRY_SKEW_MARGIN
          ? maxLifetime - TOKEN_EXPIRY_SKEW_MARGIN
          : maxLifetime,
    noExtension,
    regenerateExtends: noExtension && flag("allow-extension-on-regenerate"),
    privsepLocked: requireSeparation && (stored === null || stored.privsep),
  };
}

/**
 * The latest expiry an Edit may set, in seconds since the epoch, or undefined
 * for none: the maximum when the stored expiry keeps to it (a token older than
 * the policy stays editable), and the stored expiry where it may not move later
 * (TokenEdit.js applyExpiryBounds).
 */
export function latestExpire(
  rules: TokenPolicyRules,
  storedExpire: number,
  regenerating: boolean,
): number | undefined {
  let bound =
    rules.maxExpire !== undefined &&
    (storedExpire <= 0 || storedExpire <= rules.maxExpire)
      ? rules.maxExpire
      : undefined;
  if (
    rules.noExtension &&
    !regenerating &&
    (bound === undefined || storedExpire < bound)
  ) {
    bound = storedExpire;
  }
  return bound;
}

/** Whether an Edit may remove the stored expiry. */
export function mayClearExpire(
  rules: TokenPolicyRules,
  storedExpire: number,
  regenerating: boolean,
): boolean {
  return !(
    storedExpire > 0 &&
    (rules.expiryRequired || (rules.noExtension && !regenerating))
  );
}
