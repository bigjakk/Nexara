import { useState } from "react";
import { useTranslation } from "react-i18next";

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
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";

const MAX_DESCRIPTION = 200;

interface TakeSnapshotDialogProps {
  open: boolean;
  /** "Include memory" is offered only where the machine allows it. */
  memoryOffered: boolean;
  busy: boolean;
  onClose: () => void;
  onTake: (description: string, memory: boolean) => void;
}

export function TakeSnapshotDialog({
  open,
  memoryOffered,
  busy,
  onClose,
  onTake,
}: TakeSnapshotDialogProps) {
  const { t } = useTranslation("portal");
  const [description, setDescription] = useState("");
  const [memory, setMemory] = useState(false);
  const close = () => {
    setDescription("");
    setMemory(false);
    onClose();
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) close();
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("snapshots.takeTitle")}</DialogTitle>
          <DialogDescription>
            {t("snapshots.takeDescription")}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label htmlFor="portal-snapshot-description">
              {t("snapshots.descriptionLabel")}
            </Label>
            <Textarea
              id="portal-snapshot-description"
              rows={2}
              maxLength={MAX_DESCRIPTION}
              value={description}
              onChange={(e) => {
                setDescription(e.target.value);
              }}
            />
            <p className="text-xs text-muted-foreground">
              {t("snapshots.descriptionMax")}
            </p>
          </div>
          {memoryOffered && (
            <div className="flex items-start gap-2">
              <Checkbox
                id="portal-snapshot-memory"
                checked={memory}
                onCheckedChange={(c) => {
                  setMemory(c === true);
                }}
              />
              <div className="space-y-0.5">
                <Label htmlFor="portal-snapshot-memory">
                  {t("snapshots.includeMemory")}
                </Label>
                <p className="text-xs text-muted-foreground">
                  {t("snapshots.includeMemoryHint")}
                </p>
              </div>
            </div>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={close}>
            {t("snapshots.cancel")}
          </Button>
          <Button
            disabled={busy}
            onClick={() => {
              onTake(description.trim(), memoryOffered && memory);
              setDescription("");
              setMemory(false);
            }}
          >
            {t("snapshots.takeConfirm")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
