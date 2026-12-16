import { useCallback, useEffect, useState } from "react";

/**
 * Fullscreen for the whole document, not the console alone: menus, dialogs and
 * toasts render into body, and would vanish behind a fullscreen element that
 * is not their ancestor. Unsupported (iPhone, Safari before 16.4): no button.
 */
export function useDocumentFullscreen() {
  const [active, setActive] = useState(() =>
    Boolean(document.fullscreenElement),
  );
  useEffect(() => {
    function onChange() {
      setActive(Boolean(document.fullscreenElement));
    }
    document.addEventListener("fullscreenchange", onChange);
    return () => {
      document.removeEventListener("fullscreenchange", onChange);
    };
  }, []);
  const toggle = useCallback(() => {
    const change = document.fullscreenElement
      ? document.exitFullscreen()
      : document.documentElement.requestFullscreen();
    change.catch(() => {
      // Refused (no user activation, or a permissions policy): nothing changed.
    });
  }, []);
  // Absent, not false, where there is no unprefixed API.
  const supported =
    (document as { fullscreenEnabled?: boolean }).fullscreenEnabled === true;
  return { supported, active, toggle };
}
