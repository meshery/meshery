/**
 * Copy text to the clipboard, rejecting when nothing could be copied.
 *
 * `navigator.clipboard` only exists in secure contexts, and Meshery UI is often
 * served over plain HTTP, so fall back to copying from a temporary textarea.
 *
 * @param text - The text to copy.
 * @param container - Where to put the temporary textarea. Inside a dialog, pass an
 * element of that dialog: its focus trap pulls focus off anything outside it,
 * which leaves the copy with nothing selected.
 */
export async function copyTextToClipboard(
  text: string,
  container: HTMLElement = document.body,
): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    return;
  } catch {
    // Missing or refused: try the textarea below.
  }

  const previouslyFocused = document.activeElement as HTMLElement | null;
  const textarea = document.createElement('textarea');
  textarea.value = text;
  container.appendChild(textarea);
  try {
    textarea.select();
    if (!document.execCommand('copy')) {
      throw new Error('execCommand copy returned false');
    }
  } finally {
    textarea.remove();
    previouslyFocused?.focus();
  }
}
