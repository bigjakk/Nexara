import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Panel } from "@/components/page/Panel";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { PBSTaskDialog } from "@/features/backup/components/PBSTaskDialog";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import {
  usePBSACMEAccount,
  usePBSACMEAccounts,
  usePBSACMEDirectories,
  usePBSACMETOS,
  useRegisterPBSACMEAccount,
  useRemovePBSACMEAccount,
} from "./api/pbs-acme-queries";

/** A task the panel started, shown in PBS's task window. */
interface StartedTask {
  upid: string;
  title: string;
}

/**
 * PBS's ACME Accounts grid (widget-toolkit panel/ACMEAccount.js): Add, View and
 * Remove. Registering and removing an account are tasks PBS runs against the ACME
 * directory, shown in the task window.
 */
export function PBSACMEAccountsPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-certificates");
  const can = usePBSServerCan(pbsId);
  const canWrite =
    can.server("manage", "pbs") && can.server("manage", "certificate");
  const accounts = usePBSACMEAccounts(pbsId);
  const remove = useRemovePBSACMEAccount(pbsId);
  const [registerOpen, setRegisterOpen] = useState(false);
  const [viewing, setViewing] = useState<string | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);
  const [task, setTask] = useState<StartedTask | null>(null);

  return (
    <Panel
      title={t("accounts.title")}
      actions={
        canWrite ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setRegisterOpen(true);
            }}
          >
            <Plus className="h-4 w-4" />
            {t("accounts.register")}
          </Button>
        ) : undefined
      }
    >
      {accounts.isLoading ? (
        <Skeleton className="h-16 w-full" />
      ) : accounts.isError ? (
        isPBSRefusal(accounts.error) ? (
          <PBSPrivilegeNotice error={accounts.error} />
        ) : (
          <p className="text-sm text-destructive">{accounts.error.message}</p>
        )
      ) : (accounts.data ?? []).length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("accounts.none")}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("accounts.name")}</TableHead>
              <TableHead className="w-0">
                <span className="sr-only">{t("common:actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {(accounts.data ?? []).map((account) => (
              <TableRow key={account.name}>
                <TableCell className="font-medium">{account.name}</TableCell>
                <TableCell className="whitespace-nowrap py-1 text-right">
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      setViewing(account.name);
                    }}
                  >
                    {t("accounts.view")}
                  </Button>
                  {canWrite && (
                    <Button
                      size="icon"
                      variant="ghost"
                      className="h-8 w-8 text-muted-foreground hover:text-destructive"
                      aria-label={t("accounts.removeAria", {
                        name: account.name,
                      })}
                      onClick={() => {
                        setRemoving(account.name);
                      }}
                    >
                      <Trash2 className="h-4 w-4" />
                    </Button>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      {registerOpen && (
        <RegisterAccountDialog
          pbsId={pbsId}
          onClose={() => {
            setRegisterOpen(false);
          }}
          onStarted={setTask}
        />
      )}
      <ViewAccountDialog
        pbsId={pbsId}
        name={viewing}
        onClose={() => {
          setViewing(null);
        }}
      />
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(name) => {
          remove.mutate(name, {
            onSuccess: (result) => {
              setTask({
                upid: result.upid,
                title: t("accounts.removeTask", { name }),
              });
            },
          });
        }}
        title={(name) => t("accounts.removeTitle", { name })}
        description={() => t("accounts.removeDescription")}
        confirmLabel={t("accounts.remove")}
      />
      <PBSTaskDialog
        pbsId={pbsId}
        upid={task?.upid ?? null}
        title={task?.title ?? ""}
        canStop={can.server("manage", "backup")}
        onClose={() => {
          setTask(null);
        }}
      />
    </Panel>
  );
}

/** PBS's Register Account (window/ACMEAccount.js): name, e-mail, directory, terms. */
function RegisterAccountDialog({
  pbsId,
  onClose,
  onStarted,
}: {
  pbsId: string;
  onClose: () => void;
  onStarted: (task: StartedTask) => void;
}) {
  const { t } = useTranslation("pbs-certificates");
  const register = useRegisterPBSACMEAccount(pbsId);
  const settle = useSaveOutcome();
  const directories = usePBSACMEDirectories(pbsId);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [directory, setDirectory] = useState("");
  const [agreed, setAgreed] = useState(false);
  const tos = usePBSACMETOS(pbsId, directory);
  const tosUrl = tos.data?.url ?? "";

  const submit = () => {
    settle(
      register.mutateAsync({
        ...(name.trim() !== "" ? { name: name.trim() } : {}),
        contact: email.trim(),
        directory,
        ...(tosUrl !== "" ? { tos_url: tosUrl } : {}),
      }),
      {
        action: t("accounts.registerAction"),
        onSuccess: (result) => {
          onClose();
          onStarted({
            upid: result.upid,
            title: t("accounts.registerTask", {
              name: name.trim() || "default",
            }),
          });
        },
        onError: () => undefined, // shown below from the mutation's state
      },
    );
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{t("accounts.registerTitle")}</DialogTitle>
          <DialogDescription>{t("accounts.registerHint")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <Label htmlFor="pbs-acme-name">{t("accounts.name")}</Label>
          <Input
            id="pbs-acme-name"
            value={name}
            placeholder="default"
            onChange={(e) => {
              setName(e.target.value);
            }}
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="pbs-acme-email">{t("accounts.email")}</Label>
          <Input
            id="pbs-acme-email"
            type="email"
            value={email}
            onChange={(e) => {
              setEmail(e.target.value);
            }}
          />
        </div>
        <div className="space-y-1.5">
          <Label>{t("accounts.directory")}</Label>
          <Select
            value={directory}
            onValueChange={(value) => {
              setDirectory(value);
              setAgreed(false);
            }}
          >
            <SelectTrigger aria-label={t("accounts.directory")}>
              <SelectValue placeholder={t("accounts.directoryPlaceholder")} />
            </SelectTrigger>
            <SelectContent>
              {(directories.data ?? []).map((d) => (
                <SelectItem key={d.url} value={d.url}>
                  {d.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        {tosUrl !== "" && (
          <label className="flex items-start gap-2 text-sm">
            <Checkbox
              className="mt-0.5"
              checked={agreed}
              onCheckedChange={(v) => {
                setAgreed(v === true);
              }}
            />
            <span>
              {t("accounts.acceptTos")}{" "}
              <a
                href={tosUrl}
                target="_blank"
                rel="noreferrer noopener"
                className="underline"
              >
                {tosUrl}
              </a>
            </span>
          </label>
        )}
        {register.error !== null && (
          <p className="text-sm text-destructive">{register.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={submit}
            disabled={
              email.trim() === "" ||
              directory === "" ||
              (tosUrl !== "" && !agreed) ||
              register.isPending
            }
          >
            {register.isPending
              ? t("accounts.registering")
              : t("accounts.registerButton")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** PBS's View Account: what the ACME directory reports for it. */
function ViewAccountDialog({
  pbsId,
  name,
  onClose,
}: {
  pbsId: string;
  name: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-certificates");
  const account = usePBSACMEAccount(pbsId, name);
  const data = account.data;
  const contact = data?.account["contact"];
  return (
    <Dialog
      open={name !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {t("accounts.viewTitle", { name: name ?? "" })}
          </DialogTitle>
        </DialogHeader>
        {account.isLoading ? (
          <Skeleton className="h-20 w-full" />
        ) : account.isError ? (
          <p className="text-sm text-destructive">{account.error.message}</p>
        ) : (
          data !== undefined && (
            <dl className="space-y-2 text-sm [&_dd]:break-all">
              <div>
                <dt className="text-muted-foreground">{t("accounts.email")}</dt>
                <dd>
                  {Array.isArray(contact)
                    ? contact
                        .map((c) => String(c).replace(/^mailto:/, ""))
                        .join(", ")
                    : "—"}
                </dd>
              </div>
              <div>
                <dt className="text-muted-foreground">
                  {t("accounts.directory")}
                </dt>
                <dd>{data.directory}</dd>
              </div>
              <div>
                <dt className="text-muted-foreground">
                  {t("accounts.location")}
                </dt>
                <dd>{data.location}</dd>
              </div>
              {data.tos !== undefined && (
                <div>
                  <dt className="text-muted-foreground">{t("accounts.tos")}</dt>
                  <dd>{data.tos}</dd>
                </div>
              )}
            </dl>
          )
        )}
        <DialogFooter>
          <Button onClick={onClose}>{t("common:close")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
