import { useSyncExternalStore } from "react";

// "Show technical details": for people who want logs and details open without an extra tap.
// Kept per browser, like the theme.
const KEY = "orchestrator.technical";
const listeners = new Set<() => void>();
let value = read();

function read(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

export function setTechnical(on: boolean) {
  value = on;
  try {
    localStorage.setItem(KEY, on ? "1" : "0");
  } catch {
    /* keep the choice for this visit only */
  }
  listeners.forEach((l) => l());
}

export function useTechnical(): boolean {
  return useSyncExternalStore(
    (l) => (listeners.add(l), () => void listeners.delete(l)),
    () => value,
  );
}
