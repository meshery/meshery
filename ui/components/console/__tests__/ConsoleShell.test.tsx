import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import ConsoleShell from '../ConsoleShell';

const POINTER_EVENTS = new Set(['pointermove', 'pointerup', 'pointercancel']);

function renderShell() {
  return render(
    <ConsoleShell
      open
      minimized={false}
      mode="floating"
      onModeChange={vi.fn()}
      onMinimize={vi.fn()}
      onClose={vi.fn()}
      title="Test Console"
    >
      <div>Body</div>
    </ConsoleShell>,
  );
}

describe('ConsoleShell pointer listener cleanup', () => {
  it('removes window pointer listeners when unmounted mid-drag', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const removeSpy = vi.spyOn(window, 'removeEventListener');

    try {
      const { unmount } = renderShell();

      fireEvent.pointerDown(screen.getByText('Test Console'), { clientX: 10, clientY: 10 });

      const added = addSpy.mock.calls.filter(([type]) => POINTER_EVENTS.has(type));
      expect(added.map(([type]) => type)).toEqual(['pointermove', 'pointerup', 'pointercancel']);

      unmount();

      const removed = removeSpy.mock.calls.filter(([type]) => POINTER_EVENTS.has(type));
      expect(removed).toEqual(added);
    } finally {
      addSpy.mockRestore();
      removeSpy.mockRestore();
    }
  });

  it('stops the first drag tracker when a second drag starts', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const removeSpy = vi.spyOn(window, 'removeEventListener');

    try {
      const { unmount } = renderShell();
      const header = screen.getByText('Test Console');

      fireEvent.pointerDown(header, { clientX: 10, clientY: 10 });
      const firstBatch = addSpy.mock.calls.filter(([type]) => POINTER_EVENTS.has(type));
      expect(firstBatch).toHaveLength(3);

      fireEvent.pointerDown(header, { clientX: 20, clientY: 20 });
      const removedAfterSecondStart = removeSpy.mock.calls.filter(([type]) =>
        POINTER_EVENTS.has(type),
      );
      expect(removedAfterSecondStart).toEqual(firstBatch);

      unmount();
    } finally {
      addSpy.mockRestore();
      removeSpy.mockRestore();
    }
  });
});
