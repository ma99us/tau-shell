export const claudeShiftEnterCSIu = "\x1b[13;2u";

// Ctrl+Enter is TauShell's queue shortcut and never reaches the harness: if the typed
// prompt cannot be read, passing it through would let the harness submit it instead.
export function isQueueShortcut(event: Pick<globalThis.KeyboardEvent, "key" | "shiftKey" | "ctrlKey" | "altKey" | "metaKey">): boolean {
  return event.key === "Enter" && event.ctrlKey && !event.shiftKey && !event.altKey && !event.metaKey;
}

// Claude Code expects modified Enter as CSI-u; plain Enter remains the default submit key.
export function claudeModifiedEnterInput(event: Pick<globalThis.KeyboardEvent, "type" | "key" | "shiftKey" | "ctrlKey" | "altKey" | "metaKey">, tool: string): string | null {
  if (tool !== "claude-code") return null;
  if (event.key !== "Enter" || !event.shiftKey || event.ctrlKey || event.altKey || event.metaKey) return null;
  // xterm invokes keydown/keypress/keyup; send input only once.
  return event.type === "keydown" ? claudeShiftEnterCSIu : "";
}

// An image-only clipboard has no text: Wails then reports Windows error 0, which is not a failure.
const isEmptyClipboardError = (error: unknown) => /operation completed successfully/i.test(error instanceof Error ? error.message : String(error));

export type ClipboardAccess = { readText: () => Promise<string>; hasImage: () => Promise<boolean> };

// Ctrl+V: text is pasted as before. With an image and no text, the harness's own
// image-paste key is sent (Alt+V for Claude Code) so the harness reads the image itself.
export async function pasteFromClipboard(clipboard: ClipboardAccess, imageInput: string | undefined, paste: (text: string) => void, input: (data: string) => void): Promise<void> {
  let text = "";
  try {
    text = (await clipboard.readText()) ?? "";
  } catch (error) {
    if (!isEmptyClipboardError(error)) throw error;
  }
  if (text) paste(text);
  else if (imageInput && await clipboard.hasImage()) input(imageInput);
}

// Browser paste event without text (right-click Paste) for a harness with an image-paste key:
// send the image key, or xterm's own empty paste when there is no image.
export async function finishImagePaste(clipboard: Pick<ClipboardAccess, "hasImage">, imageInput: string, paste: (text: string) => void, input: (data: string) => void): Promise<void> {
  if (await clipboard.hasImage()) input(imageInput);
  else paste("");
}