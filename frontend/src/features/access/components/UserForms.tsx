import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { DialogFooter } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useCluster } from "@/features/clusters/api/cluster-queries";
import { dateInputToEpoch } from "@/lib/format";
import { isPVEAtLeast, PVE_FEATURES } from "@/lib/pve-version";

import {
  type CreateAccessUserInput,
  useAccessDomains,
  useAccessGroups,
} from "../api/access-queries";

const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50";

/**
 * The groups a Proxmox user is in, any number of the cluster's, as Proxmox's
 * user dialog picks them. A selected group the list does not carry (it has not
 * loaded, or failed) stays on offer, so nothing is dropped unseen.
 */
export function GroupsPicker({
  clusterId,
  value,
  onChange,
}: {
  clusterId: string;
  value: readonly string[];
  onChange: (groups: string[]) => void;
}) {
  const { t } = useTranslation("access");
  const listed = (useAccessGroups(clusterId).data ?? []).map((g) => g.groupid);
  const options = [...new Set([...listed, ...value])].sort();
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-medium">{t("users.groups")}</legend>
      {options.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t("users.noGroups")}</p>
      ) : (
        <div className="max-h-32 space-y-1 overflow-y-auto rounded-md border border-input px-3 py-2">
          {options.map((g) => (
            <label key={g} className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={value.includes(g)}
                onChange={(e) => {
                  onChange(
                    e.target.checked
                      ? [...value, g].sort()
                      : value.filter((v) => v !== g),
                  );
                }}
              />
              <span className="font-mono text-[12.5px]">{g}</span>
            </label>
          ))}
        </div>
      )}
    </fieldset>
  );
}

/**
 * An expiry picked by day, as Proxmox's own field picks it; empty is never,
 * unless `hint` says otherwise.
 */
export function ExpireField({
  id,
  label,
  value,
  onChange,
  max,
  required = false,
  disabled = false,
  hint,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  max?: string | undefined;
  required?: boolean;
  disabled?: boolean;
  hint?: string | undefined;
}) {
  const { t } = useTranslation("access");
  return (
    <div className="space-y-2">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        type="date"
        value={value}
        max={max}
        required={required}
        disabled={disabled}
        onChange={(e) => {
          onChange(e.target.value);
        }}
      />
      {!required && !disabled && (
        <p className="text-xs text-muted-foreground">
          {hint ?? t("users.expireHint")}
        </p>
      )}
    </div>
  );
}

/**
 * The realm a new user is created in: the realm marked default, else pam, as
 * Proxmox's realm field picks one. pam and pve are built in, so they are on
 * offer while the cluster's realm list is not.
 */
function useRealms(clusterId: string): { realms: string[]; initial: string } {
  const domains = useAccessDomains(clusterId).data ?? [];
  const realms =
    domains.length > 0 ? domains.map((d) => d.realm) : ["pam", "pve"];
  const initial =
    domains.find((d) => d.default === true)?.realm ??
    (realms.includes("pam") ? "pam" : (realms[0] ?? "pam"));
  return { realms, initial };
}

/**
 * The fields of Proxmox's Add User dialog (UserEdit.js). The password is
 * offered for the pve realm alone, the one whose passwords Proxmox keeps; from
 * Proxmox VE 8.3 it needs 8 characters. Only what is set is sent: Enabled is
 * Proxmox's default, so it is sent only when unticked.
 */
export function CreateUserForm({
  clusterId,
  pending,
  error,
  onSubmit,
}: {
  clusterId: string;
  pending: boolean;
  error: string;
  onSubmit: (input: CreateAccessUserInput) => void;
}) {
  const { t } = useTranslation("access");
  const { realms, initial } = useRealms(clusterId);
  const release = useCluster(clusterId).data?.pve_version ?? "";
  const minPassword = isPVEAtLeast(release, PVE_FEATURES.USER_PASSWORD_MIN8)
    ? 8
    : 0;

  const [name, setName] = useState("");
  const [chosenRealm, setRealm] = useState<string | null>(null);
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [groups, setGroups] = useState<string[]>([]);
  const [expire, setExpire] = useState("");
  const [enable, setEnable] = useState(true);
  const [firstname, setFirstname] = useState("");
  const [lastname, setLastname] = useState("");
  const [email, setEmail] = useState("");
  const [comment, setComment] = useState("");

  const realm = chosenRealm ?? initial;
  const withPassword = realm === "pve";
  const passwordProblem = !withPassword
    ? ""
    : password !== confirm
      ? t("users.passwordMismatch")
      : password !== "" && password.length < minPassword
        ? t("users.passwordTooShort", { min: minPassword })
        : "";

  const handleSubmit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    if (name.trim() === "" || passwordProblem !== "") return;
    const expireAt = dateInputToEpoch(expire);
    onSubmit({
      userid: `${name.trim()}@${realm}`,
      ...(withPassword && password ? { password } : {}),
      ...(groups.length > 0 ? { groups: groups.join(",") } : {}),
      ...(expireAt > 0 ? { expire: expireAt } : {}),
      ...(!enable ? { enable: false } : {}),
      ...(firstname ? { firstname } : {}),
      ...(lastname ? { lastname } : {}),
      ...(email ? { email } : {}),
      ...(comment ? { comment } : {}),
    });
  };

  return (
    <form onSubmit={handleSubmit} className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-2">
          <Label htmlFor="access-username">{t("users.userName")}</Label>
          <Input
            id="access-username"
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
            placeholder="automation"
            required
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="access-realm">{t("users.realm")}</Label>
          <select
            id="access-realm"
            className={selectClass}
            value={realm}
            onChange={(e) => {
              setRealm(e.target.value);
            }}
          >
            {realms.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        </div>
      </div>
      {withPassword && (
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-2">
            <Label htmlFor="access-password">{t("users.password")}</Label>
            <Input
              id="access-password"
              type="password"
              value={password}
              onChange={(e) => {
                setPassword(e.target.value);
              }}
              autoComplete="new-password"
            />
          </div>
          <div className="space-y-2">
            <Label htmlFor="access-password-confirm">
              {t("users.confirmPassword")}
            </Label>
            <Input
              id="access-password-confirm"
              type="password"
              value={confirm}
              onChange={(e) => {
                setConfirm(e.target.value);
              }}
              autoComplete="new-password"
            />
          </div>
          <p className="text-xs text-muted-foreground sm:col-span-2">
            {passwordProblem || t("users.passwordHint")}
          </p>
        </div>
      )}
      <GroupsPicker clusterId={clusterId} value={groups} onChange={setGroups} />
      <ExpireField
        id="access-expire"
        label={t("users.expire")}
        value={expire}
        onChange={setExpire}
      />
      <label className="flex items-center gap-2 text-sm">
        <input
          type="checkbox"
          checked={enable}
          onChange={(e) => {
            setEnable(e.target.checked);
          }}
        />
        {t("users.accountEnabled")}
      </label>
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="space-y-2">
          <Label htmlFor="access-firstname">{t("users.firstName")}</Label>
          <Input
            id="access-firstname"
            value={firstname}
            onChange={(e) => {
              setFirstname(e.target.value);
            }}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="access-lastname">{t("users.lastName")}</Label>
          <Input
            id="access-lastname"
            value={lastname}
            onChange={(e) => {
              setLastname(e.target.value);
            }}
          />
        </div>
      </div>
      <div className="space-y-2">
        <Label htmlFor="access-email">{t("users.email")}</Label>
        <Input
          id="access-email"
          type="email"
          value={email}
          onChange={(e) => {
            setEmail(e.target.value);
          }}
        />
      </div>
      <div className="space-y-2">
        <Label htmlFor="access-comment">{t("users.comment")}</Label>
        <Input
          id="access-comment"
          value={comment}
          onChange={(e) => {
            setComment(e.target.value);
          }}
        />
      </div>
      {error && <p className="text-sm text-destructive">{error}</p>}
      <DialogFooter>
        <Button
          type="submit"
          disabled={name.trim() === "" || passwordProblem !== "" || pending}
        >
          {pending ? t("common:creating") : t("common:create")}
        </Button>
      </DialogFooter>
    </form>
  );
}
