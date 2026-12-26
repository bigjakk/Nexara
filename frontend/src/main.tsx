import React from "react";
import ReactDOM from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import App from "./App";
import { crashReporting, watchForCrashes } from "./lib/crash-report";
import { queryClient } from "./lib/query-client";
import { useAuthStore } from "./stores/auth-store";
import "./lib/i18n"; // Initialize i18next before render
// The wdth entry carries both axes; the package root is weight-only under the
// same family name, so importing both would shadow the width axis.
import "@fontsource-variable/archivo/wdth.css";
import "./index.css";

// After a redeploy, an already-open tab may lazy-load route chunks whose
// hashed filenames no longer exist; Vite surfaces that as vite:preloadError.
// Reload once to pick up the new shell instead of dying on a blank route.
// The timestamp guard prevents a reload loop if the server keeps failing.
window.addEventListener("vite:preloadError", () => {
  // The sign-in page waits for no code: what failed was fetched ahead, and is
  // asked for again once it is needed. A reload would take what was typed.
  if (window.location.pathname === "/login") return;
  const key = "nexara-chunk-reload-at";
  const last = Number(sessionStorage.getItem(key) ?? "0");
  if (Date.now() - last < 30_000) return;
  sessionStorage.setItem(key, String(Date.now()));
  // Not prevented: the import must fail as what it is. Prevented, it resolves to
  // nothing, and React.lazy fails on that with an error that reads as a crash.
  window.location.reload();
});

// Initialize auth state — calls /auth/refresh against the HttpOnly cookie to
// validate the session before rendering anything that depends on auth.
watchForCrashes(useAuthStore.getState().initialize());

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("Root element not found");

ReactDOM.createRoot(rootEl, crashReporting).render(
  <React.StrictMode>
    <QueryClientProvider client={queryClient}>
      <App />
    </QueryClientProvider>
  </React.StrictMode>,
);
