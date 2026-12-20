import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { AuthShell } from "../components/AuthShell";

type Phase =
  | { name: "checking" }
  | { name: "form"; email: string }
  | { name: "expired" }
  | { name: "unreachable" }
  | { name: "done" };

const encoder = new TextEncoder();

/** The first rule of the server's password policy that `password` breaks, as a message key. */
function passwordProblem(password: string): string | null {
  const bytes = encoder.encode(password).length;
  if (bytes < 8) return "tooShort";
  if (bytes > 72) return "tooLong";
  if (!/[A-Z]/.test(password)) return "needUpper";
  if (!/[a-z]/.test(password)) return "needLower";
  if (!/[0-9]/.test(password)) return "needDigit";
  if (!/[^A-Za-z0-9]/.test(password)) return "needSymbol";
  return null;
}

/**
 * The link an invite email carries, `/setup#token=...`, or a password-reset
 * email, `/reset#token=...`. The token is a secret,
 * so it lives only in this component's memory: it is read from the fragment
 * (which no request carries), taken off the router's location and the address
 * bar at once, and sent in a request body. It never enters a query string, the
 * query cache or a toast.
 */
function tokenIn(hash: string): string | null {
  const token = new URLSearchParams(hash.slice(1)).get("token");
  return token !== null && token !== "" ? token : null;
}

/** The two links' routes: an invite's sets a first password, a reset's a new one. */
const ROUTES = {
  setup: {
    check: apiPath`/api/v1/auth/password-setup/check`,
    set: apiPath`/api/v1/auth/password-setup`,
  },
  reset: {
    check: apiPath`/api/v1/auth/password-reset/check`,
    set: apiPath`/api/v1/auth/password-reset`,
  },
};

export function SetupPasswordPage({
  kind = "setup",
}: {
  kind?: "setup" | "reset";
}) {
  const { t } = useTranslation("portal-setup");
  // The few texts a reset says otherwise.
  const say = (key: "title" | "description" | "submit" | "expired" | "done") =>
    kind === "reset" ? `reset.${key}` : key;
  const location = useLocation();
  const navigate = useNavigate();
  // A ref, not state: it survives the effect running twice in development, and
  // a render never reads it.
  const token = useRef<string | null>(null);
  const read = useRef(false);
  const [phase, setPhase] = useState<Phase>({ name: "checking" });
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Bumped by Retry to ask again with the token already held.
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!read.current) {
      read.current = true;
      token.current = tokenIn(location.hash);
      // Off the router's location too, which useLocation() would hand on.
      void navigate({ search: location.search }, { replace: true });
    }
    if (token.current === null) {
      setPhase({ name: "expired" });
      return;
    }
    let cancelled = false;
    apiClient
      .postPublic<{ email: string }>(ROUTES[kind].check, {
        token: token.current,
      })
      .then((r) => {
        if (!cancelled) setPhase({ name: "form", email: r.email });
      })
      .catch((err: unknown) => {
        // Only the server's 410 says the link is spent; a busy server or a
        // dropped connection says nothing about it.
        if (cancelled) return;
        const spent = err instanceof ApiClientError && err.status === 410;
        setPhase(spent ? { name: "expired" } : { name: "unreachable" });
      });
    return () => {
      cancelled = true;
    };
    // Reads the address once, on mount; only Retry runs it again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [attempt]);

  const problem = passwordProblem(password);
  const mismatch = confirm !== "" && confirm !== password;
  const canSubmit =
    password !== "" && problem === null && confirm === password && !submitting;

  const submit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    if (!canSubmit || token.current === null) return;
    setSubmitting(true);
    setError(null);
    apiClient
      .postPublic(ROUTES[kind].set, {
        token: token.current,
        password,
      })
      .then(() => {
        token.current = null;
        setPassword("");
        setConfirm("");
        setPhase({ name: "done" });
      })
      .catch((err: unknown) => {
        if (err instanceof ApiClientError && err.status === 410) {
          setPhase({ name: "expired" });
        } else if (err instanceof ApiClientError && err.status === 422) {
          setError(err.body.message);
        } else {
          setError(t("failed"));
        }
      })
      .finally(() => {
        setSubmitting(false);
      });
  };

  if (phase.name === "checking") {
    return (
      <div className="flex h-screen items-center justify-center">
        <Loader2
          aria-label={t("checking")}
          className="h-8 w-8 animate-spin text-muted-foreground"
        />
      </div>
    );
  }

  if (phase.name === "unreachable") {
    return (
      <AuthShell title={t("unreachable")}>
        <Button
          className="w-full"
          onClick={() => {
            setPhase({ name: "checking" });
            setAttempt((n) => n + 1);
          }}
        >
          {t("retry")}
        </Button>
      </AuthShell>
    );
  }

  if (phase.name === "expired") {
    return (
      <AuthShell title={t("expiredTitle")} description={t(say("expired"))}>
        <Button asChild className="w-full" variant="outline">
          <Link to="/login">{t("signIn")}</Link>
        </Button>
      </AuthShell>
    );
  }

  if (phase.name === "done") {
    return (
      <AuthShell title={t("doneTitle")} description={t(say("done"))}>
        <Button asChild className="w-full">
          <Link to="/login">{t("signIn")}</Link>
        </Button>
      </AuthShell>
    );
  }

  return (
    <AuthShell
      title={t(say("title"))}
      description={t(say("description"), { email: phase.email })}
    >
      <form onSubmit={submit} className="space-y-4">
        {/* Lets a password manager file the new password under the address. */}
        <input
          type="text"
          name="username"
          autoComplete="username"
          readOnly
          tabIndex={-1}
          aria-hidden="true"
          value={phase.email}
          className="sr-only"
        />
        {error !== null && (
          <div
            role="alert"
            className="rounded-md bg-destructive/10 p-3 text-sm text-red-700 dark:text-red-400"
          >
            {error}
          </div>
        )}
        <div className="space-y-2">
          <Label htmlFor="setup-password">{t("password")}</Label>
          <Input
            id="setup-password"
            type="password"
            autoComplete="new-password"
            autoFocus
            value={password}
            onChange={(e) => {
              setPassword(e.target.value);
            }}
          />
          <p
            className={
              password !== "" && problem !== null
                ? "text-sm text-destructive"
                : "text-sm text-muted-foreground"
            }
          >
            {password !== "" && problem !== null ? t(problem) : t("rules")}
          </p>
        </div>
        <div className="space-y-2">
          <Label htmlFor="setup-confirm">{t("confirm")}</Label>
          <Input
            id="setup-confirm"
            type="password"
            autoComplete="new-password"
            value={confirm}
            onChange={(e) => {
              setConfirm(e.target.value);
            }}
          />
          {mismatch && (
            <p className="text-sm text-destructive">{t("mismatch")}</p>
          )}
        </div>
        <Button type="submit" className="w-full" disabled={!canSubmit}>
          {submitting && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          {t(say("submit"))}
        </Button>
      </form>
    </AuthShell>
  );
}
