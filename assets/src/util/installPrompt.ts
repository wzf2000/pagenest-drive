import { useSyncExternalStore } from "react";

interface InstallPrompt extends Event {
  prompt(): Promise<unknown>;
}

let pending: InstallPrompt | null = null;
const listeners = new Set<() => void>();

function setPending(event: InstallPrompt | null) {
  pending = event;
  listeners.forEach((listener) => listener());
}

window.addEventListener("beforeinstallprompt", (event) => {
  event.preventDefault();
  setPending(event as InstallPrompt);
});
window.addEventListener("appinstalled", () => setPending(null));

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useInstallPrompt() {
  return useSyncExternalStore(subscribe, () => pending);
}

export async function requestInstall(prompt: InstallPrompt) {
  setPending(null);
  await prompt.prompt();
}
