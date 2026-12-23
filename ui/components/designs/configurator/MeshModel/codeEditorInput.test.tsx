import React from 'react';
import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const notify = vi.fn();
vi.mock('../../../../ui.config', () => ({
  default: {},
}));
vi.mock('../../../../public/static/img/drawer-icons/lifecycle_mgmt_svg', () => ({
  default: () => null,
}));
vi.mock('../../../../public/static/img/drawer-icons/lifecycle_mgmt_svg', () => ({
  default: () => null,
}));
vi.mock('../../../../public/static/img/drawer-icons/performance_svg', () => ({
  default: () => null,
}));
vi.mock('../../../../public/static/img/drawer-icons/extensions_svg', () => ({
  default: () => null,
}));
vi.mock('../../../../public/static/img/drawer-icons/pattern_svg', () => ({
  default: () => null,
}));
vi.mock('../../../../public/static/img/drawer-icons/lifecycle_hover_svg', () => ({
  default: () => null,
}));
vi.mock('../../../../public/static/img/drawer-icons/performance_hover_svg', () => ({
  default: () => null,
}));
vi.mock('../../../../public/static/img/drawer-icons/configuration_hover_svg', () => ({
  default: () => null,
}));
vi.mock('@sistent/sistent', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@sistent/sistent')>();
  const Pass = ({ children }: any) => <div>{children}</div>;
  return {
    ...actual,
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
    useTheme: () => ({
      palette: {
        icon: { default: '#000' },
        common: { white: '#fff' },
      },
    }),
  };
});

vi.mock('@/assets/icons', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/assets/icons')>();
  return {
    ...actual,
    Delete: () => <svg />,
    Save: () => <svg />,
    ArrowBack: () => <svg />,
    SaveAs: () => <svg />,
  };
});

vi.mock('../../../../css/icons.styles', () => ({
  iconMedium: {},
  iconSmall: {},
}));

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

vi.mock('next/router', () => ({
  useRouter: () => ({
    query: {},
    back: vi.fn(),
    events: {
      on: vi.fn(),
      off: vi.fn(),
    },
  }),
  withRouter: (Component: any) => Component,
}));

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [vi.fn()],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [vi.fn()],
}));

vi.mock('../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

import DesignConfigurator from './index';
import useDesignLifecycle from './hooks/useDesignLifecycle';

beforeEach(() => {
  notify.mockClear();
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
});

afterEach(() => {
  vi.useRealTimers();
});

// Types `text` one character at a time, starting after `from` characters.
function typeInto(
  updateDesignData: (update: { yamlData: string }) => void,
  text: string,
  from: number,
) {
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

  // A `services` entry is null while its key is typed (`web:` before its body),
  // and for `web: ~`, an empty list item or `{web}`. The service avatars must
  // skip it rather than read `.traits` of null. Scalar entries have no traits
  // either and must be skipped the same way.
  it.each([
    ['an entry key typed one character at a time', 'name: demo\nservices:\n  web:', true],
    ['an entry set to ~', 'name: demo\nservices:\n  web: ~\n', false],
    ['an empty list item', 'name: demo\nservices:\n  -\n', false],
    ['a flow entry with no value', 'name: demo\nservices: {web}\n', false],
    ['a string entry typed one character at a time', 'name: demo\nservices:\n  web: hello\n', true],
    ['a number entry', 'name: demo\nservices:\n  web: 123\n', false],
  ])('keeps the page when a services map holds %s', (_label, text, typed) => {
    render(<DesignConfigurator />);
    const editor = screen.getByLabelText('design yaml');
    const prefixes = typed ? [...text].map((_c, i) => text.slice(0, i + 1)) : [text];

    for (const value of prefixes) {
      expect(() => fireEvent.change(editor, { target: { value } })).not.toThrow();
    }
    expect(screen.getByLabelText('Design Name')).toHaveValue('demo');
  });

  // #25360: the code editor marks parse errors inline (see
  // CodeEditor.cursor.test.tsx), so typing half-finished YAML raises no
  // notifications. `components: [a, b]` is invalid from the `[` until the `]`.
  it('raises no notification while YAML is half-typed, and keeps the last valid design', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    const target = 'components: [a, b';
    typeInto(result.current.updateDesignData, target, target.indexOf('[') + 1);
    // Not deferred either: nothing fires once typing pauses.
    act(() => {
      vi.runAllTimers();
    });

    expect(notify).not.toHaveBeenCalled();
    expect(result.current.designJson.name).toBe('Untitled Design');
    expect(result.current.designYaml).toBe(target);
  });

  it('raises no notification for a document that is not a design', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    act(() => {
      result.current.updateDesignData({ yamlData: '---\n' });
    });
    act(() => {
      vi.runAllTimers();
    });

    expect(notify).not.toHaveBeenCalled();
    expect(result.current.designJson.name).toBe('Untitled Design');
  });

  it('applies the YAML once it parses to a design again', () => {
    const { result } = renderHook(() => useDesignLifecycle());
    typeInto(result.current.updateDesignData, 'components: [a, b]', 'components: ['.length);

    expect(notify).not.toHaveBeenCalled();
    expect(result.current.designJson).toEqual({ components: ['a', 'b'] });
  });
});
