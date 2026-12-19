import type { ReactElement } from "react";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { animateByDataState, endAnimation } from "@/test/presence-animations";

import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
} from "./alert-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from "./dialog";
import { Sheet, SheetContent, SheetDescription, SheetTitle } from "./sheet";

interface Kind {
  kind: string;
  role: "dialog" | "alertdialog";
  modal: (open: boolean) => ReactElement;
}

// Each wrapper, opened and closed by state.
const KINDS: readonly Kind[] = [
  {
    kind: "Dialog",
    role: "dialog",
    modal: (open) => (
      <Dialog open={open}>
        <DialogContent>
          <DialogTitle>Edit linux01</DialogTitle>
          <DialogDescription>Change its settings.</DialogDescription>
        </DialogContent>
      </Dialog>
    ),
  },
  {
    kind: "AlertDialog",
    role: "alertdialog",
    modal: (open) => (
      <AlertDialog open={open}>
        <AlertDialogContent>
          <AlertDialogTitle>Hand over linux01?</AlertDialogTitle>
          <AlertDialogDescription>It goes to its owner.</AlertDialogDescription>
        </AlertDialogContent>
      </AlertDialog>
    ),
  },
  {
    kind: "Sheet",
    role: "dialog",
    modal: (open) => (
      <Sheet open={open}>
        <SheetContent>
          <SheetTitle>Navigation</SheetTitle>
          <SheetDescription>Pages and resources.</SheetDescription>
        </SheetContent>
      </Sheet>
    ),
  },
];

function overlay(): Element | null {
  return document.querySelector(".fixed.inset-0[data-state]");
}

describe("a dialog opened again while it closes", () => {
  // Overlay and content are siblings in <body> at one z-index, so the later is
  // on top. The overlay's exit animation ends first (150 ms against 200, a
  // Sheet's 300); an overlay mounted in that gap went in after the content,
  // which opened again under it, greyed out and out of reach of every click.
  it.each(KINDS)(
    "$kind keeps its overlay under its content",
    ({ role, modal }) => {
      const restore = animateByDataState();
      try {
        const { rerender } = render(modal(true));
        const content = screen.getByRole(role);
        rerender(modal(false));
        const closing = overlay();
        if (closing === null) throw new Error("no overlay");
        endAnimation(closing);
        expect(overlay()).toBeNull();
        expect(content).toBeInTheDocument();

        rerender(modal(true));

        const reopened = overlay();
        if (reopened === null) throw new Error("no overlay");
        const layers = [...document.body.children];
        expect(layers.indexOf(reopened)).toBeLessThan(layers.indexOf(content));
      } finally {
        restore();
      }
    },
  );
});
