import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { useTranslation } from "react-i18next";
import type RFB from "@novnc/novnc";
import {
  Camera,
  ChevronDown,
  ClipboardPaste,
  Command,
  Keyboard,
  KeyboardOff,
  Move,
  RectangleHorizontal,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useMediaQuery } from "@/hooks/useIsMobile";
import { cn } from "@/lib/utils";
import {
  KEYBOARD_PADDING,
  keyboardEdit,
  typeTextIntoVnc,
} from "../lib/vnc-keys";

// X11 keysyms
const XK = {
  Control_L: 0xffe3,
  Alt_L: 0xffe9,
  F1: 0xffbe,
  Tab: 0xff09,
  Print: 0xff61,
  Sys_Req: 0xff15,
  F4: 0xffc1,
} as const;

/**
 * Keys an on-screen keyboard sends as keys rather than text, by their name:
 * each key's name is also its physical code, which noVNC needs.
 */
const XK_BACKSPACE = 0xff08;
const NAMED_KEYS: Record<string, number> = {
  Enter: 0xff0d,
  Backspace: XK_BACKSPACE,
  Tab: 0xff09,
  Escape: 0xff1b,
  Delete: 0xffff,
  Home: 0xff50,
  End: 0xff57,
  PageUp: 0xff55,
  PageDown: 0xff56,
  ArrowLeft: 0xff51,
  ArrowUp: 0xff52,
  ArrowRight: 0xff53,
  ArrowDown: 0xff54,
};

const XK_F1 = 0xffbe;

/** Modifiers held with a key from a hardware keyboard, sent along with it. */
const MODIFIERS = [
  ["ctrlKey", 0xffe3, "ControlLeft"],
  ["altKey", 0xffe9, "AltLeft"],
  ["metaKey", 0xffeb, "MetaLeft"],
  ["shiftKey", 0xffe1, "ShiftLeft"],
] as const;

/**
 * A full-screen console keeps its height within this while the on-screen
 * keyboard is up (`max-h-[var(--console-visible-height)]`), so the keyboard
 * does not cover the guest's screen. Unset, it limits nothing.
 */
const VISIBLE_HEIGHT = "--console-visible-height";

function sendKeyCombo(rfb: RFB, keysyms: number[]) {
  for (const k of keysyms) rfb.sendKey(k, null, true);
  for (const k of [...keysyms].reverse()) rfb.sendKey(k, null, false);
}

/** How many distinct dropped characters to name in the paste warning. */
const MAX_LISTED_UNMAPPED = 8;

/**
 * Characters with no glyph of their own: control codes, format characters,
 * every kind of space (a non-breaking space pasted out of a web page is the
 * common case), and lone combining marks — printing one raw would show
 * nothing, or graft an accent onto the surrounding label text.
 */
const NO_GLYPH = /^[\p{C}\p{Z}\p{M}]$/u;

/** Renderable label for a dropped character. */
function describeChar(ch: string): string {
  if (!NO_GLYPH.test(ch)) return ch;
  const cp = ch.codePointAt(0) ?? 0;
  return `U+${cp.toString(16).toUpperCase().padStart(4, "0")}`;
}

interface ConsoleInputControlsProps {
  /** The connected display; null while there is none. */
  rfb: RFB | null;
  /** Names the screenshot's file. */
  name: string;
  /** Each control's button: the bar it sits in decides its size. */
  className: string;
  /** The word beside each icon: shown where that bar has the room. */
  wordClassName: string;
}

/**
 * What a VNC console does in the browser alone: keys a keyboard cannot send,
 * paste, a screenshot, scale or resize, and on a touch screen the device's own
 * keyboard. Nothing here calls the API, so the staff toolbar and the portal's
 * console share it.
 */
export function ConsoleInputControls({
  rfb,
  name,
  className,
  wordClassName,
}: ConsoleInputControlsProps) {
  const { t } = useTranslation("console");
  // Taken from the display: the staff window unmounts these controls while
  // it is minimized, and its display keeps the mode through that.
  const [scaleMode, setScaleMode] = useState<"scale" | "resize">(() =>
    rfb?.resizeSession ? "resize" : "scale",
  );
  const [pasteOpen, setPasteOpen] = useState(false);
  const pasteRef = useRef<HTMLTextAreaElement>(null);
  // Set by Send: the paste dialog then closes back to the console, to go on
  // typing into the guest, not to the Paste button that opened it.
  const pasteSent = useRef(false);
  // A touch screen has no keyboard of its own to type into the display with:
  // a hidden field brings up the device's, as noVNC's own app does. Only where
  // touch is the main pointer: a touchscreen laptop has a keyboard.
  const touch = useMediaQuery("(pointer: coarse)");
  const keyboardRef = useRef<HTMLTextAreaElement>(null);
  const [keyboardShown, setKeyboardShown] = useState(false);
  const typed = useRef(KEYBOARD_PADDING);

  // The mode outlives a reconnect: each new display takes it.
  useEffect(() => {
    if (rfb === null) return;
    rfb.scaleViewport = scaleMode === "scale";
    rfb.resizeSession = scaleMode === "resize";
  }, [rfb, scaleMode]);

  // A tap on the screen gives the display focus, which would close the
  // keyboard: not while it is up.
  useEffect(() => {
    if (rfb === null || !keyboardShown) return;
    rfb.focusOnClick = false;
    return () => {
      rfb.focusOnClick = true;
    };
  }, [rfb, keyboardShown]);

  // What the keyboard leaves of the screen, for the full-screen consoles.
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!keyboardShown || !viewport) return;
    const root = document.documentElement;
    const update = () => {
      root.style.setProperty(VISIBLE_HEIGHT, `${String(viewport.height)}px`);
    };
    // Android's Back puts the keyboard away and leaves the field focused: the
    // screen whole again after the keyboard covered it means it is down. Armed
    // by a resize only, so the refill's blur and refocus, during which the
    // keyboard may dip, cannot trip it.
    let covered = false;
    const onResize = () => {
      update();
      if (viewport.height < window.innerHeight * 0.85) covered = true;
      else if (covered && viewport.height > window.innerHeight * 0.95) {
        keyboardRef.current?.blur();
      }
    };
    update();
    viewport.addEventListener("resize", onResize);
    return () => {
      viewport.removeEventListener("resize", onResize);
      root.style.removeProperty(VISIBLE_HEIGHT);
    };
  }, [keyboardShown]);

  /**
   * Reports what a US layout could not type, rather than dropping it
   * silently. The keyboard's warnings share one toast, replaced as they come.
   */
  function warnUnmapped(unmapped: string[], id?: string) {
    if (unmapped.length === 0) return;
    const distinct = [...new Set(unmapped)];
    const listed = distinct
      .slice(0, MAX_LISTED_UNMAPPED)
      .map(describeChar)
      .join(" ");
    const more = distinct.length > MAX_LISTED_UNMAPPED ? " …" : "";
    toast.warning(
      t("vncToolbar.lengthCharacterSCouldNot", {
        length: String(unmapped.length),
      }),
      {
        ...(id === undefined ? {} : { id }),
        description: t("vncToolbar.notAvailableOnAUS", { listed, more }),
      },
    );
  }

  function handleSendPaste() {
    const text = pasteRef.current?.value;
    if (text && rfb) {
      // Partial success is the right outcome here: everything on a US layout
      // is typed, and the rest is reported rather than vanishing silently.
      warnUnmapped(typeTextIntoVnc(rfb, text));
    }
    pasteSent.current = true;
    setPasteOpen(false);
  }

  function toggleKeyboard() {
    const field = keyboardRef.current;
    if (field === null) return;
    if (keyboardShown) {
      field.blur();
      return;
    }
    field.focus();
    field.setSelectionRange(field.value.length, field.value.length);
  }

  // Keys with names (Enter, Backspace, the arrows, F1–F12) and shortcuts
  // from a hardware keyboard (Ctrl+C) go to the display as keys, never into
  // the field, where Ctrl+A would select it all. Text does not: it reaches the
  // field and is read in handleTyped, the one way a phone reliably reports it.
  function handleKeyboardKey(event: React.KeyboardEvent<HTMLTextAreaElement>) {
    if (event.nativeEvent.isComposing) return;
    const fn = /^F([1-9]|1[0-2])$/.exec(event.key);
    const named =
      NAMED_KEYS[event.key] ??
      (fn === null ? undefined : XK_F1 + Number(fn[1]) - 1);
    const shortcut =
      (event.ctrlKey || event.altKey || event.metaKey) &&
      !event.getModifierState("AltGraph") &&
      event.key.length === 1;
    if (named === undefined && !shortcut) return;
    event.preventDefault();
    if (rfb === null) return;
    const keysym = named ?? event.key.charCodeAt(0);
    // A named key's name is its physical code too.
    const code = named === undefined ? event.code || null : event.key;
    const held = MODIFIERS.filter(([flag]) => event[flag]);
    for (const [, sym, mod] of held) rfb.sendKey(sym, mod, true);
    rfb.sendKey(keysym, code, true);
    rfb.sendKey(keysym, code, false);
    for (const [, sym, mod] of held.reverse()) rfb.sendKey(sym, mod, false);
  }

  function handleTyped(event: React.ChangeEvent<HTMLTextAreaElement>) {
    const field = event.currentTarget;
    const { backspaces, text } = keyboardEdit(typed.current, field.value);
    if (rfb !== null) {
      for (let i = 0; i < backspaces; i++) {
        rfb.sendKey(XK_BACKSPACE, "Backspace", true);
        rfb.sendKey(XK_BACKSPACE, "Backspace", false);
      }
      if (text !== "") {
        warnUnmapped(typeTextIntoVnc(rfb, text), "console-keyboard");
      }
    }
    // Kept within bounds, and never empty: a phone sends no Backspace from
    // an empty field. Android notices a refill only after a refocus.
    if (field.value.length > 2 * KEYBOARD_PADDING.length) {
      field.value = KEYBOARD_PADDING;
    } else if (field.value.length === 0) {
      field.value = KEYBOARD_PADDING;
      field.blur();
      setTimeout(() => {
        field.focus();
      }, 0);
    }
    typed.current = field.value;
  }

  function handleScreenshot() {
    if (rfb === null) return;
    const link = document.createElement("a");
    const stem = name.trim().replace(/[^a-zA-Z0-9-_]/g, "_");
    const time = new Date().toISOString().slice(0, 19);
    link.download = `${["console", stem, time].filter(Boolean).join("-")}.png`;
    link.href = rfb.toDataURL("image/png");
    link.click();
  }

  const keyboardLabel = keyboardShown
    ? t("vncToolbar.hideKeyboard")
    : t("vncToolbar.showKeyboard");

  return (
    <>
      {/* The device's own keyboard, on a touch screen */}
      {touch && (
        <span className="relative shrink-0">
          <Button
            variant="ghost"
            size="sm"
            aria-label={keyboardLabel}
            aria-pressed={keyboardShown}
            title={keyboardLabel}
            className={cn(className, keyboardShown && "bg-accent")}
            // Not a focus of its own: the field keeps it, so a second tap
            // hides the keyboard rather than closing and reopening it.
            onMouseDown={(event) => {
              event.preventDefault();
            }}
            onClick={toggleKeyboard}
          >
            {keyboardShown ? (
              <KeyboardOff className="h-3.5 w-3.5" />
            ) : (
              <Keyboard className="h-3.5 w-3.5" />
            )}
            <span className={wordClassName}>{t("vncToolbar.keyboard")}</span>
          </Button>
          {/* Seen by nobody: 16px, or iOS zooms the page when it takes focus. */}
          <textarea
            ref={keyboardRef}
            aria-hidden="true"
            tabIndex={-1}
            autoCapitalize="off"
            autoComplete="off"
            autoCorrect="off"
            spellCheck={false}
            defaultValue={KEYBOARD_PADDING}
            className="pointer-events-none absolute top-0 left-0 h-px w-px resize-none overflow-hidden border-0 bg-transparent p-0 text-base text-transparent caret-transparent opacity-0"
            onFocus={() => {
              setKeyboardShown(true);
            }}
            onBlur={(event) => {
              // Nothing typed (a password at a login prompt) stays behind.
              event.currentTarget.value = KEYBOARD_PADDING;
              typed.current = KEYBOARD_PADDING;
              setKeyboardShown(false);
            }}
            onKeyDown={handleKeyboardKey}
            onChange={handleTyped}
          />
        </span>
      )}

      {/* Keyboard macros */}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="sm"
            aria-label={t("vncToolbar.keys")}
            title={t("vncToolbar.sendKeys")}
            className={className}
          >
            <Command className="h-3.5 w-3.5" />
            <span className={wordClassName}>{t("vncToolbar.keys")}</span>
            <ChevronDown className="h-3 w-3 opacity-60" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="max-h-72 overflow-y-auto">
          <DropdownMenuItem
            onClick={() => {
              rfb?.sendCtrlAltDel();
            }}
          >
            {t("vncToolbar.ctrlAltDel")}
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          {Array.from({ length: 12 }, (_, i) => i + 1).map((n) => (
            <DropdownMenuItem
              key={`f${String(n)}`}
              onClick={() => {
                if (rfb)
                  sendKeyCombo(rfb, [XK.Control_L, XK.Alt_L, XK.F1 + n - 1]);
              }}
            >
              {t("vncToolbar.ctrlAltFN", { n: String(n) })}
            </DropdownMenuItem>
          ))}
          <DropdownMenuSeparator />
          <DropdownMenuItem
            onClick={() => {
              if (rfb) sendKeyCombo(rfb, [XK.Alt_L, XK.Tab]);
            }}
          >
            {t("vncToolbar.altTab")}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => {
              if (rfb) sendKeyCombo(rfb, [XK.Alt_L, XK.F4]);
            }}
          >
            {t("vncToolbar.altF4")}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => {
              if (rfb) rfb.sendKey(XK.Print, null, true);
              rfb?.sendKey(XK.Print, null, false);
            }}
          >
            {t("vncToolbar.printScreen")}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => {
              if (rfb) sendKeyCombo(rfb, [XK.Alt_L, XK.Sys_Req]);
            }}
          >
            {t("vncToolbar.sysRq")}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      {/* Paste */}
      <Button
        variant="ghost"
        size="sm"
        aria-label={t("vncToolbar.pasteTextIntoConsole")}
        title={t("vncToolbar.pasteTextIntoConsole")}
        className={className}
        onClick={() => {
          setPasteOpen(true);
        }}
      >
        <ClipboardPaste className="h-3.5 w-3.5" />
        <span className={wordClassName}>{t("vncToolbar.paste")}</span>
      </Button>

      {/* Screenshot */}
      <Button
        variant="ghost"
        size="sm"
        aria-label={t("vncToolbar.screenshot")}
        title={t("vncToolbar.screenshot")}
        className={className}
        onClick={handleScreenshot}
      >
        <Camera className="h-3.5 w-3.5" />
        <span className={wordClassName}>{t("vncToolbar.screenshot")}</span>
      </Button>

      {/* Scale toggle */}
      <Button
        variant="ghost"
        size="sm"
        onClick={() => {
          setScaleMode((m) => (m === "scale" ? "resize" : "scale"));
        }}
        aria-label={
          scaleMode === "scale" ? t("vncToolbar.scale") : t("vncToolbar.resize")
        }
        title={
          scaleMode === "scale"
            ? t("vncToolbar.switchToResizeMode")
            : t("vncToolbar.switchToScaleMode")
        }
        className={className}
      >
        {scaleMode === "scale" ? (
          <RectangleHorizontal className="h-3.5 w-3.5" />
        ) : (
          <Move className="h-3.5 w-3.5" />
        )}
        <span className={wordClassName}>
          {scaleMode === "scale"
            ? t("vncToolbar.scale")
            : t("vncToolbar.resize")}
        </span>
      </Button>

      {/* Paste dialog: it portals itself, so it lays out nothing here. */}
      <Dialog open={pasteOpen} onOpenChange={setPasteOpen}>
        <DialogContent
          className="max-w-sm"
          onCloseAutoFocus={(event) => {
            // As the dialog closes, not in Send: while it is open its focus
            // trap takes focus straight back from the console.
            const sent = pasteSent.current;
            pasteSent.current = false;
            if (!sent || rfb === null) return;
            event.preventDefault();
            rfb.focus();
          }}
        >
          <DialogHeader>
            <DialogTitle>{t("vncToolbar.pasteIntoConsole")}</DialogTitle>
          </DialogHeader>
          <div className="space-y-3">
            <p className="text-sm text-muted-foreground">
              {t("vncToolbar.pasteYourTextBelowThen")}
            </p>
            <textarea
              ref={pasteRef}
              placeholder={t("vncToolbar.ctrlVToPasteHere")}
              className="h-24 w-full rounded-md border bg-background px-3 py-2 text-sm focus:outline-hidden focus:ring-1 focus:ring-ring"
              autoFocus
            />
            <div className="flex justify-end gap-2">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  setPasteOpen(false);
                }}
              >
                {t("vncToolbar.cancel")}
              </Button>
              <Button size="sm" onClick={handleSendPaste}>
                {t("vncToolbar.send")}
              </Button>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
