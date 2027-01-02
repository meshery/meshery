import React from 'react';
import { render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { DynamicFullScreenLoader } from './DynamicFullscreenLoader';

describe('DynamicFullScreenLoader', () => {
  let show: ReturnType<typeof vi.fn>;
  let hide: ReturnType<typeof vi.fn>;
  let setMessage: ReturnType<typeof vi.fn>;
  let resetMessage: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    show = vi.fn();
    hide = vi.fn();
    setMessage = vi.fn();
    resetMessage = vi.fn();
    window.Loader = { show, hide, setMessage, resetMessage };
  });

  afterEach(() => {
    delete window.Loader;
  });

  it('renders nothing while loading', () => {
    const { container } = render(
      <DynamicFullScreenLoader isLoading={true}>
        <div data-testid="children">should not show</div>
      </DynamicFullScreenLoader>,
    );

    expect(container.textContent).toBe('');
    expect(screen.queryByTestId('children')).not.toBeInTheDocument();
  });

  it('renders children when not loading', () => {
    render(
      <DynamicFullScreenLoader isLoading={false}>
        <div data-testid="children">Visible</div>
      </DynamicFullScreenLoader>,
    );

    expect(screen.getByTestId('children')).toHaveTextContent('Visible');
  });

  it('calls show and setMessage when loading with a message', () => {
    render(
      <DynamicFullScreenLoader isLoading={true} message="Working...">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    expect(show).toHaveBeenCalled();
    expect(setMessage).toHaveBeenCalledWith('Working...');
  });

  it('calls show and resetMessage when loading without a message', () => {
    render(
      <DynamicFullScreenLoader isLoading={true}>
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    expect(show).toHaveBeenCalled();
    expect(resetMessage).toHaveBeenCalled();
    expect(setMessage).not.toHaveBeenCalled();
  });

  it('calls hide and resetMessage when not loading', () => {
    render(
      <DynamicFullScreenLoader isLoading={false} message="x">
        <div>visible</div>
      </DynamicFullScreenLoader>,
    );

    expect(hide).toHaveBeenCalled();
    expect(resetMessage).toHaveBeenCalled();
  });

  it('calls hide and resetMessage when unmounted while loading', () => {
    const { unmount } = render(
      <DynamicFullScreenLoader isLoading={true} message="Loading extension...">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    resetMessage.mockClear();

    unmount();

    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
  });

  it('does not call hide when message updates while still loading', () => {
    const { rerender } = render(
      <DynamicFullScreenLoader isLoading={true} message="Step 1">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    resetMessage.mockClear();

    rerender(
      <DynamicFullScreenLoader isLoading={true} message="Step 2">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    expect(setMessage).toHaveBeenCalledWith('Step 2');
    expect(resetMessage).not.toHaveBeenCalled();
    expect(hide).not.toHaveBeenCalled();
  });

  it('does not call hide again on unmount after loading has finished', () => {
    const { rerender, unmount } = render(
      <DynamicFullScreenLoader isLoading={true} message="Step 1">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    rerender(
      <DynamicFullScreenLoader isLoading={false}>
        <div>visible</div>
      </DynamicFullScreenLoader>,
    );

    expect(hide).toHaveBeenCalledTimes(1);
    hide.mockClear();
    resetMessage.mockClear();

    unmount();

    expect(hide).not.toHaveBeenCalled();
    expect(resetMessage).not.toHaveBeenCalled();
  });

  it('keeps loader visible when one of two concurrent loaders unmounts, and hides when the second unmounts', () => {
    const first = render(
      <DynamicFullScreenLoader isLoading={true} message="First">
        <div>first</div>
      </DynamicFullScreenLoader>,
    );
    const second = render(
      <DynamicFullScreenLoader isLoading={true} message="Second">
        <div>second</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    resetMessage.mockClear();

    first.unmount();
    expect(hide).not.toHaveBeenCalled();
    expect(resetMessage).not.toHaveBeenCalled();

    second.unmount();
    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
  });

  it('restores the remaining active loader message when a concurrent loader finishes', () => {
    const first = render(
      <DynamicFullScreenLoader isLoading={true} message="First">
        <div>first</div>
      </DynamicFullScreenLoader>,
    );
    const second = render(
      <DynamicFullScreenLoader isLoading={true} message="Second">
        <div>second</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    setMessage.mockClear();
    resetMessage.mockClear();

    second.unmount();
    expect(hide).not.toHaveBeenCalled();
    expect(setMessage).toHaveBeenCalledWith('First');

    first.unmount();
    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
  });

  it('restores the most recently applied active loader message when a concurrent loader finishes', () => {
    const first = render(
      <DynamicFullScreenLoader isLoading={true} message="A">
        <div>first</div>
      </DynamicFullScreenLoader>,
    );
    const second = render(
      <DynamicFullScreenLoader isLoading={true} message="B">
        <div>second</div>
      </DynamicFullScreenLoader>,
    );
    const third = render(
      <DynamicFullScreenLoader isLoading={true} message="C">
        <div>third</div>
      </DynamicFullScreenLoader>,
    );

    first.rerender(
      <DynamicFullScreenLoader isLoading={true} message="A2">
        <div>first</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    setMessage.mockClear();
    resetMessage.mockClear();

    third.unmount();
    expect(hide).not.toHaveBeenCalled();
    expect(resetMessage).not.toHaveBeenCalled();
    expect(setMessage).toHaveBeenCalledWith('A2');

    setMessage.mockClear();
    first.unmount();
    expect(hide).not.toHaveBeenCalled();
    expect(resetMessage).not.toHaveBeenCalled();
    expect(setMessage).toHaveBeenCalledWith('B');

    second.unmount();
    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
  });

  it('releases the previous loader and tracks the new loader if window.Loader is replaced while loading', () => {
    const { rerender, unmount } = render(
      <DynamicFullScreenLoader isLoading={true} message="Step 1">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    const nextLoader = {
      show: vi.fn(),
      hide: vi.fn(),
      setMessage: vi.fn(),
      resetMessage: vi.fn(),
    };
    window.Loader = nextLoader;

    rerender(
      <DynamicFullScreenLoader isLoading={true} message="Step 2">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
    expect(nextLoader.show).toHaveBeenCalledTimes(1);
    expect(nextLoader.setMessage).toHaveBeenCalledWith('Step 2');

    unmount();
    expect(nextLoader.resetMessage).toHaveBeenCalledTimes(1);
    expect(nextLoader.hide).toHaveBeenCalledTimes(1);
  });

  it('releases the previous loader if window.Loader is removed mid-mount while loading', () => {
    const { rerender, unmount } = render(
      <DynamicFullScreenLoader isLoading={true} message="Step 1">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    resetMessage.mockClear();
    delete window.Loader;

    rerender(
      <DynamicFullScreenLoader isLoading={true} message="Step 2">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);

    hide.mockClear();
    resetMessage.mockClear();
    unmount();

    expect(resetMessage).not.toHaveBeenCalled();
    expect(hide).not.toHaveBeenCalled();
  });

  it('releases the previous loader and resets the replacement loader when loading finishes after swap', () => {
    const { rerender, unmount } = render(
      <DynamicFullScreenLoader isLoading={true} message="Step 1">
        <div>nope</div>
      </DynamicFullScreenLoader>,
    );

    const nextLoader = {
      show: vi.fn(),
      hide: vi.fn(),
      setMessage: vi.fn(),
      resetMessage: vi.fn(),
    };
    window.Loader = nextLoader;
    hide.mockClear();
    resetMessage.mockClear();

    rerender(
      <DynamicFullScreenLoader isLoading={false}>
        <div>visible</div>
      </DynamicFullScreenLoader>,
    );

    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
    expect(nextLoader.resetMessage).toHaveBeenCalledTimes(1);
    expect(nextLoader.hide).toHaveBeenCalledTimes(1);

    hide.mockClear();
    resetMessage.mockClear();
    nextLoader.hide.mockClear();
    nextLoader.resetMessage.mockClear();
    unmount();

    expect(resetMessage).not.toHaveBeenCalled();
    expect(hide).not.toHaveBeenCalled();
    expect(nextLoader.resetMessage).not.toHaveBeenCalled();
    expect(nextLoader.hide).not.toHaveBeenCalled();
  });

  it('keeps loader visible when one of two concurrent loaders finishes, and hides when the second finishes', () => {
    const first = render(
      <DynamicFullScreenLoader isLoading={true} message="First">
        <div>first</div>
      </DynamicFullScreenLoader>,
    );
    const second = render(
      <DynamicFullScreenLoader isLoading={true} message="Second">
        <div>second</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    resetMessage.mockClear();

    first.rerender(
      <DynamicFullScreenLoader isLoading={false}>
        <div>first</div>
      </DynamicFullScreenLoader>,
    );
    expect(hide).not.toHaveBeenCalled();
    expect(resetMessage).not.toHaveBeenCalled();

    second.rerender(
      <DynamicFullScreenLoader isLoading={false}>
        <div>second</div>
      </DynamicFullScreenLoader>,
    );
    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
  });

  it('does not hide an active loader when a sibling instance mounts with isLoading={false}', () => {
    const active = render(
      <DynamicFullScreenLoader isLoading={true} message="Loading">
        <div>active</div>
      </DynamicFullScreenLoader>,
    );

    hide.mockClear();
    resetMessage.mockClear();

    const idle = render(
      <DynamicFullScreenLoader isLoading={false}>
        <div>idle</div>
      </DynamicFullScreenLoader>,
    );

    expect(hide).not.toHaveBeenCalled();
    expect(resetMessage).not.toHaveBeenCalled();

    idle.unmount();
    expect(hide).not.toHaveBeenCalled();

    active.unmount();
    expect(resetMessage).toHaveBeenCalledTimes(1);
    expect(hide).toHaveBeenCalledTimes(1);
  });

  it('handles missing window.Loader gracefully', () => {
    delete window.Loader;
    expect(() =>
      render(
        <DynamicFullScreenLoader isLoading={false}>
          <div data-testid="children">Visible</div>
        </DynamicFullScreenLoader>,
      ),
    ).not.toThrow();

    expect(screen.getByTestId('children')).toHaveTextContent('Visible');
  });
});
