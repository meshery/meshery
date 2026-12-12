import React from 'react';
import { render, screen, act } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const rjsfFormMock = vi.fn();
const errorHandlerMock = vi.fn();

vi.mock('../../ErrorHandling', () => ({
  default: () => errorHandlerMock,
}));

vi.mock('../helpers', () => ({
  buildUiSchema: () => ({ 'ui:order': [] }),
}));

vi.mock('./helper', () => ({
  getRefinedJsonSchema: (schema: any) => ({ ...schema, _refined: true }),
}));

vi.mock('./RJSF', () => ({
  default: (props: any) => {
    rjsfFormMock(props);
    return (
      <div
        data-testid="rjsf-form"
        data-is-loading={String(props.isLoading)}
        data-live-validate={String(props.liveValidate)}
      />
    );
  },
}));

import RJSFWrapper from './RJSF_wrapper';

describe('RJSFWrapper', () => {
  beforeEach(() => {
    rjsfFormMock.mockClear();
    errorHandlerMock.mockClear();
  });

  it('renders the RJSF form initially as loading', () => {
    render(
      <RJSFWrapper
        jsonSchema={{ type: 'object', properties: {} }}
        formData={{}}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByTestId('rjsf-form')).toHaveAttribute('data-is-loading', 'true');
  });

  it('forwards live-validate from props', () => {
    render(
      <RJSFWrapper
        jsonSchema={{ type: 'object', properties: {} }}
        formData={{}}
        liveValidate={false}
      />,
    );
    expect(screen.getByTestId('rjsf-form')).toHaveAttribute('data-live-validate', 'false');
  });

  it('wraps the form with RJSFWrapperComponent when provided', () => {
    const Wrapper = ({ children }: any) => <div data-testid="custom-wrapper">{children}</div>;
    render(
      <RJSFWrapper
        jsonSchema={{ type: 'object', properties: {} }}
        formData={{}}
        onChange={vi.fn()}
        RJSFWrapperComponent={Wrapper as any}
      />,
    );
    expect(screen.getByTestId('custom-wrapper')).toBeInTheDocument();
  });

  it('calls onChange after the debounce timer fires', async () => {
    vi.useFakeTimers();
    const onChange = vi.fn();
    render(
      <RJSFWrapper
        jsonSchema={{ type: 'object', properties: {} }}
        formData={{ name: 'a' }}
        onChange={onChange}
      />,
    );
    await act(async () => {
      vi.advanceTimersByTime(500);
    });
    expect(onChange).toHaveBeenCalled();
    vi.useRealTimers();
  });

  it('initializes from formData prop and syncs when formData updates', () => {
    const { rerender } = render(
      <RJSFWrapper
        jsonSchema={{ type: 'object', properties: {} }}
        formData={{}}
        onChange={vi.fn()}
      />,
    );

    expect(rjsfFormMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        data: {},
      }),
    );

    rerender(
      <RJSFWrapper
        jsonSchema={{ type: 'object', properties: {} }}
        formData={{ name: 'updated' }}
        onChange={vi.fn()}
      />,
    );

    expect(rjsfFormMock).toHaveBeenLastCalledWith(
      expect.objectContaining({
        data: { name: 'updated' },
      }),
    );
  });

  it('invokes the latest onChange callback after debounce', async () => {
    vi.useFakeTimers();
    const cb1 = vi.fn();
    const cb2 = vi.fn();

    try {
      const { rerender } = render(
        <RJSFWrapper
          jsonSchema={{ type: 'object', properties: {} }}
          formData={{ name: 'a' }}
          onChange={cb1}
        />,
      );

      rerender(
        <RJSFWrapper
          jsonSchema={{ type: 'object', properties: {} }}
          formData={{ name: 'b' }}
          onChange={cb2}
        />,
      );

      await act(async () => {
        vi.advanceTimersByTime(450);
      });

      expect(cb1).not.toHaveBeenCalled();
      expect(cb2).toHaveBeenCalledWith({ name: 'b' });
    } finally {
      vi.useRealTimers();
    }
  });

  it('clears the schema-loading timeout on unmount', async () => {
    vi.useFakeTimers();
    const setSpy = vi.spyOn(globalThis, 'setTimeout');
    const clearSpy = vi.spyOn(globalThis, 'clearTimeout');

    try {
      const { unmount } = render(
        <RJSFWrapper
          jsonSchema={{ type: 'object', properties: { name: { type: 'string' } } }}
          formData={{}}
          onChange={vi.fn()}
        />,
      );

      const schemaCallIndex = setSpy.mock.calls.findIndex(([, delay]) => delay === 300);
      expect(schemaCallIndex).toBeGreaterThanOrEqual(0);
      const schemaTimerId = setSpy.mock.results[schemaCallIndex]?.value;

      clearSpy.mockClear();
      unmount();

      expect(clearSpy).toHaveBeenCalledWith(schemaTimerId);
      await act(async () => {
        vi.advanceTimersByTime(400);
      });
    } finally {
      setSpy.mockRestore();
      clearSpy.mockRestore();
      vi.useRealTimers();
    }
  });
});
