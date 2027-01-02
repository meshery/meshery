// RIS (ESC c) resets the terminal, including scrollback, the cursor line, and
// the modes a full-screen program leaves set. Written as output rather than
// called as a method, so it stays in order with output that is still queued.
export const RESET_TERMINAL = Uint8Array.of(0x1b, 0x63);
