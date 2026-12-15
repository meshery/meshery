import React from 'react';
import { describe, expect, it, vi, afterEach } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import ConsoleShell from '../ConsoleShell';
const baseProps = {
    open: true,
    minimized: false,
    mode: 'floating',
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
        const { unmount } = render(<ConsoleShell {...baseProps}>
        <div>content</div>
      </ConsoleShell>);
        const title = screen.getByText('Consoles');
        fireEvent.pointerDown(title, { clientX: 100, clientY: 100 });
        const addedPointerCalls = addSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        expect(addedPointerCalls.map(([type]) => type)).toEqual([
            'pointermove',
            'pointerup',
            'pointercancel',
        ]);
        unmount();
        const removedPointerCalls = removeSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        expect(removedPointerCalls.map(([type]) => type)).toEqual([
            'pointermove',
            'pointerup',
            'pointercancel',
        ]);
        removedPointerCalls.forEach(([type, handler], idx) => {
            expect(type).toBe(addedPointerCalls[idx][0]);
            expect(handler).toBe(addedPointerCalls[idx][1]);
        });
    });
    it('removes window pointer listeners when minimized or closed mid-drag', () => {
        const addSpy = vi.spyOn(window, 'addEventListener');
        const removeSpy = vi.spyOn(window, 'removeEventListener');
        const { rerender } = render(<ConsoleShell {...baseProps}>
        <div>content</div>
      </ConsoleShell>);
        fireEvent.pointerDown(screen.getByText('Consoles'), { clientX: 50, clientY: 50 });
        const addedOnFirstDrag = addSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        rerender(<ConsoleShell {...baseProps} minimized>
        <div>content</div>
      </ConsoleShell>);
        const removedOnMinimizeCalls = removeSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        const removedOnMinimize = removedOnMinimizeCalls.map(([type]) => type);
        expect(removedOnMinimize).toEqual(['pointermove', 'pointerup', 'pointercancel']);
        removedOnMinimizeCalls.forEach(([, handler], idx) => {
            expect(handler).toBe(addedOnFirstDrag[idx][1]);
        });
        removeSpy.mockClear();
        addSpy.mockClear();
        rerender(<ConsoleShell {...baseProps} minimized={false}>
        <div>content</div>
      </ConsoleShell>);
        fireEvent.pointerDown(screen.getByText('Consoles'), { clientX: 60, clientY: 60 });
        const addedOnSecondDrag = addSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        rerender(<ConsoleShell {...baseProps} open={false}>
        <div>content</div>
      </ConsoleShell>);
        const removedOnCloseCalls = removeSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        const removedOnClose = removedOnCloseCalls.map(([type]) => type);
        expect(removedOnClose).toEqual(['pointermove', 'pointerup', 'pointercancel']);
        removedOnCloseCalls.forEach(([, handler], idx) => {
            expect(handler).toBe(addedOnSecondDrag[idx][1]);
        });
    });
    it('cleans up previous window pointer listeners if a new drag starts before pointerup', () => {
        const addSpy = vi.spyOn(window, 'addEventListener');
        const removeSpy = vi.spyOn(window, 'removeEventListener');
        render(<ConsoleShell {...baseProps}>
        <div>content</div>
      </ConsoleShell>);
        const title = screen.getByText('Consoles');
        fireEvent.pointerDown(title, { clientX: 10, clientY: 10 });
        const firstAdded = addSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        expect(firstAdded.filter(([type]) => type === 'pointermove')).toHaveLength(1);
        fireEvent.pointerDown(title, { clientX: 20, clientY: 20 });
        const secondAdded = addSpy.mock.calls.filter(([type]) => type.startsWith('pointer')).slice(3);
        const firstRemoved = removeSpy.mock.calls.filter(([type]) => type.startsWith('pointer'));
        expect(firstRemoved.map(([type]) => type)).toEqual([
            'pointermove',
            'pointerup',
            'pointercancel',
        ]);
        firstRemoved.forEach(([, handler], idx) => {
            expect(handler).toBe(firstAdded[idx][1]);
        });
        fireEvent(window, new Event('pointerup'));
        const secondRemoved = removeSpy.mock.calls
            .filter(([type]) => type.startsWith('pointer'))
            .slice(3);
        expect(secondRemoved.map(([type]) => type)).toEqual([
            'pointermove',
            'pointerup',
            'pointercancel',
        ]);
        secondRemoved.forEach(([, handler], idx) => {
            expect(handler).toBe(secondAdded[idx][1]);
        });
    });
});
