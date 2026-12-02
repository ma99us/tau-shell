export const claudeShiftEnterCSIu = "\x1b[13;2u";

// Claude Code expects modified Enter as CSI-u; plain Enter remains the default submit key.
export function claudeModifiedEnterInput(event: Pick<globalThis.KeyboardEvent, "type" | "key" | "shiftKey" | "ctrlKey" | "altKey" | "metaKey">, tool: string): string | null {
  if (tool !== "claude-code") return null;
  if (event.key !== "Enter" || !event.shiftKey || event.ctrlKey || event.altKey || event.metaKey) return null;
  // xterm invokes keydown/keypress/keyup; send input only once.
  return event.type === "keydown" ? claudeShiftEnterCSIu : "";
}
