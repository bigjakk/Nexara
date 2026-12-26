// Whether this browser has shown the staff app, which a customer's never does:
// App.tsx then fetches its code before it is needed. It says so of the browser,
// not of who is signed in, and stays when they sign out.
const STORAGE_KEY = "nexara-staff-app";

export function hasShownStaffApp(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) !== null;
  } catch {
    return false;
  }
}

export function noteStaffAppShown(): void {
  try {
    localStorage.setItem(STORAGE_KEY, "1");
  } catch {
    // Storage full or blocked: the code is then fetched when it is needed.
  }
}
