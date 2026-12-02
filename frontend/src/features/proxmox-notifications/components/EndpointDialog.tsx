import { useRef, useState, type ReactNode } from "react";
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
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { ApiClientError } from "@/lib/api-client";
import { describeError } from "@/lib/api-error";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  useNotifyEndpoint,
  useSaveEndpoint,
  type NotifySource,
} from "../api/notify-queries";
import {
  SMTP_PORTS,
  checkEndpointValues,
  endpointCreateBody,
  endpointUpdateBody,
  endpointValuesOf,
  isEmptyUpdate,
  newEndpointValues,
  secretNeeded,
  type EndpointErrorCode,
  type EndpointType,
  type EndpointValues,
  type SmtpMode,
  type WebhookMethod,
} from "../lib/endpoint-form";

/** What the dialog is open for: a new endpoint of a kind, or an existing one. */
export type EndpointTarget =
  | { mode: "create"; type: EndpointType }
  | { mode: "edit"; type: EndpointType; name: string };

interface EndpointDialogProps {
  source: NotifySource;
  target: EndpointTarget;
  /** Proxmox users to suggest as recipients; any user id can be typed. */
  userIds?: readonly string[] | undefined;
  onClose: () => void;
}

const SELECT_CLASS =
  "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-xs outline-hidden focus-visible:ring-1 focus-visible:ring-ring";

/**
 * Add or edit a notification endpoint as Proxmox's own editors do. An edit
 * works from one fresh read and its digest, and sends what changed. No secret
 * is ever shown or prefilled: one is sent only when typed, and a typed value
 * lives in this form's state and nowhere else. Mounted only while open.
 */
export function EndpointDialog({
  source,
  target,
  userIds,
  onClose,
}: EndpointDialogProps) {
  const { t } = useTranslation("proxmox-notifications");
  const title =
    target.mode === "edit"
      ? t("endpoint.editTitle", { name: target.name })
      : t("endpoint.addTitle", { type: t(`types.${target.type}`) });
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{t(`endpoint.help.${target.type}`)}</DialogDescription>
        </DialogHeader>
        {target.mode === "edit" ? (
          <EditEndpoint
            source={source}
            type={target.type}
            name={target.name}
            userIds={userIds}
            onClose={onClose}
          />
        ) : (
          <EndpointForm
            source={source}
            type={target.type}
            name={null}
            opened={null}
            digest=""
            userIds={userIds}
            onClose={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditEndpoint({
  source,
  type,
  name,
  userIds,
  onClose,
}: {
  source: NotifySource;
  type: EndpointType;
  name: string;
  userIds: readonly string[] | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const query = useNotifyEndpoint(source, type, name);
  const { opened, generation } = usePinnedRead(query);
  if (opened === null) {
    return query.isError && !query.isFetching ? (
      <p role="alert" className="text-sm text-destructive">
        {describeError(query.error) || t("endpoint.readFailed")}
      </p>
    ) : (
      <Skeleton className="h-40 w-full" />
    );
  }
  return (
    <EndpointForm
      key={generation}
      source={source}
      type={type}
      name={name}
      opened={endpointValuesOf(opened)}
      digest={opened.digest ?? ""}
      userIds={userIds}
      onClose={onClose}
    />
  );
}

function EndpointForm({
  source,
  type,
  name,
  opened,
  digest,
  userIds,
  onClose,
}: {
  source: NotifySource;
  type: EndpointType;
  /** The endpoint being edited; null for a new one. */
  name: string | null;
  /** The values the form opened with; null for a new endpoint. */
  opened: EndpointValues | null;
  digest: string;
  userIds: readonly string[] | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const save = useSaveEndpoint(source);
  const settle = useSaveOutcome();
  const [newName, setNewName] = useState("");
  const [values, setValues] = useState<EndpointValues>(
    () => opened ?? newEndpointValues(),
  );
  const [errors, setErrors] = useState<
    Partial<Record<EndpointErrorCode, true>>
  >({});
  const [needs, setNeeds] = useState<"password" | "token" | "secrets" | null>(
    null,
  );
  const [failure, setFailure] = useState("");
  const [stale, setStale] = useState(false);
  // Set as Save is pressed: a second press would send the same digest.
  const sending = useRef(false);
  const isCreate = name === null;
  const set = (patch: Partial<EndpointValues>) => {
    setValues((v) => ({ ...v, ...patch }));
  };

  const onSave = () => {
    if (sending.current || stale) return;
    const found = checkEndpointValues(
      type,
      isCreate,
      newName.trim(),
      values,
      opened?.url,
    );
    setErrors(found);
    setFailure("");
    if (Object.keys(found).length > 0) return;
    // The server refuses to keep a stored secret across a move of the address it
    // is sent to; ask for it again here rather than after the round trip.
    const need = opened === null ? null : secretNeeded(type, opened, values);
    setNeeds(need);
    if (need !== null) {
      setFailure(t(`endpoint.needs.${need}`));
      return;
    }
    const body =
      opened === null
        ? endpointCreateBody(type, newName.trim(), values)
        : endpointUpdateBody(type, opened, values, digest);
    if (opened !== null && isEmptyUpdate(body)) {
      onClose();
      return;
    }
    sending.current = true;
    const sent = save.mutateAsync({ type, name, body });
    const release = () => {
      sending.current = false;
    };
    sent.then(release, release);
    settle(sent, {
      action: t("endpoint.saving", { name: name ?? newName.trim() }),
      onSuccess: onClose,
      onError: (err) => {
        if (err instanceof ApiClientError && err.status === 409 && !isCreate) {
          setStale(true);
        } else {
          setFailure(describeError(err) || t("endpoint.saveFailed"));
          // The answer may be the refusal to keep a secret: show its field.
          if (opened !== null) setNeeds(secretNeeded(type, opened, values));
        }
      },
    });
  };

  const err = (code: EndpointErrorCode) =>
    errors[code] === true && (
      <p className="text-xs text-destructive">{t(`endpoint.errors.${code}`)}</p>
    );

  return (
    <form
      id="notify-endpoint-form"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        onSave();
      }}
      className="space-y-4"
    >
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field label={t("endpoint.name")} htmlFor="notify-name">
          {isCreate ? (
            <Input
              id="notify-name"
              value={newName}
              aria-invalid={errors.name === true}
              onChange={(e) => {
                setNewName(e.target.value);
              }}
            />
          ) : (
            <p id="notify-name" className="py-1.5 font-mono text-sm">
              {name}
            </p>
          )}
          {err("name")}
        </Field>
        <div className="flex items-end gap-2 pb-1.5">
          <Checkbox
            id="notify-enable"
            checked={values.enable}
            onCheckedChange={(v) => {
              set({ enable: v === true });
            }}
          />
          <Label htmlFor="notify-enable">{t("endpoint.enable")}</Label>
        </div>
      </div>

      {(type === "sendmail" || type === "smtp") && (
        <MailFields
          type={type}
          values={values}
          set={set}
          userIds={userIds}
          defaultAuthor={source.caps.defaultMailAuthor}
          err={err}
          needsPassword={needs === "password"}
          isCreate={isCreate}
          hadAuth={opened?.authenticate === true}
        />
      )}
      {type === "gotify" && (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label={t("endpoint.serverUrl")} htmlFor="notify-server">
            <Input
              id="notify-server"
              value={values.server}
              aria-invalid={errors.server === true}
              onChange={(e) => {
                set({ server: e.target.value });
              }}
            />
            {err("server")}
          </Field>
          <Field label={t("endpoint.token")} htmlFor="notify-token">
            <SecretInput
              id="notify-token"
              value={values.token}
              keepsStored={!isCreate}
              again={needs === "token"}
              invalid={errors.token === true}
              onChange={(token) => {
                set({ token });
              }}
            />
            {err("token")}
          </Field>
        </div>
      )}
      {type === "webhook" && (
        <WebhookFields
          values={values}
          set={set}
          err={err}
          isCreate={isCreate}
          again={needs === "secrets"}
        />
      )}

      <Field label={t("endpoint.comment")} htmlFor="notify-comment">
        <Input
          id="notify-comment"
          value={values.comment}
          onChange={(e) => {
            set({ comment: e.target.value });
          }}
        />
      </Field>

      {stale && (
        <p role="alert" className="text-sm text-destructive">
          {t("endpoint.stale")}
        </p>
      )}
      {failure !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {failure}
        </p>
      )}
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button type="submit" disabled={save.isPending || stale}>
          {save.isPending
            ? t("common:saving")
            : isCreate
              ? t("common:add")
              : t("common:save")}
        </Button>
      </DialogFooter>
    </form>
  );
}

function Field({
  label,
  htmlFor,
  children,
  className,
}: {
  label: string;
  htmlFor: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={`space-y-1.5 ${className ?? ""}`.trimEnd()}>
      <Label htmlFor={htmlFor}>{label}</Label>
      {children}
    </div>
  );
}

/**
 * A write-only field. Never prefilled; on an edit its placeholder says the
 * stored value stays unless one is typed, and says to type it again where the
 * server will not keep it.
 */
function SecretInput({
  id,
  value,
  keepsStored,
  again,
  invalid,
  onChange,
}: {
  id: string;
  value: string;
  keepsStored: boolean;
  again: boolean;
  invalid: boolean;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  return (
    <Input
      id={id}
      type="password"
      // Browsers ignore "off" on a password field and offer the saved Nexara
      // login; "new-password" says this is no login field.
      autoComplete="new-password"
      value={value}
      placeholder={
        again
          ? t("endpoint.enterAgain")
          : keepsStored
            ? t("endpoint.unchanged")
            : undefined
      }
      aria-invalid={invalid || (again && value === "")}
      onChange={(e) => {
        onChange(e.target.value);
      }}
    />
  );
}

function MailFields({
  type,
  values,
  set,
  userIds,
  defaultAuthor,
  err,
  needsPassword,
  isCreate,
  hadAuth,
}: {
  type: "sendmail" | "smtp";
  values: EndpointValues;
  set: (patch: Partial<EndpointValues>) => void;
  userIds: readonly string[] | undefined;
  defaultAuthor: string;
  err: (code: EndpointErrorCode) => ReactNode;
  needsPassword: boolean;
  isCreate: boolean;
  hadAuth: boolean;
}) {
  const { t } = useTranslation("proxmox-notifications");
  return (
    <div className="space-y-3">
      {type === "smtp" && (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field label={t("endpoint.server")} htmlFor="notify-server">
            <Input
              id="notify-server"
              value={values.server}
              placeholder="mail.example.com"
              onChange={(e) => {
                set({ server: e.target.value });
              }}
            />
            {err("server")}
          </Field>
          <Field label={t("endpoint.encryption")} htmlFor="notify-mode">
            <select
              id="notify-mode"
              className={SELECT_CLASS}
              value={values.mode}
              onChange={(e) => {
                set({ mode: e.target.value as SmtpMode });
              }}
            >
              <option value="insecure">{t("endpoint.modeInsecure")}</option>
              <option value="starttls">STARTTLS</option>
              <option value="tls">TLS</option>
            </select>
          </Field>
          <Field label={t("endpoint.port")} htmlFor="notify-port">
            <Input
              id="notify-port"
              inputMode="numeric"
              value={values.port}
              placeholder={t("endpoint.portDefault", {
                port: SMTP_PORTS[values.mode],
              })}
              onChange={(e) => {
                set({ port: e.target.value });
              }}
            />
            {err("port")}
          </Field>
          <div className="flex items-end gap-2 pb-1.5">
            <Checkbox
              id="notify-auth"
              checked={values.authenticate}
              onCheckedChange={(v) => {
                set({ authenticate: v === true });
              }}
            />
            <Label htmlFor="notify-auth">{t("endpoint.authenticate")}</Label>
          </div>
          {values.authenticate && (
            <>
              <Field label={t("endpoint.username")} htmlFor="notify-username">
                <Input
                  id="notify-username"
                  autoComplete="off"
                  value={values.username}
                  onChange={(e) => {
                    set({ username: e.target.value });
                  }}
                />
                {err("username")}
              </Field>
              <Field label={t("endpoint.password")} htmlFor="notify-password">
                <SecretInput
                  id="notify-password"
                  value={values.password}
                  keepsStored={!isCreate && hadAuth}
                  again={needsPassword}
                  invalid={false}
                  onChange={(password) => {
                    set({ password });
                  }}
                />
                {err("password")}
              </Field>
            </>
          )}
          <Field
            label={t("endpoint.fromAddress")}
            htmlFor="notify-from"
            className="sm:col-span-2"
          >
            <Input
              id="notify-from"
              value={values.fromAddress}
              placeholder="user@example.com"
              onChange={(e) => {
                set({ fromAddress: e.target.value });
              }}
            />
            {err("fromAddress")}
          </Field>
        </div>
      )}
      <Field label={t("endpoint.recipientUsers")} htmlFor="notify-mailto-user">
        <Input
          id="notify-mailto-user"
          list="notify-user-ids"
          value={values.mailtoUser}
          onChange={(e) => {
            set({ mailtoUser: e.target.value });
          }}
        />
        {userIds !== undefined && (
          <datalist id="notify-user-ids">
            {userIds.map((id) => (
              <option key={id} value={id} />
            ))}
          </datalist>
        )}
        <p className="text-xs text-muted-foreground">
          {t("endpoint.recipientUsersHint")}
        </p>
      </Field>
      <Field label={t("endpoint.recipientAddresses")} htmlFor="notify-mailto">
        <Input
          id="notify-mailto"
          value={values.mailto}
          placeholder="user@example.com, ..."
          onChange={(e) => {
            set({ mailto: e.target.value });
          }}
        />
        {err("recipients")}
      </Field>
      <Field label={t("endpoint.author")} htmlFor="notify-author">
        <Input
          id="notify-author"
          value={values.author}
          placeholder={defaultAuthor}
          onChange={(e) => {
            set({ author: e.target.value });
          }}
        />
      </Field>
      {type === "sendmail" && (
        <Field label={t("endpoint.fromAddress")} htmlFor="notify-from">
          <Input
            id="notify-from"
            value={values.fromAddress}
            placeholder={t("endpoint.fromDefault")}
            onChange={(e) => {
              set({ fromAddress: e.target.value });
            }}
          />
        </Field>
      )}
    </div>
  );
}

function WebhookFields({
  values,
  set,
  err,
  isCreate,
  again,
}: {
  values: EndpointValues;
  set: (patch: Partial<EndpointValues>) => void;
  err: (code: EndpointErrorCode) => ReactNode;
  isCreate: boolean;
  /** The server will not keep the stored secrets: each is typed again. */
  again: boolean;
}) {
  const { t } = useTranslation("proxmox-notifications");
  const setHeader = (i: number, patch: { name?: string; value?: string }) => {
    set({
      headers: values.headers.map((h, j) => (j === i ? { ...h, ...patch } : h)),
    });
  };
  const setSecret = (i: number, patch: { name?: string; value?: string }) => {
    set({
      secrets: values.secrets.map((s, j) => (j === i ? { ...s, ...patch } : s)),
    });
  };
  return (
    <div className="space-y-3">
      <Field label={t("endpoint.methodUrl")} htmlFor="notify-url">
        <div className="flex gap-2">
          <select
            aria-label={t("endpoint.method")}
            className={`${SELECT_CLASS} w-24 shrink-0`}
            value={values.method}
            onChange={(e) => {
              set({ method: e.target.value as WebhookMethod });
            }}
          >
            <option value="post">POST</option>
            <option value="put">PUT</option>
            <option value="get">GET</option>
          </select>
          <Input
            id="notify-url"
            value={values.url}
            placeholder="https://example.com/hook"
            onChange={(e) => {
              set({ url: e.target.value });
            }}
          />
        </div>
        {err("url")}
      </Field>

      <PairList
        label={t("endpoint.headers")}
        addLabel={t("endpoint.addHeader")}
        rows={values.headers.map((h) => ({ ...h, stored: false }))}
        masked={false}
        isCreate={isCreate}
        again={false}
        onChange={setHeader}
        onRemove={(i) => {
          set({ headers: values.headers.filter((_, j) => j !== i) });
        }}
        onAdd={() => {
          set({ headers: [...values.headers, { name: "", value: "" }] });
        }}
      />

      <Field label={t("endpoint.body")} htmlFor="notify-body">
        <Textarea
          id="notify-body"
          rows={5}
          spellCheck={false}
          className="font-mono text-xs"
          value={values.body}
          onChange={(e) => {
            set({ body: e.target.value });
          }}
        />
      </Field>

      <PairList
        label={t("endpoint.secrets")}
        addLabel={t("endpoint.addSecret")}
        rows={values.secrets}
        masked
        isCreate={isCreate}
        again={again}
        onChange={setSecret}
        onRemove={(i) => {
          set({ secrets: values.secrets.filter((_, j) => j !== i) });
        }}
        onAdd={() => {
          set({
            secrets: [...values.secrets, { name: "", value: "", stored: false }],
          });
        }}
      />
      {err("pairs")}
      {err("secretValue")}
    </div>
  );
}

function PairList({
  label,
  addLabel,
  rows,
  masked,
  isCreate,
  again,
  onChange,
  onRemove,
  onAdd,
}: {
  label: string;
  addLabel: string;
  rows: { name: string; value: string; stored: boolean }[];
  /** Values are secrets: shown as dots, and an empty one of a stored row keeps it. */
  masked: boolean;
  isCreate: boolean;
  again: boolean;
  onChange: (i: number, patch: { name?: string; value?: string }) => void;
  onRemove: (i: number) => void;
  onAdd: () => void;
}) {
  const { t } = useTranslation("proxmox-notifications");
  return (
    <fieldset className="space-y-2">
      <legend className="text-sm font-medium">{label}</legend>
      {rows.map((row, i) => (
        <div key={i} className="flex items-center gap-2">
          <Input
            aria-label={t("endpoint.pairName", { list: label })}
            value={row.name}
            readOnly={row.stored}
            placeholder={t("endpoint.key")}
            onChange={(e) => {
              onChange(i, { name: e.target.value });
            }}
          />
          {masked ? (
            <Input
              aria-label={t("endpoint.pairValue", { name: row.name || label })}
              type="password"
              autoComplete="new-password"
              value={row.value}
              placeholder={
                row.stored && !isCreate
                  ? again
                    ? t("endpoint.enterAgain")
                    : t("endpoint.unchanged")
                  : t("endpoint.value")
              }
              aria-invalid={again && row.stored && row.value === ""}
              onChange={(e) => {
                onChange(i, { value: e.target.value });
              }}
            />
          ) : (
            <Input
              aria-label={t("endpoint.pairValue", { name: row.name || label })}
              value={row.value}
              placeholder={t("endpoint.value")}
              onChange={(e) => {
                onChange(i, { value: e.target.value });
              }}
            />
          )}
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="h-8 w-8 shrink-0 text-muted-foreground hover:text-destructive"
            aria-label={t("endpoint.removeRow", { name: row.name || label })}
            onClick={() => {
              onRemove(i);
            }}
          >
            <Trash2 className="h-4 w-4" />
          </Button>
        </div>
      ))}
      <Button type="button" variant="outline" size="sm" onClick={onAdd}>
        <Plus className="h-4 w-4" />
        {addLabel}
      </Button>
    </fieldset>
  );
}
