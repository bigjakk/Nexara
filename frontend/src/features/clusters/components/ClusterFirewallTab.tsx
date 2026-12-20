import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Tabs, TabsContent } from "@/components/ui/tabs";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Panel } from "@/components/page/Panel";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { usePermissions } from "@/hooks/usePermissions";
import { FirewallStatusStrip } from "@/features/networks/components/FirewallStatusStrip";
import { FirewallRulesTable } from "@/features/networks/components/FirewallRulesTable";
import { FirewallRulesGrid } from "@/features/networks/components/FirewallRulesGrid";
import { FirewallOptionsCard } from "@/features/networks/components/FirewallOptionsCard";
import { FirewallTemplatesTable } from "@/features/networks/components/FirewallTemplatesTable";
import { FirewallLogView } from "@/features/networks/components/FirewallLogView";
import { FirewallAliasesPanel } from "@/features/networks/components/FirewallAliasesPanel";
import { FirewallIPSetsPanel } from "@/features/networks/components/FirewallIPSetsPanel";
import {
  countLabel,
  ROW_DELETE_CLASS,
  ROW_EDIT_CLASS,
} from "@/features/networks/components/firewall-panel-parts";
import {
  useFirewallSecurityGroups,
  useCreateFirewallSecurityGroup,
  useDeleteFirewallSecurityGroup,
  type FirewallSecurityGroup,
} from "@/features/networks/api/firewall-extra-queries";
import { useClusterNodes } from "../api/cluster-queries";
import { SecurityGroupEditDialog } from "./FirewallSetDialogs";
import { HistoryTabContent } from "@/features/history/components/HistoryTab";
import { useCanViewHistory } from "@/features/history/hooks/useCanViewHistory";
import { ClusterHistoryButton } from "@/features/history/components/ClusterHistoryButton";
import { clusterHistories } from "@/features/history/lib/cluster-histories";

interface ClusterFirewallTabProps {
  clusterId: string;
}

/** The views of the tab, in the order the switch shows them. */
const VIEWS = [
  { value: "rules", label: "Rules" },
  { value: "templates", label: "Templates" },
  { value: "aliases", label: "Aliases" },
  { value: "ipsets", label: "IP sets" },
  { value: "groups", label: "Security groups" },
  { value: "log", label: "Log" },
  { value: "options", label: "Options" },
] as const;

export function ClusterFirewallTab({ clusterId }: ClusterFirewallTabProps) {
  // The panels are Radix tab panels, so only the view on show is mounted and
  // reads its data; the switch above them is what picks it.
  const [view, setView] = useState("rules");
  const history = clusterHistories.firewall(clusterId);
  const canHistory = useCanViewHistory(
    history.permission,
    history.target.clusterId === null,
  );
  const shown = view === "history" && !canHistory ? "rules" : view;
  // Adding an alias, IP set, entry or security group takes manage:network on
  // the cluster, and deleting one delete:network.
  const permissions = usePermissions();
  const canManage = permissions.canManage("network");
  const canRemove = permissions.canDelete("network");

  return (
    <div className="space-y-4">
      <FirewallStatusStrip clusterId={clusterId} />
      <Tabs value={shown} onValueChange={setView}>
        <Segmented
          aria-label="Firewall view"
          size="md"
          value={shown}
          onValueChange={setView}
          options={[
            ...VIEWS,
            ...(canHistory ? [{ value: "history", label: "History" }] : []),
          ]}
        />
        {/* Each panel is named by its view: a dialog whose opener is gone
            when it closes (a deleted row) sends focus to the panel. */}
        <TabsContent
          value="rules"
          aria-label="Rules"
          aria-labelledby={undefined}
        >
          <FirewallRulesTable clusterId={clusterId} />
        </TabsContent>
        <TabsContent
          value="templates"
          aria-label="Templates"
          aria-labelledby={undefined}
        >
          <FirewallTemplatesTable clusterId={clusterId} />
        </TabsContent>
        <TabsContent
          value="aliases"
          aria-label="Aliases"
          aria-labelledby={undefined}
        >
          <FirewallAliasesPanel scope={{ clusterId }} />
        </TabsContent>
        <TabsContent
          value="ipsets"
          aria-label="IP sets"
          aria-labelledby={undefined}
        >
          <FirewallIPSetsPanel scope={{ clusterId }} />
        </TabsContent>
        <TabsContent
          value="groups"
          aria-label="Security groups"
          aria-labelledby={undefined}
        >
          <FirewallSecurityGroupsSection
            clusterId={clusterId}
            canManage={canManage}
            canRemove={canRemove}
          />
        </TabsContent>
        <TabsContent value="log" aria-label="Log" aria-labelledby={undefined}>
          <FirewallLogSection clusterId={clusterId} />
        </TabsContent>
        <TabsContent
          value="options"
          aria-label="Options"
          aria-labelledby={undefined}
        >
          <FirewallOptionsCard clusterId={clusterId} />
        </TabsContent>
        <HistoryTabContent history={history} label="History" />
      </Tabs>
    </div>
  );
}
function FirewallSecurityGroupsSection({
  clusterId,
  canManage,
  canRemove,
}: {
  clusterId: string;
  canManage: boolean;
  canRemove: boolean;
}) {
  const { t } = useTranslation("networks");
  const anyRowAction = canManage || canRemove;
  const groupsQuery = useFirewallSecurityGroups(clusterId);
  const createGroup = useCreateFirewallSecurityGroup(clusterId);
  const deleteGroup = useDeleteFirewallSecurityGroup(clusterId);
  const [pendingDelete, setPendingDelete] =
    useState<FirewallSecurityGroup | null>(null);
  const [editing, setEditing] = useState<FirewallSecurityGroup | null>(null);
  const [open, setOpen] = useState(false);
  const [group, setGroup] = useState("");
  const [comment, setComment] = useState("");
  // The group whose rules show below the list, as in Proxmox's Security
  // Group panel; none once it is gone from the list.
  const [selectedGroup, setSelectedGroup] = useState("");
  const shownGroup = (groupsQuery.data ?? []).some(
    (g) => g.group === selectedGroup,
  )
    ? selectedGroup
    : "";

  const handleCreate = () => {
    const data: { group: string; comment?: string } = { group };
    if (comment) data.comment = comment;
    createGroup.mutate(data, {
      onSuccess: () => {
        setOpen(false);
        setGroup("");
        setComment("");
      },
    });
  };

  return (
    <div className="space-y-4">
      <Panel
        flush
        title="Security groups"
        aside={
          groupsQuery.data && groupsQuery.data.length > 0
            ? `${countLabel(groupsQuery.data.length, "group", "groups") ?? ""}. Select one to see its rules.`
            : undefined
        }
        actions={
          canManage ? (
            <Dialog open={open} onOpenChange={setOpen}>
              <DialogTrigger asChild>
                <Button size="sm">
                  <Plus className="h-4 w-4" />
                  Add group
                </Button>
              </DialogTrigger>
              <DialogContent>
                <DialogHeader>
                  <DialogTitle>Add security group</DialogTitle>
                </DialogHeader>
                <div className="space-y-4">
                  <div className="space-y-2">
                    <Label htmlFor="fw-group-name">Name</Label>
                    <Input
                      id="fw-group-name"
                      value={group}
                      onChange={(e) => {
                        setGroup(e.target.value);
                      }}
                    />
                  </div>
                  <div className="space-y-2">
                    <Label htmlFor="fw-group-comment">Comment</Label>
                    <Input
                      id="fw-group-comment"
                      value={comment}
                      onChange={(e) => {
                        setComment(e.target.value);
                      }}
                    />
                  </div>
                </div>
                <DialogFooter>
                  <Button
                    onClick={handleCreate}
                    disabled={!group || createGroup.isPending}
                  >
                    {createGroup.isPending ? "Creating..." : "Create"}
                  </Button>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          ) : undefined
        }
      >
        <>
          {groupsQuery.isLoading ? (
            <div className="px-[18px] pb-1">
              <Skeleton className="h-20 w-full" />
            </div>
          ) : groupsQuery.data && groupsQuery.data.length > 0 ? (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Group</TableHead>
                  <TableHead>Comment</TableHead>
                  {anyRowAction && (
                    <TableHead className="w-0">
                      <span className="sr-only">Actions</span>
                    </TableHead>
                  )}
                </TableRow>
              </TableHeader>
              <TableBody>
                {groupsQuery.data.map((g) => (
                  <TableRow
                    key={g.group}
                    className="cursor-pointer"
                    data-state={shownGroup === g.group ? "selected" : undefined}
                    onClick={() => {
                      setSelectedGroup(shownGroup === g.group ? "" : g.group);
                    }}
                  >
                    <TableCell className="font-medium">
                      {g.group}
                      <ClusterHistoryButton
                        history={clusterHistories.firewallGroup(
                          clusterId,
                          g.group,
                        )}
                        title={g.group}
                      />
                    </TableCell>
                    <TableCell className="text-muted-foreground">
                      {g.comment}
                    </TableCell>
                    {anyRowAction && (
                      <TableCell className="py-1 text-right">
                        {canManage && (
                          <Button
                            aria-label={t("firewallSetDialogs.editGroupLabel", {
                              group: g.group,
                            })}
                            variant="ghost"
                            size="icon"
                            className={ROW_EDIT_CLASS}
                            onClick={(e) => {
                              e.stopPropagation();
                              setEditing(g);
                            }}
                          >
                            <Pencil className="h-4 w-4" />
                          </Button>
                        )}
                        {canRemove && (
                          <Button
                            aria-label={`Delete security group ${g.group}`}
                            variant="ghost"
                            size="icon"
                            className={ROW_DELETE_CLASS}
                            onClick={(e) => {
                              e.stopPropagation();
                              setPendingDelete(g);
                            }}
                          >
                            <Trash2 className="h-4 w-4" />
                          </Button>
                        )}
                      </TableCell>
                    )}
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          ) : (
            <p className="px-[18px] pb-1 text-sm text-muted-foreground">
              No security groups defined.
            </p>
          )}
          {/* Proxmox's delete_security_group (pve-firewall
            src/PVE/API2/Firewall/Rules.pm) dies "Security group '<group>' is
            not empty" while the group has rules, and checks nothing else —
            not the cluster, node, guest or VNet rules that can refer to a
            group (src/PVE/Firewall.pm refuses a group rule only inside a
            group: $allow_groups). */}
          <ConfirmDeleteDialog
            target={pendingDelete}
            onClose={() => {
              setPendingDelete(null);
            }}
            onConfirm={(g) => {
              deleteGroup.mutate(g.group, {
                // Its rules card goes with it, not on to read the deleted group.
                onSuccess: () => {
                  setSelectedGroup((cur) => (cur === g.group ? "" : cur));
                },
              });
            }}
            title={(g) => `Delete security group ${g.group}?`}
            description={(g) =>
              `Proxmox deletes the security group ${g.group} only if it has no rules left — delete its rules first. It does not check whether any rule still refers to the group. It cannot be undone: to get it back, create it again.`
            }
            confirmLabel="Delete group"
          />
          <SecurityGroupEditDialog
            clusterId={clusterId}
            target={editing}
            onClose={() => {
              setEditing(null);
            }}
            onRenamed={(from, to) => {
              // The selection follows the group, whose rules go by its new
              // name, which Proxmox lists lower-cased (Firewall.pm reads
              // [group <name>] as lc).
              if (selectedGroup === from) setSelectedGroup(to.toLowerCase());
            }}
          />
        </>
      </Panel>
      {shownGroup !== "" && (
        <FirewallRulesGrid
          target={{ ruleSet: "group", clusterId, id: shownGroup }}
          title={<>Rules in &ldquo;{shownGroup}&rdquo;</>}
          subject={`the rules of security group ${shownGroup}`}
        />
      )}
    </div>
  );
}

function FirewallLogSection({ clusterId }: { clusterId: string }) {
  const { t } = useTranslation("networks");
  const nodesQuery = useClusterNodes(clusterId);
  const nodes = nodesQuery.data ?? [];
  const [selectedNode, setSelectedNode] = useState("");

  // Auto-select first node
  if (!selectedNode && nodes.length > 0 && nodes[0]) {
    setSelectedNode(nodes[0].name);
  }

  const picker =
    nodes.length > 0 ? (
      <Segmented
        aria-label="Node"
        value={selectedNode}
        onValueChange={setSelectedNode}
        options={nodes.map((n) => ({ value: n.name, label: n.name }))}
      />
    ) : undefined;
  if (!selectedNode) {
    return (
      <Panel flush title={t("firewallLogView.title")} actions={picker}>
        <p className="px-[18px] pb-1 text-sm text-muted-foreground">
          {t("firewallLogView.selectNode")}
        </p>
      </Panel>
    );
  }
  // Keyed on the node: a page and a range are one node's log's.
  return (
    <FirewallLogView
      key={selectedNode}
      clusterId={clusterId}
      node={selectedNode}
      scope="cluster"
      actions={picker}
    />
  );
}
