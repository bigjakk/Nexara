import { useState } from "react";
import { useTranslation } from "react-i18next";

import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  usePortalPasswordMethod,
  usePortalPasswordReset,
} from "../api/portal-password";

// The server's own rules: 1-32 of [a-zA-Z0-9._-], not starting with "-";
// a password of 5-1024 characters with no control character.
const USERNAME = /^[a-zA-Z0-9._][a-zA-Z0-9._-]{0,31}$/;
// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u001f\u007f]/;
const validPassword = (p: string) =>
  p.length >= 5 && p.length <= 1024 && !CONTROL.test(p);

/** Settings: reset a user's password on a VM, by the way the machine allows. */
export function ResetPassword({
  machineId,
  state,
  disabled = false,
}: {
  machineId: string;
  /** The machine's live state: a start or stop asks again how a reset would work. */
  state: string;
  /** A restore is running: the server would refuse it. */
  disabled?: boolean;
}) {
  const { t } = useTranslation("portal");
  const method = usePortalPasswordMethod(machineId, state);
  const reset = usePortalPasswordReset(machineId);
  // null until the customer types: the default follows the machine's OS.
  const [typed, setTyped] = useState<string | null>(null);
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");

  if (method.isPending) return <Skeleton className="h-24 w-full" />;
  if (method.data === undefined) {
    return (
      <p role="alert" className="text-sm text-muted-foreground">
        {t("settings.loadFailed")}
      </p>
    );
  }
  const windows = method.data.os === "windows";
  if (method.data.method === "none") {
    const why =
      method.data.reason === "not_running"
        ? t("settings.notRunning")
        : windows
          ? t("settings.noneWindows")
          : t("settings.none");
    return (
      <Panel title={t("settings.title")}>
        <p className="text-sm text-muted-foreground">{why}</p>
      </Panel>
    );
  }
  const username = typed ?? (windows ? "Administrator" : "root");

  const userOk = USERNAME.test(username);
  const passOk = validPassword(password);
  const matches = password === again;
  const ready = userOk && passOk && matches && !reset.isPending && !disabled;

  const submit = () => {
    const sent = { username, password };
    // Never kept: cleared as it goes, whatever the answer.
    setPassword("");
    setAgain("");
    reset.mutate(sent);
  };

  return (
    <Panel
      title={t("settings.title")}
      aside={
        windows ? t("settings.descriptionWindows") : t("settings.description")
      }
    >
      <form
        className="max-w-sm space-y-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) submit();
        }}
      >
        <div className="space-y-1.5">
          <Label htmlFor="portal-pw-user">{t("settings.username")}</Label>
          <Input
            id="portal-pw-user"
            autoComplete="off"
            spellCheck={false}
            value={username}
            onChange={(e) => {
              setTyped(e.target.value);
            }}
          />
          {!userOk && (
            <p className="text-xs text-destructive">
              {t("settings.invalidUsername")}
            </p>
          )}
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="portal-pw-new">{t("settings.password")}</Label>
          <Input
            id="portal-pw-new"
            type="password"
            autoComplete="new-password"
            value={password}
            onChange={(e) => {
              setPassword(e.target.value);
            }}
          />
          {password !== "" && !passOk && (
            <p className="text-xs text-destructive">
              {t("settings.invalidPassword")}
            </p>
          )}
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="portal-pw-again">{t("settings.confirm")}</Label>
          <Input
            id="portal-pw-again"
            type="password"
            autoComplete="new-password"
            value={again}
            onChange={(e) => {
              setAgain(e.target.value);
            }}
          />
          {again !== "" && !matches && (
            <p className="text-xs text-destructive">{t("settings.mismatch")}</p>
          )}
        </div>
        <Button type="submit" disabled={!ready}>
          {t("settings.submit")}
        </Button>
      </form>
    </Panel>
  );
}
