import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FormatId } from './index';

const ID = '3f0d5f0e-1111-2222-3333-444455556666';

// Browsers only expose navigator.clipboard over HTTPS or on localhost.
describe('FormatId copy button without navigator.clipboard', () => {
  const originalClipboard = Object.getOwnPropertyDescriptor(window.navigator, 'clipboard');
  const originalExecCommand = Object.getOwnPropertyDescriptor(document, 'execCommand');
  let copiedText: string | undefined;

  const stubBrowserCopy = (succeeds: boolean) =>
    Object.defineProperty(document, 'execCommand', {
      configurable: true,
      value: vi.fn(() => {
        const textarea = document.querySelector('textarea');
        // Browsers focus the selected textarea, which blurs the copy button; jsdom does not.
        textarea?.focus();
        copiedText = textarea?.value;
        return succeeds;
      }),
    });

  const restore = (target: object, key: string, original?: PropertyDescriptor) => {
    if (original) Object.defineProperty(target, key, original);
    else Reflect.deleteProperty(target, key);
  };

  beforeEach(() => {
    copiedText = undefined;
    Object.defineProperty(window.navigator, 'clipboard', { configurable: true, value: undefined });
  });

  afterEach(() => {
    restore(window.navigator, 'clipboard', originalClipboard);
    restore(document, 'execCommand', originalExecCommand);
  });

  const clickCopy = () => {
    render(
      <SistentThemeProvider initialMode="light">
        <FormatId id={ID} />
      </SistentThemeProvider>,
    );
    const button = screen.getByRole('button');
    fireEvent.mouseOver(button);
    act(() => button.focus());
    fireEvent.click(button);
  };

  it('copies the full id and says so', async () => {
    stubBrowserCopy(true);
    clickCopy();

    expect(await screen.findByText('Copied!')).toBeVisible();
    expect(copiedText).toBe(ID);
  });

  it('does not say Copied! when the browser refuses the copy', async () => {
    stubBrowserCopy(false);
    clickCopy();

    await waitFor(() => expect(copiedText).toBe(ID));
    await waitFor(() => expect(document.querySelector('textarea')).toBeNull());
    expect(screen.queryByText('Copied!')).toBeNull();
  });
});
