import {
  flagChange,
  textChange,
  type RealmChange,
} from "@/components/realms/realm-forms";
import {
  PVE_FEATURES,
  isPVEVersionKnown,
  releaseMayHave,
} from "@/lib/pve-version";
import type { AccessDomainDetail } from "../api/access-queries";

/**
 * The drafts and changes of Proxmox VE's realm dialogs, under Proxmox's own key
 * names (pve-manager dc/AuthEdit*.js, form/TFASelector.js). A change sends only
 * what moved; an emptied text field or an unticked box is a delete.
 */

/** Whether the cluster's release can have a feature; an unknown release offers all. */
export function realmOffers(release: string, floor: keyof typeof PVE_FEATURES) {
  return (
    !isPVEVersionKnown(release) || releaseMayHave(release, PVE_FEATURES[floor])
  );
}

export function isEmptyRealmChange(change: RealmChange) {
  return Object.keys(change.set).length === 0 && change.clear.length === 0;
}

// ── Two-factor (form/TFASelector.js) ───────────────────────────────────

export interface TfaDraft {
  type: "" | "oath" | "yubico";
  step: string;
  digits: string;
  id: string;
  key: string;
  url: string;
}

export function tfaDraft(opened: AccessDomainDetail | null): TfaDraft {
  const options = opened?.tfa_options;
  const type =
    opened?.tfa === "oath" || opened?.tfa === "yubico" ? opened.tfa : "";
  return {
    type,
    step: options?.step === undefined ? "" : String(options.step),
    digits: options?.digits === undefined ? "" : String(options.digits),
    id: options?.id ?? "",
    key: "",
    url: options?.url ?? "",
  };
}

function wholeIn(text: string, min: number, max: number) {
  const n = Number(text);
  return Number.isInteger(n) && n >= min && n <= max;
}

/**
 * Whether the second factor can be sent: a step of 10 or more, 6 to 8 digits, a
 * Yubico id, and its key — which an edit leaves out only while the stored key
 * stays with the URL it was saved for.
 */
export function tfaIsValid(draft: TfaDraft, opened: AccessDomainDetail | null) {
  const clean = [draft.id, draft.key, draft.url].every((v) => !v.includes(","));
  if (!clean) return false;
  if (draft.type === "oath") {
    return (
      (draft.step.trim() === "" || wholeIn(draft.step, 10, 2147483647)) &&
      (draft.digits.trim() === "" || wholeIn(draft.digits, 6, 8))
    );
  }
  if (draft.type === "yubico") {
    return (
      draft.id.trim() !== "" &&
      (draft.key !== "" || !tfaKeyRequired(draft, opened))
    );
  }
  return true;
}

/** Whether a Yubico setting has to carry its API key: no stored one goes with this URL. */
export function tfaKeyRequired(
  draft: TfaDraft,
  opened: AccessDomainDetail | null,
) {
  const keptKey =
    opened?.tfa === "yubico" &&
    opened.tfa_key_set === true &&
    draft.url.trim() === (opened.tfa_options?.url ?? "");
  return !keptKey;
}

/** The property string of a draft; the key only when typed. */
export function tfaValue(draft: TfaDraft): string {
  if (draft.type === "oath") {
    return [
      "type=oath",
      draft.step.trim() !== "" ? `step=${draft.step.trim()}` : "",
      draft.digits.trim() !== "" ? `digits=${draft.digits.trim()}` : "",
    ]
      .filter(Boolean)
      .join(",");
  }
  if (draft.type === "yubico") {
    return [
      "type=yubico",
      `id=${draft.id.trim()}`,
      draft.key !== "" ? `key=${draft.key}` : "",
      draft.url.trim() !== "" ? `url=${draft.url.trim()}` : "",
    ]
      .filter(Boolean)
      .join(",");
  }
  return "";
}

/** The second factor of an edit: sent whole when anything of it moved, cleared when none is wanted. */
export function tfaChange(
  change: RealmChange,
  opened: AccessDomainDetail,
  draft: TfaDraft,
) {
  const before = tfaDraft(opened);
  if (draft.type === "") {
    if (before.type !== "") change.clear.push("tfa");
    return;
  }
  const moved =
    draft.type !== before.type ||
    (draft.type === "oath" &&
      (draft.step.trim() !== before.step ||
        draft.digits.trim() !== before.digits)) ||
    (draft.type === "yubico" &&
      (draft.id.trim() !== before.id ||
        draft.url.trim() !== before.url ||
        draft.key !== ""));
  if (moved) change.set["tfa"] = tfaValue(draft);
}

// ── pam and pve ────────────────────────────────────────────────────────

export interface SimpleRealmDraft {
  comment: string;
  default: boolean;
  tfa: TfaDraft;
}

export function simpleRealmDraft(opened: AccessDomainDetail): SimpleRealmDraft {
  return {
    comment: opened.comment ?? "",
    default: opened.default === true,
    tfa: tfaDraft(opened),
  };
}

export function simpleRealmChange(
  opened: AccessDomainDetail,
  draft: SimpleRealmDraft,
): RealmChange {
  const change: RealmChange = { set: {}, clear: [] };
  textChange(change, "comment", opened.comment, draft.comment);
  flagChange(change, "default", opened.default, draft.default);
  tfaChange(change, opened, draft.tfa);
  return change;
}
