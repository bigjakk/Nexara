import type { ReactNode } from "react";
import type { UseQueryResult } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Skeleton } from "@/components/ui/skeleton";
import { usePinnedRead } from "@/hooks/usePinnedRead";

export const selectClass =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50";

/** A realm dialog's window: title, and the form its caller draws inside. */
export function RealmDialog({
  title,
  wide,
  onClose,
  children,
}: {
  title: string;
  wide?: boolean;
  onClose: () => void;
  children: ReactNode;
}) {
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className={wide === true ? "max-w-3xl" : "max-w-2xl"}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription className="sr-only">{title}</DialogDescription>
        </DialogHeader>
        {children}
      </DialogContent>
    </Dialog>
  );
}

/**
 * The read an edit form is drawn from, pinned as PBS's editor loads its record
 * once (usePinnedRead): the form is keyed on the generation, so a reload after a
 * stale save starts it over from the new read.
 */
export function PinnedRealmRead<T>({
  query,
  onClose,
  subject,
  children,
}: {
  query: UseQueryResult<T>;
  onClose: () => void;
  /** Completes "Could not load ..." when the read fails: "the realm". */
  subject: string;
  children: (opened: T, reload: () => Promise<boolean>) => ReactNode;
}) {
  const { t } = useTranslation();
  const { opened, generation, reload } = usePinnedRead(query);
  if (opened === null) {
    // Loading, failed (with Retry), or a paused read: never an endless skeleton.
    // With a read from the cache, the editor waits for the one it pins, and a
    // pause of that read is said as a first read's would be.
    return (
      <>
        {query.isSuccess && !query.isPaused ? (
          <Skeleton className="h-48" />
        ) : (
          <QueryStateNotice
            query={query.isSuccess ? { ...query, isSuccess: false } : query}
            subject={subject}
            empty={null}
            skeletonClassName="h-48"
          />
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
        </DialogFooter>
      </>
    );
  }
  return <div key={generation}>{children(opened, reload)}</div>;
}
