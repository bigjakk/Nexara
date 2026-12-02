import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import {
  Check,
  ChevronDown,
  Minus,
  Pencil,
  Plus,
  RotateCcw,
  Send,
  Trash2,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Panel } from "@/components/page/Panel";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import {
  useDeleteEndpoint,
  useDeleteMatcher,
  useNotifyMatchers,
  useNotifyTargets,
  useTestTarget,
  type NotifyMatcher,
  type NotifySource,
  type NotifyTarget,
} from "../api/notify-queries";
import { ENDPOINT_TYPES, type EndpointType } from "../lib/endpoint-form";
import { originKey, removable } from "../lib/origin";
import { EndpointDialog, type EndpointTarget } from "./EndpointDialog";
import { MatcherDialog, type MatcherTarget } from "./MatcherDialog";

/** The History buttons of a place that has one: beside the section, and on a row. */
export interface NotifyHistory {
  section: ReactNode;
  target: (name: string) => ReactNode;
  matcher: (name: string) => ReactNode;
}

interface NotificationsViewProps {
  source: NotifySource;
  history?: NotifyHistory | undefined;
  /** Proxmox users to suggest as recipients. */
  userIds?: readonly string[] | undefined;
  /** Identifies what the lists belong to, so a notice outlives no cluster. */
  identity: string;
}

function isEndpointType(type: string): type is EndpointType {
  return (ENDPOINT_TYPES as readonly string[]).includes(type);
}

/**
 * Proxmox's notification targets (and, below them, its matchers) as its own
 * Notifications panel shows them: Add by kind, Modify, Remove (Reset for a
 * built-in one), Test.
 */
export function NotificationsView({
  source,
  history,
  userIds,
  identity,
}: NotificationsViewProps) {
  const { t } = useTranslation("proxmox-notifications");
  const targets = useNotifyTargets(source);
  const remove = useDeleteEndpoint(source);
  const test = useTestTarget(source);
  const [editor, setEditor] = useState<EndpointTarget | null>(null);
  const [pendingRemove, setPendingRemove] = useState<NotifyTarget | null>(null);
  const [pendingTest, setPendingTest] = useState<NotifyTarget | null>(null);

  const rows = targets.data ?? [];
  const manage = source.canManage;
  const typeLabel = (type: string) =>
    isEndpointType(type) ? t(`types.${type}`) : type;
  const addable = ENDPOINT_TYPES.filter(
    (type) => type !== "webhook" || source.caps.webhook,
  );

  return (
    <div className="space-y-4">
      <Panel
        flush
        title={t("targets.title")}
        aside={
          <span className="flex flex-wrap items-center gap-x-2">
            {history?.section}
            {t("targets.count", { count: rows.length })}
          </span>
        }
        actions={
          manage ? (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button size="sm">
                  <Plus className="h-4 w-4" />
                  {t("targets.add")}
                  <ChevronDown className="h-4 w-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                {addable.map((type) => (
                  <DropdownMenuItem
                    key={type}
                    onSelect={() => {
                      setEditor({ mode: "create", type });
                    }}
                  >
                    {t(`types.${type}`)}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          ) : undefined
        }
      >
        {rows.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={targets}
              subject={t("targets.subject")}
              empty={t("targets.empty")}
              identity={identity}
              skeletonClassName="h-20 w-full"
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("targets.enable")}</TableHead>
                <TableHead>{t("targets.name")}</TableHead>
                <TableHead>{t("targets.type")}</TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("targets.comment")}
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("targets.origin")}
                </TableHead>
                {manage && (
                  <TableHead className="w-0">
                    <span className="sr-only">{t("common:actions")}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={row.name}>
                  <TableCell>
                    {row.disable === true ? (
                      <Minus
                        className="h-4 w-4 text-muted-foreground"
                        aria-label={t("targets.disabled")}
                      />
                    ) : (
                      <Check
                        className="h-4 w-4 text-emerald-500"
                        aria-label={t("targets.enabled")}
                      />
                    )}
                  </TableCell>
                  <TableCell className="font-medium">
                    {row.name}
                    {history?.target(row.name)}
                  </TableCell>
                  <TableCell>{typeLabel(row.type)}</TableCell>
                  <TableCell className="hidden md:table-cell">
                    {row.comment}
                  </TableCell>
                  <TableCell className="hidden md:table-cell">
                    {t(`origin.${originKey(row.origin)}`)}
                  </TableCell>
                  {manage && (
                    <TableCell className="whitespace-nowrap py-1 text-right">
                      {isEndpointType(row.type) && (
                        <Button
                          aria-label={t("targets.edit", { name: row.name })}
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 text-muted-foreground hover:text-foreground"
                          onClick={() => {
                            if (isEndpointType(row.type))
                              setEditor({
                                mode: "edit",
                                type: row.type,
                                name: row.name,
                              });
                          }}
                        >
                          <Pencil className="h-4 w-4" />
                        </Button>
                      )}
                      <Button
                        aria-label={t("targets.test", { name: row.name })}
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-foreground"
                        onClick={() => {
                          setPendingTest(row);
                        }}
                      >
                        <Send className="h-4 w-4" />
                      </Button>
                      {removable(row.origin) && (
                        <Button
                          aria-label={t(
                            row.origin === "modified-builtin"
                              ? "targets.reset"
                              : "targets.remove",
                            { name: row.name },
                          )}
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 text-muted-foreground hover:text-destructive"
                          onClick={() => {
                            setPendingRemove(row);
                          }}
                        >
                          {row.origin === "modified-builtin" ? (
                            <RotateCcw className="h-4 w-4" />
                          ) : (
                            <Trash2 className="h-4 w-4" />
                          )}
                        </Button>
                      )}
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>
      {editor !== null && (
        <EndpointDialog
          key={
            editor.mode === "edit"
              ? `edit:${editor.name}`
              : `create:${editor.type}`
          }
          source={source}
          target={editor}
          userIds={userIds}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={pendingRemove}
        onClose={() => {
          setPendingRemove(null);
        }}
        onConfirm={(row) => {
          remove.mutate({ type: row.type, name: row.name });
        }}
        title={(row) =>
          row.origin === "modified-builtin"
            ? t("targets.resetTitle", { name: row.name })
            : t("targets.removeTitle", { name: row.name })
        }
        description={(row) =>
          row.origin === "modified-builtin"
            ? t("targets.resetDescription", { name: row.name })
            : t("targets.removeDescription", { name: row.name })
        }
        confirmLabel={(row) =>
          row.origin === "modified-builtin"
            ? t("targets.resetConfirm")
            : t("common:delete")
        }
      />
      <ConfirmDeleteDialog
        target={pendingTest}
        onClose={() => {
          setPendingTest(null);
        }}
        onConfirm={(row) => {
          test.mutate(row.name, {
            onSuccess: () => {
              toast.success(t("targets.testSent", { name: row.name }));
            },
          });
        }}
        title={() => t("targets.testTitle")}
        description={(row) => t("targets.testQuestion", { name: row.name })}
        confirmLabel={t("targets.testConfirm")}
        destructive={false}
      />
      <MatchersPanel source={source} history={history} identity={identity} />
    </div>
  );
}

/** Proxmox's notification matchers: which notifications go to which targets. */
function MatchersPanel({
  source,
  history,
  identity,
}: {
  source: NotifySource;
  history: NotifyHistory | undefined;
  identity: string;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const matchers = useNotifyMatchers(source);
  const remove = useDeleteMatcher(source);
  const [editor, setEditor] = useState<MatcherTarget | null>(null);
  const [pendingRemove, setPendingRemove] = useState<NotifyMatcher | null>(
    null,
  );
  const rows = matchers.data ?? [];
  const manage = source.canManage;
  return (
    <>
      <Panel
        flush
        title={t("matchers.title")}
        aside={t("matchers.count", { count: rows.length })}
        actions={
          manage ? (
            <Button
              size="sm"
              onClick={() => {
                setEditor({ mode: "create" });
              }}
            >
              <Plus className="h-4 w-4" />
              {t("matchers.add")}
            </Button>
          ) : undefined
        }
      >
        {rows.length === 0 ? (
          <div className="px-[18px] pb-1">
            <QueryStateNotice
              query={matchers}
              subject={t("matchers.subject")}
              empty={t("matchers.empty")}
              identity={identity}
              skeletonClassName="h-20 w-full"
            />
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("targets.enable")}</TableHead>
                <TableHead>{t("matchers.name")}</TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("targets.comment")}
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("targets.origin")}
                </TableHead>
                {manage && (
                  <TableHead className="w-0">
                    <span className="sr-only">{t("common:actions")}</span>
                  </TableHead>
                )}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={row.name}>
                  <TableCell>
                    {row.disable === true ? (
                      <Minus
                        className="h-4 w-4 text-muted-foreground"
                        aria-label={t("targets.disabled")}
                      />
                    ) : (
                      <Check
                        className="h-4 w-4 text-emerald-500"
                        aria-label={t("targets.enabled")}
                      />
                    )}
                  </TableCell>
                  <TableCell className="font-medium">
                    {row.name}
                    {history?.matcher(row.name)}
                  </TableCell>
                  <TableCell className="hidden md:table-cell">
                    {row.comment}
                  </TableCell>
                  <TableCell className="hidden md:table-cell">
                    {t(`origin.${originKey(row.origin)}`)}
                  </TableCell>
                  {manage && (
                    <TableCell className="whitespace-nowrap py-1 text-right">
                      <Button
                        aria-label={t("matchers.edit", { name: row.name })}
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-foreground"
                        onClick={() => {
                          setEditor({ mode: "edit", name: row.name });
                        }}
                      >
                        <Pencil className="h-4 w-4" />
                      </Button>
                      {removable(row.origin) && (
                        <Button
                          aria-label={t(
                            row.origin === "modified-builtin"
                              ? "targets.reset"
                              : "targets.remove",
                            { name: row.name },
                          )}
                          variant="ghost"
                          size="icon"
                          className="h-8 w-8 text-muted-foreground hover:text-destructive"
                          onClick={() => {
                            setPendingRemove(row);
                          }}
                        >
                          {row.origin === "modified-builtin" ? (
                            <RotateCcw className="h-4 w-4" />
                          ) : (
                            <Trash2 className="h-4 w-4" />
                          )}
                        </Button>
                      )}
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </Panel>
      {editor !== null && (
        <MatcherDialog
          key={editor.mode === "edit" ? `edit:${editor.name}` : "create"}
          source={source}
          target={editor}
          onClose={() => {
            setEditor(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={pendingRemove}
        onClose={() => {
          setPendingRemove(null);
        }}
        onConfirm={(row) => {
          remove.mutate(row.name);
        }}
        title={(row) =>
          row.origin === "modified-builtin"
            ? t("targets.resetTitle", { name: row.name })
            : t("matchers.removeTitle", { name: row.name })
        }
        description={(row) =>
          row.origin === "modified-builtin"
            ? t("targets.resetDescription", { name: row.name })
            : t("matchers.removeDescription", { name: row.name })
        }
        confirmLabel={(row) =>
          row.origin === "modified-builtin"
            ? t("targets.resetConfirm")
            : t("common:delete")
        }
      />
    </>
  );
}
