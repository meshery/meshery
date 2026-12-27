import React from 'react';
import { act, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const useStateCBMock = vi.fn();
const patternServiceProps = vi.hoisted(() => ({ current: null as any }));
const { notify } = vi.hoisted(() => ({ notify: vi.fn() }));

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('../../utils/hooks/useStateCB', () => ({
  default: (...args: any[]) => useStateCBMock(...args),
}));

vi.mock('./PatternService', () => ({
  default: (props: any) => {
    patternServiceProps.current = props;
    return (
      <div data-testid="pattern-service" data-type={props.type}>
        pattern-service
      </div>
    );
  },
}));

vi.mock('../../lib/trueRandom', () => ({
  trueRandom: () => 0.1234567,
}));

vi.mock('./PatternService/helper', () => ({
  userPromptKeys: ['allOf', 'anyOf', 'oneOf'],
}));

vi.mock('./helpers', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./helpers')>();
  return {
    ...actual,
    sanitizeNumericArrayItems: vi.fn(actual.sanitizeNumericArrayItems),
  };
});

vi.mock('../../utils/utils', () => ({
  scrollToTop: vi.fn(),
}));

vi.mock('../performance/helper', () => ({
  generateUUID: () => 'fixed-uuid',
}));

import PatternServiceFormCore from './PatternServiceFormCore';
import { sanitizeNumericArrayItems } from './helpers';
import { EVENT_TYPES } from '../../lib/event-types';

const workloadSchema = {
  _internal: { patternAttributeName: 'attr-name' },
  type: 'object',
  properties: {
    name: { type: 'string' },
    ports: { type: 'array', items: { type: 'integer' } },
  },
};

function mockStoredSettings(initialSettings: any) {
  let current = initialSettings;
  const setSettings = vi.fn((nextSettings: any) => {
    current = typeof nextSettings === 'function' ? nextSettings(current) : nextSettings;
  });
  const getSettingsRefValue = vi.fn(() => current);
  useStateCBMock.mockReturnValue([initialSettings, setSettings, getSettingsRefValue]);
  return { setSettings, getSettingsRefValue };
}

describe('PatternServiceFormCore', () => {
  beforeEach(() => {
    useStateCBMock.mockReset();
    patternServiceProps.current = null;
    vi.mocked(sanitizeNumericArrayItems).mockClear();
    // useStateCB returns [state, setState, getValueRef]
    useStateCBMock.mockReturnValue([{}, vi.fn(), vi.fn(() => ({}))]);
  });

  afterEach(() => {
    notify.mockClear();
    vi.restoreAllMocks();
  });

  it('caches the rendered child for workload types', () => {
    const children = vi.fn().mockImplementation((SettingsForm) => (
      <div data-testid="child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        schemaSet={{ workload: { properties: {} }, type: 'workload' }}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
      >
        {children}
      </PatternServiceFormCore>,
    );

    expect(screen.getByTestId('child')).toBeInTheDocument();
    expect(children).toHaveBeenCalled();
  });

  it('renders an addon variant using the addon branch', () => {
    const children = vi.fn((SettingsForm) => (
      <div data-testid="addon-child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        schemaSet={{ workload: { properties: {} }, type: 'addon' }}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="ns"
      >
        {children}
      </PatternServiceFormCore>,
    );

    expect(screen.getByTestId('addon-child')).toBeInTheDocument();
  });

  it('attaches imperative handlers when a reference is provided', () => {
    const reference: any = { current: null };
    const onSubmit = vi.fn();
    const onDelete = vi.fn();
    useStateCBMock.mockReturnValue([{ foo: 'bar' }, vi.fn(), vi.fn(() => ({ foo: 'bar' }))]);

    render(
      <PatternServiceFormCore
        schemaSet={{ workload: { properties: {} }, type: 'workload' }}
        onSubmit={onSubmit}
        onDelete={onDelete}
        namespace="ns"
        reference={reference}
      >
        {(SettingsForm: any) => (
          <div data-testid="child">
            <SettingsForm />
          </div>
        )}
      </PatternServiceFormCore>,
    );

    expect(typeof reference.current.submit).toBe('function');
    expect(typeof reference.current.delete).toBe('function');
    expect(typeof reference.current.getSettings).toBe('function');
    expect(reference.current.referKey).toBe('fixed-uuid');

    reference.current.submit((settings: any) => ({ settings }));
    expect(onSubmit).toHaveBeenCalled();

    reference.current.delete((settings: any) => ({ settings }));
    expect(onDelete).toHaveBeenCalled();

    expect(reference.current.getSettings()).toEqual({ foo: 'bar' });
  });

  it('passes the workload schema to the sanitizer and submits sanitized settings', () => {
    const { setSettings } = mockStoredSettings({});
    const onSubmit = vi.fn();
    const schemaSet = { workload: workloadSchema, type: 'workload' };
    const children = vi.fn((SettingsForm) => (
      <div data-testid="child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        schemaSet={schemaSet}
        onSubmit={onSubmit}
        onDelete={vi.fn()}
        namespace="default"
      >
        {children}
      </PatternServiceFormCore>,
    );

    const nextSettings = { name: 'demo', ports: ['', 8080] };
    act(() => {
      patternServiceProps.current.onChange(nextSettings);
    });

    expect(sanitizeNumericArrayItems).toHaveBeenCalledWith(nextSettings, schemaSet.workload, {});
    expect(setSettings).toHaveBeenCalledWith({ name: 'demo', ports: [8080] });

    act(() => {
      patternServiceProps.current.onSubmit();
    });

    expect(onSubmit).toHaveBeenCalledWith({
      name: expect.stringMatching(/^pattern-/),
      services: {
        'attr-name': {
          settings: { name: 'demo', ports: [8080] },
          namespace: 'default',
        },
      },
    });
  });

  it('sanitizes and emits settings through the addon branch', () => {
    const { setSettings } = mockStoredSettings({});
    const onSubmit = vi.fn();
    const schemaSet = { workload: workloadSchema, type: 'addon' };
    const children = vi.fn((SettingsForm) => (
      <div data-testid="addon-child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        schemaSet={schemaSet}
        onSubmit={onSubmit}
        onDelete={vi.fn()}
        namespace="ns"
      >
        {children}
      </PatternServiceFormCore>,
    );

    const nextSettings = { ports: ['', 8080] };
    act(() => {
      patternServiceProps.current.onChange(nextSettings);
    });

    expect(sanitizeNumericArrayItems).toHaveBeenCalledWith(nextSettings, schemaSet.workload, {});
    expect(setSettings).toHaveBeenCalledWith({ ports: [8080] });

    act(() => {
      patternServiceProps.current.onSubmit();
    });

    expect(onSubmit).toHaveBeenCalledWith({
      name: expect.stringMatching(/^pattern-/),
      services: {
        'attr-name': {
          settings: { ports: [8080] },
          namespace: 'ns',
        },
      },
    });
  });

  it('preserves pre-existing items in untouched arrays on an unrelated settings change', () => {
    const loadedSettings = { name: 'loaded', ports: [null, 8080] };
    const { setSettings } = mockStoredSettings(loadedSettings);
    const schemaSet = { workload: workloadSchema, type: 'workload' };
    const children = vi.fn((SettingsForm) => (
      <div data-testid="child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        formData={{ settings: loadedSettings }}
        schemaSet={schemaSet}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
      >
        {children}
      </PatternServiceFormCore>,
    );

    const renamedSettings = { name: 'renamed', ports: [null, 8080] };
    act(() => {
      patternServiceProps.current.onChange(renamedSettings);
    });

    expect(sanitizeNumericArrayItems).toHaveBeenCalledWith(
      renamedSettings,
      schemaSet.workload,
      loadedSettings,
    );
    expect(setSettings).toHaveBeenCalledWith(renamedSettings);

    const changedArraySettings = { name: 'renamed', ports: [null, 9090] };
    act(() => {
      patternServiceProps.current.onChange(changedArraySettings);
    });

    expect(setSettings).toHaveBeenLastCalledWith({ name: 'renamed', ports: [9090] });
  });

  it('sanitizes both cleared ports after sequential clears propagate', () => {
    const schemaSet = {
      workload: {
        _internal: { patternAttributeName: 'attr-name' },
        type: 'object',
        properties: {
          items: {
            type: 'array',
            items: {
              type: 'object',
              properties: {
                ports: { type: 'array', items: { type: 'integer' } },
              },
            },
          },
        },
      },
      type: 'workload',
    };
    const loadedSettings = { items: [{ ports: [80] }, { ports: [90] }] };
    const { setSettings } = mockStoredSettings(loadedSettings);
    const children = vi.fn((SettingsForm) => (
      <div data-testid="child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        formData={{ settings: loadedSettings }}
        schemaSet={schemaSet}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
      >
        {children}
      </PatternServiceFormCore>,
    );

    act(() => {
      patternServiceProps.current.onChange({ items: [{ ports: [''] }, { ports: [90] }] });
    });
    expect(setSettings).toHaveBeenLastCalledWith({
      items: [{ ports: [] }, { ports: [90] }],
    });

    act(() => {
      patternServiceProps.current.onChange({ items: [{ ports: [''] }, { ports: [''] }] });
    });
    expect(setSettings).toHaveBeenLastCalledWith({
      items: [{ ports: [] }, { ports: [] }],
    });
  });

  it('keeps empty arrays in submit and delete payloads, including imperative handlers', () => {
    const { getSettingsRefValue } = mockStoredSettings({ ports: [] });
    const onSubmit = vi.fn();
    const onDelete = vi.fn();
    const reference: any = { current: null };
    const schemaSet = { workload: workloadSchema, type: 'workload' };
    const children = vi.fn((SettingsForm) => (
      <div data-testid="child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        schemaSet={schemaSet}
        onSubmit={onSubmit}
        onDelete={onDelete}
        namespace="ns"
        reference={reference}
      >
        {children}
      </PatternServiceFormCore>,
    );

    const expectedPattern = {
      name: expect.stringMatching(/^pattern-/),
      services: {
        'attr-name': {
          settings: { ports: [] },
          namespace: 'ns',
        },
      },
    };

    act(() => {
      patternServiceProps.current.onSubmit();
    });
    expect(onSubmit).toHaveBeenCalledWith(expectedPattern);

    act(() => {
      patternServiceProps.current.onDelete();
    });
    expect(onDelete).toHaveBeenCalledWith(expectedPattern, true);

    onSubmit.mockClear();
    onDelete.mockClear();

    act(() => {
      reference.current.submit((settings: any) => ({ settings }));
    });
    expect(onSubmit).toHaveBeenCalledWith(expectedPattern);
    expect(getSettingsRefValue).toHaveBeenCalled();

    act(() => {
      reference.current.delete((settings: any) => ({ settings }));
    });
    expect(onDelete).toHaveBeenCalledWith(expectedPattern, true);
  });

  it('does not mutate live settings while building submit or delete payloads', () => {
    const schemaSet = {
      workload: {
        _internal: { patternAttributeName: 'attr-name' },
        type: 'object',
        properties: {
          rules: {
            type: 'array',
            items: { type: 'object', properties: { value: { type: 'string' } } },
          },
          tuple: {
            type: 'array',
            items: [{ type: 'object', properties: {} }, { type: 'string' }],
          },
          ports: { type: 'array', items: { type: 'integer' } },
        },
      },
      type: 'workload',
    };
    const loadedSettings = {
      rules: [{}, { value: 'x' }],
      tuple: [{}, 'keep'],
      ports: [],
    };
    const snapshot = structuredClone(loadedSettings);
    const { getSettingsRefValue } = mockStoredSettings(loadedSettings);
    const onSubmit = vi.fn();
    const onDelete = vi.fn();
    const children = vi.fn((SettingsForm) => (
      <div data-testid="child">
        <SettingsForm />
      </div>
    ));

    render(
      <PatternServiceFormCore
        schemaSet={schemaSet}
        onSubmit={onSubmit}
        onDelete={onDelete}
        namespace="ns"
      >
        {children}
      </PatternServiceFormCore>,
    );

    const expectPayload = (handler: ReturnType<typeof vi.fn>) => {
      expect(handler).toHaveBeenCalledTimes(1);
      const settings = handler.mock.calls[0][0].services['attr-name'].settings;
      expect(settings.rules).toEqual([{ value: 'x' }]);
      expect(settings.tuple).toHaveLength(2);
      expect(settings.tuple[0]).toBeUndefined();
      expect(settings.tuple[1]).toBe('keep');
      expect(JSON.stringify(settings.tuple)).toBe('[null,"keep"]');
      expect(settings.ports).toEqual([]);
      expect(loadedSettings).toEqual(snapshot);
      expect(getSettingsRefValue()).toBe(loadedSettings);
    };

    act(() => {
      patternServiceProps.current.onSubmit();
    });
    expectPayload(onSubmit);

    act(() => {
      patternServiceProps.current.onDelete();
    });
    expectPayload(onDelete);
  });

  it('logs and notifies when submitting throws', () => {
    const failure = new Error('boom');
    const onSubmit = vi.fn(() => {
      throw failure;
    });
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {});
    const reference: any = { current: null };

    render(
      <PatternServiceFormCore
        schemaSet={{ workload: { properties: {} }, type: 'workload' }}
        onSubmit={onSubmit}
        onDelete={vi.fn()}
        namespace="ns"
        reference={reference}
      >
        {() => <div />}
      </PatternServiceFormCore>,
    );

    expect(() => reference.current.submit((settings: any) => ({ settings }))).not.toThrow();
    expect(consoleError).toHaveBeenCalledWith('error while submitting form-data', failure);
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Failed to submit the form',
        event_type: EVENT_TYPES.ERROR,
      }),
    );
  });
});
