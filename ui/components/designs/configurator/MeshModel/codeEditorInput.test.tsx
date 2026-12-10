import React from 'react';
import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const notify = vi.fn();

vi.mock('@sistent/sistent', () => {
  const Pass = ({ children }: any) => <div>{children}</div>;
  return {
    Avatar: () => <span />,
    AvatarGroup: Pass,
    CircularProgress: () => <span />,
    FormControl: Pass,
    Grid2: Pass,
    IconButton: ({ children, onClick, 'aria-label': ariaLabel }: any) => (
      <button type="button" onClick={onClick} aria-label={ariaLabel}>
        {children}
      </button>
    ),
    MenuItem: Pass,
    NoSsr: Pass,
    TextField: ({ label, value, select, children }: any) =>
      select ? <div>{children}</div> : <input aria-label={label} value={value ?? ''} readOnly />,
    Toolbar: Pass,
    CustomTooltip: Pass,
    styled: () => () => Pass,
    useTheme: () => ({ palette: { icon: { default: '#000' } } }),
  };
});

vi.mock('@/assets/icons', () => ({
  Delete: () => <svg />,
  Save: () => <svg />,
  ArrowBack: () => <svg />,
  SaveAs: () => <svg />,
}));

vi.mock('../../../../css/icons.styles', () => ({ iconMedium: {} }));

vi.mock('./styledComponents/AppBar', () => ({
  default: ({ children }: any) => <div>{children}</div>,
}));

vi.mock('../../../../utils/hooks/useMeshModelComponents', () => ({
  useMeshModelComponents: () => ({
    models: {},
    meshmodelComponents: {},
    getModelFromCategory: vi.fn(),
    getComponentsFromModel: vi.fn(),
    categories: [],
  }),
}));

vi.mock('./LazyComponentForm', () => ({ default: () => null }));

// Stand-in for the code editor: a textarea that reports each edit the way the
// real CodeEditor does, onChange(value, view, text).
vi.mock('../CodeEditor', () => ({
  default: ({ yaml, onChange }: any) => (
    <textarea
      aria-label="design yaml"
      value={yaml}
      onChange={(e) => onChange(undefined, undefined, e.target.value)}
    />
  ),
}));

vi.mock('next/router', () => ({ useRouter: () => ({ query: {}, back: vi.fn() }) }));

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [vi.fn()],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [vi.fn()],
}));

vi.mock('../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

import DesignConfigurator from './index';
import useDesignLifecycle, { INVALID_YAML_NOTICE_DELAY_MS } from './hooks/useDesignLifecycle';

beforeEach(() => {
  notify.mockClear();
});

afterEach(() => {
  vi.useRealTimers();
});

// Types `text` one character at a time, starting after `from` characters.
function typeInto(updateDesignData, text: string, from: number) {
  for (let i = from; i <= text.length; i++) {
    act(() => {
      updateDesignData({ yamlData: text.slice(0, i) });
    });
  }
}

describe('Design Configurator code editor input', () => {
  // #25359: a document that parses to null (a bare `---` marker left behind when
  // the body under it is deleted, `~`, or `null`) or to a list is not a design.
  // The page reads designJson.name, so it must keep the last valid design.
  it.each([
    ['only the --- document marker', '---\n'],
    ['~', '~'],
    ['null', 'null'],
    ['a list', '- a\n- b'],
  ])('keeps the page and the last design when the editor holds %s', (_label, text) => {
    render(<DesignConfigurator />);
    const editor = screen.getByLabelText('design yaml');

    expect(() => fireEvent.change(editor, { target: { value: text } })).not.toThrow();
    expect(screen.getByLabelText('Design Name')).toHaveValue('Untitled Design');
    // The text stays in the editor as typed.
    expect(editor).toHaveValue(text);
  });

  it('reports a null document as invalid once typing pauses', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useDesignLifecycle());
    act(() => {
      result.current.updateDesignData({ yamlData: '---\n' });
    });
    act(() => {
      vi.advanceTimersByTime(INVALID_YAML_NOTICE_DELAY_MS);
    });

    expect(notify).toHaveBeenCalledTimes(1);
    expect(notify.mock.calls[0][0]).toMatchObject({
      message: 'Invalid Yaml Data',
      details: expect.stringContaining('got an empty document'),
    });
    expect(result.current.designJson.name).toBe('Untitled Design');
  });

  // #25360: `components: [a, b]` is invalid from the `[` until the closing `]`.
  const target = 'components: [a, b';
  const afterBracket = target.indexOf('[') + 1;

  it('raises one notification for half-typed YAML, after typing pauses', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useDesignLifecycle());
    typeInto(result.current.updateDesignData, target, afterBracket);

    // Nothing while typing...
    expect(notify).not.toHaveBeenCalled();
    act(() => {
      vi.advanceTimersByTime(INVALID_YAML_NOTICE_DELAY_MS);
    });
    // ...then one notification for the text the user stopped at.
    expect(notify).toHaveBeenCalledTimes(1);
  });

  it('raises no notification when the YAML becomes valid before typing pauses', () => {
    vi.useFakeTimers();
    const { result } = renderHook(() => useDesignLifecycle());
    typeInto(result.current.updateDesignData, `${target}]`, afterBracket);
    act(() => {
      vi.advanceTimersByTime(INVALID_YAML_NOTICE_DELAY_MS);
    });

    expect(notify).not.toHaveBeenCalled();
    expect(result.current.designJson).toEqual({ components: ['a', 'b'] });
  });

  it('drops a pending notification when the hook unmounts', () => {
    vi.useFakeTimers();
    const { result, unmount } = renderHook(() => useDesignLifecycle());
    act(() => {
      result.current.updateDesignData({ yamlData: 'components: [' });
    });
    unmount();
    vi.advanceTimersByTime(INVALID_YAML_NOTICE_DELAY_MS);

    expect(notify).not.toHaveBeenCalled();
  });
});
