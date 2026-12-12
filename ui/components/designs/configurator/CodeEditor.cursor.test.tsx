import React from 'react';
import { act, render, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { EditorView } from '@codemirror/view';
import { diagnosticCount, forEachDiagnostic, forceLinting } from '@codemirror/lint';

// Load the real @uiw/react-codemirror synchronously instead of through next/dynamic,
// so the configurator's editor runs real CodeMirror 6 in this test.
vi.mock('next/dynamic', async () => {
  const mod = await import('@uiw/react-codemirror');
  return { default: () => mod.default };
});

vi.mock('@sistent/sistent', () => ({
  Card: ({ children }: any) => <div>{children}</div>,
  CardContent: ({ children }: any) => <div>{children}</div>,
  styled: () => () => {
    const Styled = ({ children }: any) => <div>{children}</div>;
    return Styled;
  },
}));

vi.mock('@/rtk-query/design', () => ({
  useUpdatePatternFileMutation: () => [vi.fn()],
  useDeletePatternFileMutation: () => [vi.fn()],
  useLazyGetDesignQuery: () => [vi.fn()],
}));

vi.mock('../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));

import CodeEditor from './CodeEditor';
import useDesignLifecycle from './MeshModel/hooks/useDesignLifecycle';

beforeAll(() => {
  // jsdom has no layout; CodeMirror only needs these to exist.
  const rects = () => ({ length: 0, item: () => null, [Symbol.iterator]: [][Symbol.iterator] });
  const rect = () => ({ top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, x: 0, y: 0 });
  (Range.prototype as any).getClientRects ??= rects;
  (Range.prototype as any).getBoundingClientRect ??= rect;
});

const edits = vi.fn();

// The same wiring the Design Configurator uses (MeshModel/index.tsx).
function Configurator() {
  const { designYaml, updateDesignData } = useDesignLifecycle();
  return (
    <CodeEditor
      yaml={designYaml}
      onChange={(_val, _view, update) => {
        edits(update);
        updateDesignData({ yamlData: update });
      }}
      saveCodeEditorChanges={() => {}}
    />
  );
}

describe('Design Configurator code editor (#15199)', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('keeps the cursor where the user typed', async () => {
    // Fake only the interval the typing latch runs on; CodeMirror and React keep
    // their real timers.
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
    const { container } = render(<Configurator />);
    const view = await waitFor(() => {
      const dom = container.querySelector('.cm-editor') as HTMLElement | null;
      const found = dom && EditorView.findFromDOM(dom);
      expect(found?.state.doc.toString()).toContain('name: Untitled Design');
      return found as EditorView;
    });

    // Start a new field after the first line, as a user would. Until its value
    // is typed, `replicas:` parses to null and js-yaml writes it back as
    // `replicas: null` - text the user never typed.
    const firstLineEnd = view.state.doc.line(1).to;
    const insert = '\nreplicas:';
    act(() => {
      view.dispatch({
        changes: { from: firstLineEnd, insert },
        selection: { anchor: firstLineEnd + insert.length },
        userEvent: 'input.type',
      });
    });

    // The edit reached the design state, which then re-rendered the editor.
    expect(edits).toHaveBeenLastCalledWith(expect.stringContaining('replicas:'));
    // @uiw/react-codemirror holds back value updates while the user is typing and
    // applies them once typing pauses. Its latch counts 200 ticks of a 1ms
    // setInterval (TYPING_TIMOUT), not wall-clock time, so drive those ticks
    // directly: past 200 of them, any pending replacement of the document (the
    // cause of the jump) has run, however slow the machine is.
    act(() => {
      vi.advanceTimersByTime(250);
    });
    // The latch fired and its scheduler stopped, so nothing is left pending and
    // the assertions below cannot pass just because they ran too early.
    expect(vi.getTimerCount()).toBe(0);

    expect(view.state.doc.line(2).text).toBe('replicas:');
    expect(view.state.selection.main.head).toBe(firstLineEnd + insert.length);
  });
});

describe('Design Configurator code editor parse errors (#25360)', () => {
  it('marks invalid YAML inline, at the line it occurs', async () => {
    const { container } = render(<Configurator />);
    const view = await waitFor(() => {
      const dom = container.querySelector('.cm-editor') as HTMLElement | null;
      const found = dom && EditorView.findFromDOM(dom);
      expect(found?.state.doc.toString()).toContain('name: Untitled Design');
      return found as EditorView;
    });

    // Open a flow sequence on a new second line and leave it unclosed.
    const firstLineEnd = view.state.doc.line(1).to;
    act(() => {
      view.dispatch({
        changes: { from: firstLineEnd, insert: '\nreplicas: [1, 2' },
        userEvent: 'input.type',
      });
    });
    act(() => {
      forceLinting(view);
    });

    await waitFor(() => expect(diagnosticCount(view.state)).toBeGreaterThan(0));
    const lines: number[] = [];
    forEachDiagnostic(view.state, (diagnostic) => {
      expect(diagnostic.severity).toBe('error');
      lines.push(view.state.doc.lineAt(diagnostic.from).number);
    });
    // js-yaml reports the unclosed sequence at or after the line it opens on,
    // never on the untouched first line.
    expect(Math.min(...lines)).toBeGreaterThanOrEqual(2);
  });
});
