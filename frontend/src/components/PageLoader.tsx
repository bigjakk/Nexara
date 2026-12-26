import { Loader2 } from "lucide-react";

/** What a page shows while its code is still arriving. */
export function PageLoader() {
  return (
    <div
      role="status"
      className="flex h-full min-h-40 items-center justify-center gap-2 text-sm text-muted-foreground"
    >
      <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" />
      Loading
    </div>
  );
}

/** The whole window's, until it is known what to show in it. */
export function WindowLoader() {
  return (
    <div className="flex h-screen items-center justify-center">
      <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
    </div>
  );
}
