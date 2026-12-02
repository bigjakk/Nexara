import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  ChevronDown,
  ChevronRight,
  Download,
  File,
  Folder,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { DateTime } from "@/components/DateTime";
import { describeError } from "@/lib/api-error";
import { formatBytes } from "@/lib/format";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  useFileRestoreDownload,
  useFileRestoreList,
  type FileRestoreEntry,
  type FileRestoreSource,
} from "../api/file-restore-queries";

/** Proxmox's name for a pxar entry type (widget-toolkit Schema.js pxarFileTypes). */
const KNOWN_TYPES = ["b", "c", "d", "f", "h", "l", "p", "s", "v"];

/** An entry's path, which Proxmox sends in base64. */
function decodeFilepath(filepath: string): string {
  try {
    const bytes = Uint8Array.from(atob(filepath), (ch) => ch.charCodeAt(0));
    return new TextDecoder().decode(bytes);
  } catch {
    return filepath;
  }
}

/** Directories first, then by name, as Proxmox's tree. */
function sortEntries(entries: FileRestoreEntry[]): FileRestoreEntry[] {
  return [...entries].sort((a, b) => {
    const dirs = Number(b.type === "d") - Number(a.type === "d");
    return dirs !== 0 ? dirs : a.text.localeCompare(b.text);
  });
}

/**
 * Which of the top level's directories open at once: every one of a VM backup
 * (one archive per drive), or the one of a container's.
 */
function opensAtOnce(
  entries: FileRestoreEntry[],
  entry: FileRestoreEntry,
  isVM: boolean,
): boolean {
  return !entry.leaf && (isVM || entries.length === 1);
}

interface TreeProps {
  source: FileRestoreSource;
  isVM: boolean;
  selected: string | null;
  onSelect: (entry: FileRestoreEntry) => void;
}

interface DirRowsProps extends TreeProps {
  filepath: string;
  depth: number;
}

function MessageRow({ children }: { children: React.ReactNode }) {
  return (
    <TableRow>
      <TableCell colSpan={4} className="text-sm text-muted-foreground">
        {children}
      </TableCell>
    </TableRow>
  );
}

/** The rows of one directory, read when it is first shown. */
function DirRows({ filepath, depth, ...tree }: DirRowsProps) {
  const { t } = useTranslation("backup");
  const list = useFileRestoreList(tree.source, filepath, true);
  const root = filepath === "/";
  if (list.isError) {
    return (
      <MessageRow>
        <span role="alert" className="text-destructive">
          {describeError(list.error)}
        </span>
      </MessageRow>
    );
  }
  if (list.isPending) {
    return (
      <MessageRow>
        {list.failureCount > 0 ? (
          t("fileRestore.starting")
        ) : (
          <Skeleton className="h-4 w-40" />
        )}
      </MessageRow>
    );
  }
  if (list.data.length === 0) {
    return <MessageRow>{t("fileRestore.empty")}</MessageRow>;
  }
  return (
    <>
      {sortEntries(list.data).map((entry) => (
        <EntryRows
          key={entry.filepath}
          entry={entry}
          depth={depth}
          open={root && opensAtOnce(list.data, entry, tree.isVM)}
          {...tree}
        />
      ))}
    </>
  );
}

function EntryRows({
  entry,
  depth,
  open: initiallyOpen,
  ...tree
}: TreeProps & { entry: FileRestoreEntry; depth: number; open: boolean }) {
  const { t } = useTranslation("backup");
  const [open, setOpen] = useState(initiallyOpen);
  const isDir = !entry.leaf;
  const type = KNOWN_TYPES.includes(entry.type)
    ? t(`fileRestore.types.${entry.type}`)
    : t("fileRestore.types.unknown");
  return (
    <>
      <TableRow
        data-state={tree.selected === entry.filepath ? "selected" : undefined}
        className="cursor-pointer"
        onClick={() => {
          tree.onSelect(entry);
        }}
      >
        <TableCell>
          <div
            className="flex items-center gap-1"
            style={{ paddingLeft: `${String(depth * 16)}px` }}
          >
            {isDir ? (
              <Button
                variant="ghost"
                size="sm"
                className="h-6 w-6 p-0"
                aria-label={t(
                  open ? "fileRestore.collapse" : "fileRestore.expand",
                  {
                    name: entry.text,
                  },
                )}
                aria-expanded={open}
                onClick={(e) => {
                  e.stopPropagation();
                  setOpen(!open);
                }}
              >
                {open ? (
                  <ChevronDown className="h-4 w-4" />
                ) : (
                  <ChevronRight className="h-4 w-4" />
                )}
              </Button>
            ) : (
              <span className="inline-block w-6" />
            )}
            {isDir ? (
              <Folder className="h-4 w-4 shrink-0 text-muted-foreground" />
            ) : (
              <File className="h-4 w-4 shrink-0 text-muted-foreground" />
            )}
            <span className="break-all">{entry.text}</span>
          </div>
        </TableCell>
        <TableCell className="hidden text-right font-mono text-[12.5px] md:table-cell">
          {entry.size === undefined ? "" : formatBytes(entry.size)}
        </TableCell>
        <TableCell className="hidden md:table-cell">
          {entry.mtime === undefined ? null : (
            <DateTime value={entry.mtime * 1000} />
          )}
        </TableCell>
        <TableCell className="hidden md:table-cell">{type}</TableCell>
      </TableRow>
      {isDir && open && (
        <DirRows {...tree} filepath={entry.filepath} depth={depth + 1} />
      )}
    </>
  );
}

interface FileRestoreDialogProps {
  source: FileRestoreSource;
  /** The backup's name, for the title. */
  name: string;
  /** A VM backup, which opens every drive's archive at once. */
  isVM: boolean;
  onClose: () => void;
}

/** Browses the files of a PBS backup through Proxmox's file restore. */
export function FileRestoreDialog({
  source,
  name,
  isVM,
  onClose,
}: FileRestoreDialogProps) {
  const { t } = useTranslation("backup");
  const [selected, setSelected] = useState<FileRestoreEntry | null>(null);
  const download = useFileRestoreDownload(source);
  const send = (entry: FileRestoreEntry, tar: boolean) => {
    download.mutate({ entry, tar });
  };
  // Proxmox offers a download for files, hardlinks and directories only.
  const downloadable = selected !== null && "fhd".includes(selected.type);
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>{t("fileRestore.title", { name })}</DialogTitle>
          <DialogDescription>
            {isVM ? t("fileRestore.vmHint") : t("fileRestore.hint")}
          </DialogDescription>
        </DialogHeader>
        <div className="max-h-[55vh] overflow-auto rounded-md border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("fileRestore.name")}</TableHead>
                <TableHead className="hidden text-right md:table-cell">
                  {t("fileRestore.size")}
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("fileRestore.modified")}
                </TableHead>
                <TableHead className="hidden md:table-cell">
                  {t("fileRestore.type")}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <DirRows
                source={source}
                isVM={isVM}
                filepath="/"
                depth={0}
                selected={selected?.filepath ?? null}
                onSelect={setSelected}
              />
            </TableBody>
          </Table>
        </div>
        <p className="min-h-5 break-all text-sm text-muted-foreground">
          {selected
            ? t("fileRestore.selected", {
                path: decodeFilepath(selected.filepath),
              })
            : ""}
        </p>
        <DialogFooter>
          {selected?.type === "d" ? (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button disabled={download.isPending}>
                  <Download className="mr-1 h-4 w-4" />
                  {t("fileRestore.downloadAs")}
                  <ChevronDown className="ml-1 h-4 w-4" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem
                  onSelect={() => {
                    send(selected, false);
                  }}
                >
                  .zip
                </DropdownMenuItem>
                <DropdownMenuItem
                  onSelect={() => {
                    send(selected, true);
                  }}
                >
                  .tar.zst
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          ) : (
            <span
              className="inline-flex"
              title={
                selected && !downloadable
                  ? t("fileRestore.notDownloadable", {
                      type: t(
                        KNOWN_TYPES.includes(selected.type)
                          ? `fileRestore.types.${selected.type}`
                          : "fileRestore.types.unknown",
                      ),
                    })
                  : undefined
              }
            >
              <Button
                disabled={!downloadable || download.isPending}
                onClick={() => {
                  if (selected) send(selected, false);
                }}
              >
                <Download className="mr-1 h-4 w-4" />
                {t("fileRestore.download")}
              </Button>
            </span>
          )}
          <Button variant="outline" onClick={onClose}>
            {t("common:close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
