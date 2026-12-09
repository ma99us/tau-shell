import { RefObject, useEffect, useRef } from "react";

export type DismissOptions = {
  // Also close when the window loses focus (for example, on Alt+Tab).
  blur?: boolean;
  // Also close when the window is resized, for menus placed at a fixed point.
  resize?: boolean;
};

// Closes a menu or popover on a pointer press outside ref, on Escape, and,
// when asked, on window blur or resize. The listeners exist only while enabled.
export function useDismiss(ref: RefObject<HTMLElement | null>, onClose: () => void, enabled = true, { blur = false, resize = false }: DismissOptions = {}) {
  const latest = useRef(onClose);
  latest.current = onClose;
  useEffect(() => {
    if (!enabled) return;
    const close = () => latest.current();
    const onPointer = (event: PointerEvent) => {
      if (!(event.target instanceof Node && ref.current?.contains(event.target))) close();
    };
    const onKey = (event: KeyboardEvent) => { if (event.key === "Escape") close(); };
    window.addEventListener("pointerdown", onPointer, true);
    window.addEventListener("keydown", onKey);
    if (blur) window.addEventListener("blur", close);
    if (resize) window.addEventListener("resize", close);
    return () => {
      window.removeEventListener("pointerdown", onPointer, true);
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("blur", close);
      window.removeEventListener("resize", close);
    };
  }, [ref, enabled, blur, resize]);
}
