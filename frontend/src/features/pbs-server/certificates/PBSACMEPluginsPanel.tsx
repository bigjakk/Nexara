import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Plus, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
import { Textarea } from "@/components/ui/textarea";
import { ConfirmDeleteDialog } from "@/components/ConfirmDeleteDialog";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { getSchemaDataFields } from "@/features/acme/lib/schema-fields";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { isPBSRefusal } from "../lib/refusal";
import { usePBSServerCan } from "../hooks/usePBSServerCan";
import {
  useDeletePBSACMEPlugin,
  usePBSACMEChallengeSchema,
  usePBSACMEPlugins,
  useSavePBSACMEPlugin,
  type PBSACMEPlugin,
} from "./api/pbs-acme-queries";

/** PBS's own default for a plugin without a validation delay (ACMEPluginEdit.js). */
const DEFAULT_DELAY = 30;

/**
 * PBS's ACME plugins grid (widget-toolkit panel/ACMEPlugin.js): Add, Edit and
 * Remove. A plugin's credentials are never read: an edit shows the names of the
 * keys it holds, and new data replaces all of it.
 */
export function PBSACMEPluginsPanel({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-certificates");
  const can = usePBSServerCan(pbsId);
  const canWrite =
    can.server("manage", "pbs") && can.server("manage", "certificate");
  const plugins = usePBSACMEPlugins(pbsId);
  const remove = useDeletePBSACMEPlugin(pbsId);
  // The plugin an edit opened for, its save token with it; null for none, "new" for an add.
  const [editing, setEditing] = useState<PBSACMEPlugin | "new" | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);

  return (
    <Panel
      title={t("plugins.title")}
      actions={
        canWrite ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              setEditing("new");
            }}
          >
            <Plus className="h-4 w-4" />
            {t("plugins.add")}
          </Button>
        ) : undefined
      }
    >
      {plugins.isLoading ? (
        <Skeleton className="h-16 w-full" />
      ) : plugins.isError ? (
        isPBSRefusal(plugins.error) ? (
          <PBSPrivilegeNotice error={plugins.error} />
        ) : (
          <p className="text-sm text-destructive">{plugins.error.message}</p>
        )
      ) : (plugins.data ?? []).length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("plugins.none")}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("plugins.id")}</TableHead>
              <TableHead>{t("plugins.api")}</TableHead>
              <TableHead>{t("plugins.delay")}</TableHead>
              <TableHead className="w-0">
                <span className="sr-only">{t("common:actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {(plugins.data ?? []).map((plugin) => (
              <TableRow key={plugin.plugin}>
                <TableCell className="font-medium">
                  {plugin.plugin}
                  {plugin.disable === true && (
                    <Badge variant="outline" className="ml-2">
                      {t("plugins.disabled")}
                    </Badge>
                  )}
                </TableCell>
                <TableCell>{plugin.api ?? "—"}</TableCell>
                <TableCell>
                  {t("plugins.seconds", {
                    count: plugin["validation-delay"] ?? DEFAULT_DELAY,
                  })}
                </TableCell>
                <TableCell className="whitespace-nowrap py-1 text-right">
                  {canWrite && (
                    <>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          setEditing(plugin);
                        }}
                      >
                        {t("common:edit")}
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        className="h-8 w-8 text-muted-foreground hover:text-destructive"
                        aria-label={t("plugins.removeAria", {
                          name: plugin.plugin,
                        })}
                        onClick={() => {
                          setRemoving(plugin.plugin);
                        }}
                      >
                        <Trash2 className="h-4 w-4" />
                      </Button>
                    </>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {editing !== null && (
        <PluginDialog
          pbsId={pbsId}
          plugin={editing === "new" ? null : editing}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        target={removing}
        onClose={() => {
          setRemoving(null);
        }}
        onConfirm={(id) => {
          remove.mutate(id);
        }}
        title={(id) => t("plugins.removeTitle", { name: id })}
        description={() => t("plugins.removeDescription")}
        confirmLabel={t("common:remove")}
      />
    </Panel>
  );
}

/**
 * PBS's plugin editor (window/ACMEPluginEdit.js): id, validation delay, DNS API
 * and API data. The data is write-only here, so an edit leaves it alone unless
 * the operator enters new data, which replaces the whole of it.
 */
function PluginDialog({
  pbsId,
  plugin,
  onClose,
}: {
  pbsId: string;
  plugin: PBSACMEPlugin | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-certificates");
  const save = useSavePBSACMEPlugin(pbsId);
  const settle = useSaveOutcome();
  const schemas = usePBSACMEChallengeSchema(pbsId);
  const creating = plugin === null;
  const [id, setId] = useState(plugin?.plugin ?? "");
  const [api, setApi] = useState(plugin?.api ?? "");
  const [delay, setDelay] = useState(
    String(plugin?.["validation-delay"] ?? DEFAULT_DELAY),
  );
  const [disabled, setDisabled] = useState(plugin?.disable === true);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [raw, setRaw] = useState("");

  const dns = (schemas.data ?? [])
    .filter((s) => s.type === "dns")
    .sort((a, b) => a.name.localeCompare(b.name));
  const schema = dns.find((s) => s.id === api);
  const schemaFields = schema ? getSchemaDataFields(schema) : [];
  // The data entered, as KEY=value lines: the schema's fields, or the raw text.
  const data =
    schemaFields.length > 0
      ? Object.entries(fields)
          .filter(([, v]) => v !== "")
          .map(([k, v]) => `${k}=${v}`)
          .join("\n")
      : raw.trim();

  const submit = () => {
    const delayNumber = Number.parseInt(delay, 10);
    settle(
      save.mutateAsync({
        create: creating,
        plugin_id: id,
        ...(creating ? { type: "dns" } : {}),
        ...(api !== "" ? { api } : {}),
        ...(data !== "" ? { data } : {}),
        disable: disabled,
        ...(Number.isNaN(delayNumber)
          ? {}
          : delayNumber === DEFAULT_DELAY && !creating
            ? { delete: ["validation-delay"] }
            : { "validation-delay": delayNumber }),
        ...(plugin !== null ? { save_token: plugin.save_token } : {}),
      }),
      {
        action: t("plugins.saveAction", { name: id }),
        onSuccess: onClose,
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
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {creating
              ? t("plugins.addTitle")
              : t("plugins.editTitle", { name: id })}
          </DialogTitle>
          <DialogDescription>{t("plugins.hint")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-1.5">
          <Label htmlFor="pbs-acme-plugin-id">{t("plugins.id")}</Label>
          <Input
            id="pbs-acme-plugin-id"
            value={id}
            disabled={!creating}
            maxLength={32}
            onChange={(e) => {
              setId(e.target.value);
            }}
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="pbs-acme-plugin-delay">{t("plugins.delay")}</Label>
          <Input
            id="pbs-acme-plugin-delay"
            type="number"
            min={0}
            max={172800}
            value={delay}
            onChange={(e) => {
              setDelay(e.target.value);
            }}
          />
        </div>
        <div className="space-y-1.5">
          <Label>{t("plugins.dnsApi")}</Label>
          <Select
            value={api}
            onValueChange={(value) => {
              setApi(value);
              setFields({});
            }}
          >
            <SelectTrigger aria-label={t("plugins.dnsApi")}>
              <SelectValue placeholder={t("plugins.dnsApiPlaceholder")} />
            </SelectTrigger>
            <SelectContent className="max-h-[300px]">
              {dns.map((s) => (
                <SelectItem key={s.id} value={s.id}>
                  {s.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        {plugin !== null && plugin.data_keys.length > 0 && (
          <p className="text-sm text-muted-foreground">
            {t("plugins.holds", { keys: plugin.data_keys.join(", ") })}
          </p>
        )}
        {schemaFields.length > 0 ? (
          <div className="space-y-2">
            {schemaFields.map((f) => (
              <div key={f.key} className="space-y-1">
                <Label className="text-xs">{f.key}</Label>
                <Input
                  type="password"
                  autoComplete="off"
                  value={fields[f.key] ?? ""}
                  placeholder={f.description}
                  onChange={(e) => {
                    setFields((prev) => ({ ...prev, [f.key]: e.target.value }));
                  }}
                />
              </div>
            ))}
          </div>
        ) : (
          <div className="space-y-1.5">
            <Label htmlFor="pbs-acme-plugin-data">{t("plugins.data")}</Label>
            <Textarea
              id="pbs-acme-plugin-data"
              value={raw}
              rows={4}
              autoComplete="off"
              spellCheck={false}
              placeholder={"KEY=value\nKEY2=value2"}
              onChange={(e) => {
                setRaw(e.target.value);
              }}
            />
          </div>
        )}
        {!creating && (
          <p className="text-xs text-muted-foreground">
            {t("plugins.replaces")}
          </p>
        )}
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={disabled}
            onChange={(e) => {
              setDisabled(e.target.checked);
            }}
          />
          {t("plugins.disable")}
        </label>
        {save.error !== null && (
          <p className="text-sm text-destructive">{save.error.message}</p>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
          <Button
            onClick={submit}
            disabled={
              id.trim() === "" ||
              api === "" ||
              (creating && data === "") ||
              save.isPending
            }
          >
            {save.isPending ? t("plugins.saving") : t("common:save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
