import type { ReactNode } from "react";
import type { UseQueryResult } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  PinnedRealmRead as SharedPinnedRealmRead,
  RealmDialog,
} from "@/components/realms/RealmShell";

export { RealmDialog };

/** The shared pinned read, naming the realm in PBS's own words. */
export function PinnedRealmRead<T>({
  query,
  onClose,
  children,
}: {
  query: UseQueryResult<T>;
  onClose: () => void;
  children: (opened: T, reload: () => Promise<boolean>) => ReactNode;
}) {
  const { t } = useTranslation("pbs-access");
  return (
    <SharedPinnedRealmRead
      query={query}
      onClose={onClose}
      subject={t("common.realmSubject")}
    >
      {children}
    </SharedPinnedRealmRead>
  );
}
