import { useEffect, useState } from "react";
import {
  DEFAULT_KEYBINDINGS,
  KEYBINDINGS_CHANGED_EVENT,
  KEYBINDINGS_STORAGE_KEY,
  type KeybindingMap,
  readKeybindings,
} from "../util/keybindings.ts";

export function useKeybindings(): KeybindingMap {
  const [bindings, setBindings] = useState<KeybindingMap>(() =>
    typeof window !== "undefined" ? readKeybindings() : DEFAULT_KEYBINDINGS,
  );

  useEffect(() => {
    if (typeof window === "undefined") return;
    const sync = () => {
      setBindings(readKeybindings());
    };
    const onStorage = (e: StorageEvent) => {
      if (!e.key || e.key === KEYBINDINGS_STORAGE_KEY) {
        sync();
      }
    };
    window.addEventListener(KEYBINDINGS_CHANGED_EVENT, sync);
    window.addEventListener("storage", onStorage);
    return () => {
      window.removeEventListener(KEYBINDINGS_CHANGED_EVENT, sync);
      window.removeEventListener("storage", onStorage);
    };
  }, []);

  return bindings;
}
