import { create } from "zustand";

// The accounts that dismissed the recommendation to turn on two-factor
// authentication in this browser, by user id (useTwoFactorRecommendation).
// Kept across sign-outs: the dismissal is that account's standing choice.

interface TwoFactorTipState {
  dismissed: string[];
  dismiss: (userId: string) => void;
}

const STORAGE_KEY = "nexara-2fa-tip-dismissed";

function loadStored(): string[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw === null) return [];
    const parsed: unknown = JSON.parse(raw);
    return Array.isArray(parsed)
      ? parsed.filter((x): x is string => typeof x === "string")
      : [];
  } catch {
    return [];
  }
}

export const useTwoFactorTipStore = create<TwoFactorTipState>()((set) => ({
  dismissed: loadStored(),
  dismiss: (userId) => {
    set((s) => {
      if (s.dismissed.includes(userId)) return s;
      const next = [...s.dismissed, userId];
      try {
        localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
      } catch {
        // ignore quota / private-mode errors
      }
      return { dismissed: next };
    });
  },
}));
