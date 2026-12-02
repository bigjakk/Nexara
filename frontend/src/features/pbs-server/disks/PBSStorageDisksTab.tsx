import { useTranslation } from "react-i18next";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { PBSDirectoryPanel } from "./PBSDirectoryPanel";
import { PBSDisksPanel } from "./PBSDisksPanel";
import { PBSZFSPanel } from "./PBSZFSPanel";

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
        <TabsTrigger value="directory">{t("sub.directory")}</TabsTrigger>
        <TabsTrigger value="zfs">{t("sub.zfs")}</TabsTrigger>
      </TabsList>
      <TabsContent value="disks" className="mt-5">
        <PBSDisksPanel pbsId={pbsId} />
      </TabsContent>
      <TabsContent value="directory" className="mt-5">
        <PBSDirectoryPanel pbsId={pbsId} />
      </TabsContent>
      <TabsContent value="zfs" className="mt-5">
        <PBSZFSPanel pbsId={pbsId} />
      </TabsContent>
    </Tabs>
  );
}
