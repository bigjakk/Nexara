import { PBSPermissionsPanel } from "./components/PBSPermissionsPanel";

/** PBS's Permissions tab: every ACL entry, with Add and Remove. */
export function PBSPermissionsTab({ pbsId }: { pbsId: string }) {
  return <PBSPermissionsPanel pbsId={pbsId} />;
}
