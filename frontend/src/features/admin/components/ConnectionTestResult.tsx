import { CheckCircle2, XCircle } from "lucide-react";

/** What a directory's or a sign-in provider's Test answered, under its button. */
export function ConnectionTestResult({
  result,
}: {
  result: { success: boolean; message: string };
}) {
  return (
    <div role="status" className="flex w-full items-start gap-2 text-sm">
      {result.success ? (
        <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-500" />
      ) : (
        <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-destructive" />
      )}
      <span className={result.success ? undefined : "text-destructive"}>
        {result.message}
      </span>
    </div>
  );
}
