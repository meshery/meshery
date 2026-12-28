import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';
import { copyTextToClipboard } from '@/utils/clipboard';
import { ConnectionActionMenu } from './ConnectionActionMenu';

const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
const originalExecCommand = document.execCommand;

afterEach(() => {
  if (originalClipboard) Object.defineProperty(navigator, 'clipboard', originalClipboard);
  else delete (navigator as { clipboard?: unknown }).clipboard;
  document.execCommand = originalExecCommand;
});

// Mirrors ConnectionTable: closing the menu unmounts it.
function Harness({ onCopyLink }: { onCopyLink: (container?: HTMLElement) => Promise<void> }) {
  const [open, setOpen] = React.useState(true);
  return (
    <SistentThemeProvider>
      {open && (
        <ConnectionActionMenu
          anchorEl={document.body}
          open={open}
          onClose={() => setOpen(false)}
          onCopyLink={onCopyLink}
        />
      )}
    </SistentThemeProvider>
  );
}

// ConnectionTable keeps the menu mounted and toggles `open`.
function MountedHarness({
  onCopyLink,
  onClose,
}: {
  onCopyLink: (container?: HTMLElement) => Promise<void>;
  onClose: () => void;
}) {
  const [open, setOpen] = React.useState(true);
  return (
    <SistentThemeProvider>
      <button type="button" onClick={() => setOpen(true)}>
        reopen
      </button>
      <ConnectionActionMenu
        anchorEl={document.body}
        open={open}
        onClose={() => {
          onClose();
          setOpen(false);
        }}
        onCopyLink={onCopyLink}
      />
    </SistentThemeProvider>
  );
}

describe('ConnectionActionMenu copy link', () => {
  it('does not close a menu opened again while an earlier copy was pending', async () => {
    let finishCopy: () => void = () => {};
    const onCopyLink = vi.fn(() => new Promise<void>((resolve) => (finishCopy = resolve)));
    const onClose = vi.fn();
    render(<MountedHarness onCopyLink={onCopyLink} onClose={onClose} />);

    fireEvent.click(screen.getByText('Copy link'));
    fireEvent.keyDown(screen.getByRole('presentation'), { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByText('reopen'));

    // The pending copy from the first opening finishes while the menu is open again.
    await act(async () => finishCopy());
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('stays open until the copy has finished', async () => {
    let finishCopy: () => void = () => {};
    const onCopyLink = vi.fn(() => new Promise<void>((resolve) => (finishCopy = resolve)));
    render(<Harness onCopyLink={onCopyLink} />);

    fireEvent.click(screen.getByText('Copy link'));
    expect(onCopyLink).toHaveBeenCalledTimes(1);
    expect(screen.getByText('Copy link')).toBeInTheDocument();

    await act(async () => finishCopy());
    await waitFor(() => expect(screen.queryByText('Copy link')).toBeNull());
  });

  it('runs the fallback inside the open menu when the Clipboard API rejects later', async () => {
    Object.defineProperty(navigator, 'clipboard', {
      value: {
        writeText: () =>
          new Promise((_, reject) => setTimeout(() => reject(new Error('denied')), 0)),
      },
      configurable: true,
    });
    const placements: boolean[] = [];
    document.execCommand = vi.fn(() => {
      const textarea = document.querySelector('textarea')!;
      placements.push(textarea.closest('.MuiPopover-paper') !== null);
      return true;
    });

    render(<Harness onCopyLink={(container) => copyTextToClipboard('link', container)} />);
    fireEvent.click(screen.getByText('Copy link'));

    await waitFor(() => expect(screen.queryByText('Copy link')).toBeNull());
    expect(placements).toEqual([true]);
  });
});
