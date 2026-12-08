import { useEffect, useRef } from "react";
import { useAppSelector } from "../../../redux/hooks.ts";

/**
 * Keeps the keyboard-selected Explorer card/tile visible inside its container
 * whenever `keyboardNav.seq` advances via ArrowUp/ArrowDown/j/k.
 */
export const useKeyboardScrollIntoView = (
  containerRef: React.RefObject<HTMLElement | null | undefined>,
  fmIndex: number,
) => {
  const keyboardNav = useAppSelector((state) => state.fileManager[fmIndex]?.keyboardNav);
  const lastSeqRef = useRef<number>(0);

  useEffect(() => {
    if (!keyboardNav || keyboardNav.seq === lastSeqRef.current) {
      return;
    }
    lastSeqRef.current = keyboardNav.seq;

    const root = containerRef.current;
    if (!root) {
      return;
    }

    const items = root.querySelectorAll<HTMLElement>("[data-file-path]");
    for (let i = 0; i < items.length; i++) {
      if (items[i].getAttribute("data-file-path") === keyboardNav.path) {
        items[i].scrollIntoView({ block: "nearest", inline: "nearest" });
        break;
      }
    }
  }, [containerRef, keyboardNav]);
};
