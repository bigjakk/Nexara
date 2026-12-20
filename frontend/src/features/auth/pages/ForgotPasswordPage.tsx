import { useState } from "react";
import { Link } from "react-router-dom";
import { useTranslation } from "react-i18next";
import { Loader2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { apiClient, ApiClientError } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { AuthShell } from "../components/AuthShell";

/**
 * Forgot your password? A portal customer asks for a reset link. The server
 * answers the same for every address, so the page does too: it never says
 * whether the address has an account.
 */
export function ForgotPasswordPage() {
  const { t } = useTranslation("portal-setup");
  const [email, setEmail] = useState("");
  const [sending, setSending] = useState(false);
  const [sent, setSent] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submit = (e: React.SyntheticEvent) => {
    e.preventDefault();
    if (email.trim() === "" || sending) return;
    setSending(true);
    setError(null);
    apiClient
      .postPublic(apiPath`/api/v1/auth/password-reset/request`, {
        email: email.trim(),
      })
      .then(() => {
        setSent(true);
      })
      .catch((err: unknown) => {
        setError(
          t(
            err instanceof ApiClientError && err.status === 429
              ? "forgot.tooMany"
              : "forgot.failed",
          ),
        );
      })
      .finally(() => {
        setSending(false);
      });
  };

  if (sent) {
    return (
      <AuthShell title={t("forgot.sentTitle")} description={t("forgot.sent")}>
        <Button asChild className="w-full" variant="outline">
          <Link to="/login">{t("signIn")}</Link>
        </Button>
      </AuthShell>
    );
  }

  return (
    <AuthShell title={t("forgot.title")} description={t("forgot.description")}>
      <form onSubmit={submit} className="space-y-4">
        {error !== null && (
          <div
            role="alert"
            className="rounded-md bg-destructive/10 p-3 text-sm text-red-700 dark:text-red-400"
          >
            {error}
          </div>
        )}
        <div className="space-y-2">
          <Label htmlFor="forgot-email">{t("forgot.email")}</Label>
          <Input
            id="forgot-email"
            type="email"
            autoComplete="username"
            autoFocus
            value={email}
            onChange={(e) => {
              setEmail(e.target.value);
            }}
          />
        </div>
        <Button
          type="submit"
          className="w-full"
          disabled={email.trim() === "" || sending}
        >
          {sending && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
          {t("forgot.submit")}
        </Button>
        <p className="text-center text-sm">
          <Link
            to="/login"
            className="font-medium text-primary underline-offset-4 hover:underline"
          >
            {t("signIn")}
          </Link>
        </p>
      </form>
    </AuthShell>
  );
}
