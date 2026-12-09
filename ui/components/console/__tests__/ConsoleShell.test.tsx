import React from 'react';
import { describe, expect, it, vi, afterEach } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import ConsoleShell from '../ConsoleShell';

const baseProps = {
  open: true,
  minimized: false,
  mode: 'floating' as const,
  onModeChange: vi.fn(),
  onMinimize: vi.fn(),
  onClose: vi.fn(),
  title: 'Consoles',
};

afterEach(() => {
  vi.restoreAllMocks();
});

describe('ConsoleShell', () => {
  it('removes window pointer listeners when unmounted during a drag', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const removeSpy = vi.spyOn(window, 'removeEventListener');

    const { unmount } = render(
      <ConsoleShell {...baseProps}>
        <div>content</div>
      </ConsoleShell>,
    );

    const title = screen.getByText('Consoles');
    fireEvent.pointerDown(title, { clientX: 100, clientY: 100 });

    const addedPointerEvents = addSpy.mock.calls
      .map(([type]) => type)
      .filter((type) => type.startsWith('pointer'));
    expect(addedPointerEvents).toEqual(['pointermove', 'pointerup', 'pointercancel']);

    unmount();

    const removedPointerEvents = removeSpy.mock.calls
      .map(([type]) => type)
      .filter((type) => type.startsWith('pointer'));
    expect(removedPointerEvents).toEqual(['pointermove', 'pointerup', 'pointercancel']);
  });

  it('removes window pointer listeners when minimized or closed mid-drag', () => {
    const removeSpy = vi.spyOn(window, 'removeEventListener');

    const { rerender } = render(
      <ConsoleShell {...baseProps}>
        <div>content</div>
      </ConsoleShell>,
    );

    fireEvent.pointerDown(screen.getByText('Consoles'), { clientX: 50, clientY: 50 });

    rerender(
      <ConsoleShell {...baseProps} minimized>
        <div>content</div>
      </ConsoleShell>,
    );

    const removedOnMinimize = removeSpy.mock.calls
      .map(([type]) => type)
      .filter((type) => type.startsWith('pointer'));
    expect(removedOnMinimize).toEqual(['pointermove', 'pointerup', 'pointercancel']);

    removeSpy.mockClear();

    rerender(
      <ConsoleShell {...baseProps} minimized={false}>
        <div>content</div>
      </ConsoleShell>,
    );

    fireEvent.pointerDown(screen.getByText('Consoles'), { clientX: 60, clientY: 60 });

    rerender(
      <ConsoleShell {...baseProps} open={false}>
        <div>content</div>
      </ConsoleShell>,
    );

    const removedOnClose = removeSpy.mock.calls
      .map(([type]) => type)
      .filter((type) => type.startsWith('pointer'));
    expect(removedOnClose).toEqual(['pointermove', 'pointerup', 'pointercancel']);
  });

  it('cleans up previous window pointer listeners if a new drag starts before pointerup', () => {
    const addSpy = vi.spyOn(window, 'addEventListener');
    const removeSpy = vi.spyOn(window, 'removeEventListener');

    render(
      <ConsoleShell {...baseProps}>
        <div>content</div>
      </ConsoleShell>,
    );

    const title = screen.getByText('Consoles');
    fireEvent.pointerDown(title, { clientX: 10, clientY: 10 });
    expect(addSpy.mock.calls.filter(([type]) => type === 'pointermove')).toHaveLength(1);

    fireEvent.pointerDown(title, { clientX: 20, clientY: 20 });
    expect(removeSpy.mock.calls.filter(([type]) => type === 'pointermove')).toHaveLength(1);
    expect(removeSpy.mock.calls.filter(([type]) => type === 'pointerup')).toHaveLength(1);
    expect(removeSpy.mock.calls.filter(([type]) => type === 'pointercancel')).toHaveLength(1);

    fireEvent(window, new Event('pointerup'));
    expect(removeSpy.mock.calls.filter(([type]) => type === 'pointermove')).toHaveLength(2);
  });
});
