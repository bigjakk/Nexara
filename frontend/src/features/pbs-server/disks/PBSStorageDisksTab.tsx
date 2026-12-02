import { useTranslation } from "react-i18next";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { PBSDisksPanel } from "./PBSDisksPanel";

/**
 * PBS's Storage / Disks panel (panel/StorageAndDisks.js): Disks, Directory
 * and ZFS as sub-tabs of the one tab.
 */
export function PBSStorageDisksTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-disks");
  return (
    <Tabs defaultValue="disks">
      <TabsList aria-label={t("sub.label")}>
        <TabsTrigger value="disks">{t("sub.disks")}</TabsTrigger>
      </TabsList>
      <TabsContent value="disks" className="mt-5">
        <PBSDisksPanel pbsId={pbsId} />
      </TabsContent>
    </Tabs>
  );
}
