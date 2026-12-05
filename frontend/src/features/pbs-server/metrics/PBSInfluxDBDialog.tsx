import { useState } from "react";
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
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { CheckField, Field, FieldGrid } from "@/components/page/Field";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { usePinnedRead } from "@/hooks/usePinnedRead";
import { describeError } from "@/lib/api-error";
import {
  usePBSMetricServer,
  useSavePBSMetricServer,
  type PBSInfluxHTTP,
  type PBSInfluxUDP,
  type PBSMetricBody,
  type PBSMetricKind,
} from "./pbs-metrics-queries";
import { joinHostPort, splitHostPort } from "./host-port";

/** What the form holds, as text: the boxes of PBS's InfluxDbEdit.js. */
interface Draft {
  name: string;
  url: string;
  host: string;
  port: string;
  enable: boolean;
  organization: string;
  bucket: string;
  token: string;
  clearToken: boolean;
  maxBodySize: string;
  mtu: string;
  comment: string;
}

const EMPTY: Draft = {
  name: "",
  url: "",
  host: "",
  port: "",
  enable: true,
  organization: "",
  bucket: "",
  token: "",
  clearToken: false,
  maxBodySize: "",
  mtu: "",
  comment: "",
};

function draftOf(
  kind: PBSMetricKind,
  server: PBSInfluxHTTP | PBSInfluxUDP,
): Draft {
  const base: Draft = {
    ...EMPTY,
    name: server.name,
    enable: server.enable,
    comment: server.comment ?? "",
  };
  if (kind === "influxdb-udp") {
    const udp = server as PBSInfluxUDP;
    return {
      ...base,
      ...splitHostPort(udp.host),
      mtu: udp.mtu === undefined ? "" : String(udp.mtu),
    };
  }
  const http = server as PBSInfluxHTTP;
  return {
    ...base,
    url: http.url,
    organization: http.organization ?? "",
    bucket: http.bucket ?? "",
    maxBodySize:
      http["max-body-size"] === undefined ? "" : String(http["max-body-size"]),
  };
}

/**
 * The body of a save: a create sends what is filled in; a change sends only
 * what differs from the read, clears an emptied optional setting with `delete`,
 * and sends the token only when one was typed (or `delete=token` when it is
 * to be removed). An untouched token is never sent.
 */
function bodyOf(
  kind: PBSMetricKind,
  draft: Draft,
  opened: Draft | null,
): PBSMetricBody {
  const body: PBSMetricBody = {};
  const clear: string[] = [];
  const text = (
    key: "comment" | "url" | "organization" | "bucket",
    now: string,
    was: string | undefined,
  ) => {
    if (opened !== null && now === (was ?? "")) return;
    if (now !== "") body[key] = now;
    else if (opened !== null) clear.push(key);
  };
  const number = (
    key: "max-body-size" | "mtu",
    now: string,
    was: string | undefined,
  ) => {
    if (opened !== null && now === (was ?? "")) return;
    if (now !== "" && !Number.isNaN(Number(now))) body[key] = Number(now);
    else if (opened !== null) clear.push(key);
  };
  if (opened === null || draft.enable !== opened.enable) {
    body.enable = draft.enable;
  }
  text("comment", draft.comment.trim(), opened?.comment);
  if (kind === "influxdb-http") {
    text("url", draft.url.trim(), opened?.url);
    text("organization", draft.organization.trim(), opened?.organization);
    text("bucket", draft.bucket.trim(), opened?.bucket);
    number("max-body-size", draft.maxBodySize.trim(), opened?.maxBodySize);
    if (draft.token !== "") body.token = draft.token;
    else if (draft.clearToken) clear.push("token");
  } else {
    const host = joinHostPort(draft.host.trim(), draft.port.trim());
    const was =
      opened === null ? undefined : joinHostPort(opened.host, opened.port);
    if (opened === null || host !== was) body.host = host;
    number("mtu", draft.mtu.trim(), opened?.mtu);
  }
  if (clear.length > 0) body.delete = clear;
  return body;
}

/**
 * PBS's InfluxDB window (config/MetricServerView.js, window/InfluxDbEdit.js):
 * HTTP takes Name, URL, Enabled, Organization, Bucket, Token, Batch Size and
 * Comment; UDP Name, Host, Port, Enabled, MTU and Comment, the host and port
 * joined in `host`. The token is write-only: an edit shows it as unchanged.
 */
export function PBSInfluxDBDialog({
  pbsId,
  kind,
  name,
  onClose,
}: {
  pbsId: string;
  kind: PBSMetricKind;
  /** The server edited; null adds one. */
  name: string | null;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-metrics");
  const title =
    kind === "influxdb-http" ? t("dialog.titleHttp") : t("dialog.titleUdp");
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>
            {name === null
              ? t("dialog.add", { type: title })
              : t("dialog.edit", { type: title, name })}
          </DialogTitle>
          <DialogDescription className="sr-only">{title}</DialogDescription>
        </DialogHeader>
        {name === null ? (
          <Form
            pbsId={pbsId}
            kind={kind}
            name={null}
            opened={null}
            saveToken={undefined}
            onClose={onClose}
          />
        ) : (
          <EditForm pbsId={pbsId} kind={kind} name={name} onClose={onClose} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function EditForm({
  pbsId,
  kind,
  name,
  onClose,
}: {
  pbsId: string;
  kind: PBSMetricKind;
  name: string;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-metrics");
  const read = usePBSMetricServer<PBSInfluxHTTP | PBSInfluxUDP>(
    pbsId,
    kind,
    name,
  );
  const { opened, generation } = usePinnedRead(read);
  if (read.isError && opened === null) {
    return (
      <>
        <p role="alert" className="text-sm text-destructive">
          {describeError(read.error)}
        </p>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {t("common:cancel")}
          </Button>
        </DialogFooter>
      </>
    );
  }
  if (opened === null) return <Skeleton className="h-40 w-full" />;
  return (
    <Form
      key={generation}
      pbsId={pbsId}
      kind={kind}
      name={name}
      opened={draftOf(kind, opened.server)}
      saveToken={opened.save_token}
      onClose={onClose}
    />
  );
}

function Form({
  pbsId,
  kind,
  name,
  opened,
  saveToken,
  onClose,
}: {
  pbsId: string;
  kind: PBSMetricKind;
  name: string | null;
  opened: Draft | null;
  saveToken: string | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation("pbs-metrics");
  const save = useSavePBSMetricServer(pbsId);
  const settle = useSaveOutcome();
  const [draft, setDraft] = useState<Draft>(opened ?? EMPTY);
  const [error, setError] = useState("");
  const creating = name === null;
  const set = <K extends keyof Draft>(key: K, value: Draft[K]) => {
    setDraft((d) => ({ ...d, [key]: value }));
  };
  const target = creating ? draft.name.trim() : name;
  const filled =
    kind === "influxdb-http"
      ? draft.url.trim() !== ""
      : draft.host.trim() !== "" && draft.port.trim() !== "";
  // The stored token goes only to the URL it was saved for: a new URL takes it entered again.
  const urlMoved =
    !creating &&
    kind === "influxdb-http" &&
    opened !== null &&
    draft.url.trim() !== opened.url;
  const needsToken = urlMoved && draft.token === "" && !draft.clearToken;
  const valid = target !== "" && filled && !needsToken;

  const onSave = () => {
    const body = bodyOf(kind, draft, opened);
    if (!creating && Object.keys(body).length === 0) {
      onClose();
      return;
    }
    if (saveToken !== undefined) body.save_token = saveToken;
    setError("");
    settle(save.mutateAsync({ kind, name: target, create: creating, body }), {
      action: t("dialog.saving", { name: target }),
      onSuccess: onClose,
      onError: (err) => {
        setError(describeError(err) || t("dialog.saveFailed"));
      },
    });
  };

  return (
    <>
      <FieldGrid>
        <Field label={t("fields.name")} htmlFor="pbs-metric-name">
          <Input
            id="pbs-metric-name"
            value={draft.name}
            disabled={!creating}
            maxLength={32}
            autoComplete="off"
            onChange={(e) => {
              set("name", e.target.value);
            }}
          />
        </Field>
        <CheckField
          id="pbs-metric-enable"
          label={t("fields.enabled")}
          hint={t("fields.enabledHint")}
          checked={draft.enable}
          onCheckedChange={(v) => {
            set("enable", v);
          }}
          className="sm:pt-6"
        />
        {kind === "influxdb-http" ? (
          <>
            <Field
              label={t("fields.url")}
              htmlFor="pbs-metric-url"
              className="sm:col-span-2"
            >
              <Input
                id="pbs-metric-url"
                value={draft.url}
                placeholder="https://192.0.2.10:8086"
                autoComplete="off"
                onChange={(e) => {
                  set("url", e.target.value);
                }}
              />
            </Field>
            <Field label={t("fields.organization")} htmlFor="pbs-metric-org">
              <Input
                id="pbs-metric-org"
                value={draft.organization}
                placeholder="proxmox"
                maxLength={32}
                onChange={(e) => {
                  set("organization", e.target.value);
                }}
              />
            </Field>
            <Field label={t("fields.bucket")} htmlFor="pbs-metric-bucket">
              <Input
                id="pbs-metric-bucket"
                value={draft.bucket}
                placeholder="proxmox"
                maxLength={32}
                onChange={(e) => {
                  set("bucket", e.target.value);
                }}
              />
            </Field>
            <Field
              label={t("fields.token")}
              htmlFor="pbs-metric-token"
              hint={
                creating
                  ? undefined
                  : urlMoved
                    ? t("fields.tokenRequired")
                    : t("fields.tokenHint")
              }
            >
              <Input
                id="pbs-metric-token"
                type="password"
                autoComplete="new-password"
                value={draft.token}
                placeholder={creating ? "" : t("fields.unchanged")}
                onChange={(e) => {
                  set("token", e.target.value);
                }}
              />
            </Field>
            <Field label={t("fields.batchSize")} htmlFor="pbs-metric-batch">
              <Input
                id="pbs-metric-batch"
                type="number"
                min={0}
                value={draft.maxBodySize}
                placeholder="25000000"
                onChange={(e) => {
                  set("maxBodySize", e.target.value);
                }}
              />
            </Field>
            {!creating && (
              <CheckField
                id="pbs-metric-clear-token"
                label={t("fields.clearToken")}
                checked={draft.clearToken}
                disabled={draft.token !== ""}
                onCheckedChange={(v) => {
                  set("clearToken", v);
                }}
                className="sm:col-span-2"
              />
            )}
          </>
        ) : (
          <>
            <Field label={t("fields.host")} htmlFor="pbs-metric-host">
              <Input
                id="pbs-metric-host"
                value={draft.host}
                placeholder="192.0.2.10"
                autoComplete="off"
                onChange={(e) => {
                  set("host", e.target.value);
                }}
              />
            </Field>
            <Field label={t("fields.port")} htmlFor="pbs-metric-port">
              <Input
                id="pbs-metric-port"
                type="number"
                min={1}
                max={65535}
                value={draft.port}
                placeholder="8089"
                onChange={(e) => {
                  set("port", e.target.value);
                }}
              />
            </Field>
            <Field label={t("fields.mtu")} htmlFor="pbs-metric-mtu">
              <Input
                id="pbs-metric-mtu"
                type="number"
                min={0}
                value={draft.mtu}
                placeholder="1500"
                onChange={(e) => {
                  set("mtu", e.target.value);
                }}
              />
            </Field>
          </>
        )}
        <Field
          label={t("fields.comment")}
          htmlFor="pbs-metric-comment"
          className="sm:col-span-2"
        >
          <Input
            id="pbs-metric-comment"
            value={draft.comment}
            maxLength={128}
            onChange={(e) => {
              set("comment", e.target.value);
            }}
          />
        </Field>
      </FieldGrid>
      {error !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <DialogFooter>
        <Button variant="outline" onClick={onClose}>
          {t("common:cancel")}
        </Button>
        <Button disabled={!valid || save.isPending} onClick={onSave}>
          {save.isPending ? t("dialog.working") : t("common:save")}
        </Button>
      </DialogFooter>
    </>
  );
}
