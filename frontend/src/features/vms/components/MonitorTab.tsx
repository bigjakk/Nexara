import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { describeError } from "@/lib/api-error";
import { useMonitorCommand } from "../api/monitor-queries";
import {
  outputLines,
  pushHistory,
  trimTranscript,
  type MonitorEntry,
} from "../lib/monitor-transcript";

/**
 * A VM's Monitor tab: a command line to the QEMU monitor and what it printed,
 * as Proxmox's Monitor tab has it. ↑ and ↓ walk the last 20 commands. Which
 * commands run is the server's: help and info with console:vm, the others
 * with manage:cluster too, and root-only ones not at all.
 */
export function MonitorTab({
  clusterId,
  vmId,
}: {
  clusterId: string;
  vmId: string;
}) {
  const { t } = useTranslation("vms");
  const run = useMonitorCommand(clusterId, vmId);
  const [entries, setEntries] = useState<MonitorEntry[]>([]);
  const [history, setHistory] = useState<string[]>([]);
  const [position, setPosition] = useState(-1);
  const [line, setLine] = useState("");
  const log = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (log.current) log.current.scrollTop = log.current.scrollHeight;
  }, [entries]);

  async function submit() {
    const command = line;
    if (command.trim() === "") return;
    setLine("");
    setPosition(-1);
    setHistory((h) => pushHistory(h, command));
    setEntries((e) => trimTranscript([...e, { command, lines: [] }]));
    let done: Partial<MonitorEntry>;
    try {
      done = { lines: outputLines((await run.mutateAsync(command)).output) };
    } catch (error) {
      done = { lines: [describeError(error)], failed: true };
    }
    // The last entry is the one just sent: one command runs at a time.
    setEntries((e) =>
      e.map((x, i) => (i === e.length - 1 ? { ...x, ...done } : x)),
    );
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === "Enter") {
      event.preventDefault();
      if (!run.isPending) void submit();
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      if (position + 1 < history.length) {
        setLine(history[position + 1] ?? "");
        setPosition(position + 1);
      }
    } else if (event.key === "ArrowDown") {
      event.preventDefault();
      if (position >= 0) {
        setLine(position > 0 ? (history[position - 1] ?? "") : "");
        setPosition(position - 1);
      }
    }
  }

  return (
    <Card>
      <CardContent className="space-y-3 pt-6">
        <p className="text-sm text-muted-foreground">{t("monitor.hint")}</p>
        <div
          ref={log}
          role="log"
          aria-label={t("monitor.output")}
          className="h-96 overflow-auto rounded-md border bg-muted/30 p-3 font-mono text-xs"
        >
          <pre className="whitespace-pre-wrap break-words">
            {t("monitor.greeting")}
            {entries.map((entry, i) => (
              <span
                key={i}
                className={entry.failed ? "text-destructive" : undefined}
              >
                {"\n# "}
                {entry.command}
                {entry.lines.map((l) => `\n${l}`).join("")}
              </span>
            ))}
          </pre>
        </div>
        <Input
          value={line}
          onChange={(event) => {
            setLine(event.target.value);
          }}
          onKeyDown={onKeyDown}
          autoFocus
          aria-label={t("monitor.command")}
          placeholder={t("monitor.placeholder")}
          className="font-mono"
          autoComplete="off"
          spellCheck={false}
        />
      </CardContent>
    </Card>
  );
}
