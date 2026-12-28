import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';
import { DEFAULT_LAYOUT } from './defaultLayout';
import { removeWidgetFromLayout } from './layoutWidgets';
import Dashboard from './index';

const mocks = vi.hoisted(() => ({
  prefs: {} as Record<string, unknown>,
  query: {} as Record<string, string>,
  updateUserPref: vi.fn(async (_body: { dashboardPreferences: Record<string, any[]> }) => ({})),
  resize: (_width: number) => {},
}));

vi.mock('next/router', () => ({
  useRouter: () => ({
    query: mocks.query,
    isReady: true,
    route: '/',
    push: vi.fn(),
    events: { on: vi.fn(), off: vi.fn(), emit: vi.fn() },
  }),
}));
vi.mock('react-redux', () => ({
  useSelector: (selector: any) =>
    selector({ ui: { selectedK8sContexts: [], k8sConfig: [], isDrawerCollapsed: false } }),
}));
vi.mock('@/rtk-query/user', () => ({
  useGetUserPrefQuery: () => ({ data: mocks.prefs, isLoading: false }),
  useUpdateUserPrefMutation: () => [mocks.updateUserPref],
}));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotificationHandlers: () => ({ handleError: vi.fn(), handleSuccess: vi.fn() }),
}));
vi.mock('./resources/config', () => ({ ResourcesConfig: { Node: {} } }));
vi.mock('./resources/resources-table', () => ({ default: () => null }));
vi.mock('./resources/resources-sub-menu', () => ({
  default: () => null,
  CRDsResourcesSubMenu: () => null,
}));
vi.mock('./utils', () => ({ default: () => null }));
vi.mock('./widgets/getWidgets', () => {
  const sizes = {
    OVERVIEW: { w: 12, h: 2.565 },
    GETTING_STARTED: { w: 3, h: 2 },
    HELP_CENTER: { w: 3, h: 2 },
    MY_DESIGNS: { w: 3, h: 2 },
    WORKSPACE_ACTIVITY: { w: 6, h: 2 },
    CONNECTIONS_STATUS_CHART: { w: 6, h: 2 },
  };
  return {
    default: () =>
      Object.fromEntries(
        Object.entries(sizes).map(([key, defaultSizing]) => [
          key,
          {
            title: key,
            isEnabled: () => true,
            component: <span data-testid={key} />,
            defaultSizing,
          },
        ]),
      ),
  };
});

const LG = 1280;
const MD = 1000;

const dashboard = () => (
  <SistentThemeProvider>
    <Dashboard />
  </SistentThemeProvider>
);

const resizeTo = (width: number) =>
  act(async () => {
    mocks.resize(width);
    await vi.advanceTimersByTimeAsync(200);
  });

const placement = (key: string) => {
  const { transform, width, height } = (
    screen.getByTestId(key).closest('.react-grid-item') as HTMLElement
  ).style;
  const translate = transform.match(/-?\d+(?:\.\d+)?/g)?.map(Number) ?? [];
  return {
    left: translate[0],
    top: translate[1],
    width: parseFloat(width),
    height: parseFloat(height),
  };
};

const dragHandleOf = (key: string) => {
  const item = screen.getByTestId(key).closest('.react-grid-item') as HTMLElement;
  const { left, top } = placement(key);
  Object.defineProperty(item, 'offsetParent', {
    value: item.parentElement,
    configurable: true,
  });
  item.getBoundingClientRect = () => ({ left, top }) as DOMRect;
  return item.querySelector('.react-grid-dragHandleExample') as HTMLElement;
};

const warnsBeforeLeaving = () => {
  const event = new Event('beforeunload', { cancelable: true });
  window.dispatchEvent(event);
  return event.defaultPrevented;
};

const save = async () => {
  await act(async () => fireEvent.click(screen.getByText('Save')));
  return mocks.updateUserPref.mock.calls.at(-1)![0].dashboardPreferences;
};

const keysOf = (items: { i: string }[]) => items.map(({ i }) => i);

describe('Dashboard layout', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    mocks.query = {};
    mocks.updateUserPref.mockClear();
    mocks.prefs = { remoteProviderPreferences: {} };
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: any) {
          mocks.resize = (width) => callback([{ contentRect: { width } }]);
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('shows a widget in its saved spot even if the previous breakpoint does not have it', async () => {
    mocks.prefs.dashboardPreferences = removeWidgetFromLayout(DEFAULT_LAYOUT, 'lg', 'HELP_CENTER');
    render(dashboard());
    await resizeTo(MD);

    expect(placement('HELP_CENTER')).toEqual({ left: 606, top: 418, width: 293, height: 310 });
  });

  it('keeps widgets on other breakpoints when the window is resized in edit mode', async () => {
    render(dashboard());
    fireEvent.click(screen.getByText('Edit'));
    fireEvent.click(
      screen
        .getByTestId('HELP_CENTER')
        .closest('.react-grid-item')!
        .querySelector('[aria-label="Remove widget"]')!,
    );
    await resizeTo(MD);
    await resizeTo(LG);

    const saved = await save();

    expect(keysOf(saved.lg)).not.toContain('HELP_CENTER');
    expect(saved.md.find(({ i }) => i === 'HELP_CENTER')).toMatchObject({ x: 6, w: 3, h: 2 });
  });

  it('shows all widgets after the window is widened on another tab', async () => {
    mocks.prefs.dashboardPreferences = removeWidgetFromLayout(DEFAULT_LAYOUT, 'md', 'HELP_CENTER');
    const { rerender } = render(dashboard());
    await resizeTo(MD);

    mocks.query = { resourceCategory: 'Node' };
    rerender(dashboard());
    mocks.query = {};
    rerender(dashboard());
    await resizeTo(LG);

    expect(placement('HELP_CENTER')).toEqual({ left: 0, top: 738, width: 313, height: 310 });
  });
  it('keeps the target breakpoint layout intact when a resize crosses a breakpoint mid drag', async () => {
    render(dashboard());
    await resizeTo(LG);
    fireEvent.click(screen.getByText('Edit'));

    const handle = dragHandleOf('HELP_CENTER');
    const beforeLg = DEFAULT_LAYOUT.lg.find(({ i }) => i === 'HELP_CENTER')!;

    await act(async () => {
      fireEvent.mouseDown(handle, { clientX: 0, clientY: 0, button: 0 });
    });
    await act(async () => {
      fireEvent.mouseMove(document, { clientX: 400, clientY: 0 });
    });

    await resizeTo(MD);

    await act(async () => {
      fireEvent.mouseUp(document, { clientX: 400, clientY: 0 });
    });

    expect(placement('HELP_CENTER')).toEqual({ left: 606, top: 418, width: 293, height: 310 });

    const saved = await save();
    expect(saved.md.find(({ i }) => i === 'HELP_CENTER')).toMatchObject({ x: 6, w: 3, h: 2 });
    expect(keysOf(saved.md)).toEqual(keysOf(DEFAULT_LAYOUT.md));
    expect(saved.lg.find(({ i }) => i === 'HELP_CENTER')!.x).not.toBe(beforeLg.x);
  });

  it('treats a click on the drag handle as no edit, but a drag as an edit', async () => {
    render(dashboard());
    await resizeTo(LG);
    fireEvent.click(screen.getByText('Edit'));

    const handle = dragHandleOf('GETTING_STARTED');
    const before = placement('GETTING_STARTED');

    await act(async () => {
      fireEvent.mouseDown(handle, { clientX: 0, clientY: 0, button: 0 });
    });
    await act(async () => {
      fireEvent.mouseUp(document, { clientX: 0, clientY: 0 });
    });

    expect(warnsBeforeLeaving()).toBe(false);
    expect(placement('GETTING_STARTED')).toEqual(before);

    await act(async () => {
      fireEvent.mouseDown(handle, { clientX: 0, clientY: 0, button: 0 });
    });
    await act(async () => {
      fireEvent.mouseMove(document, { clientX: 400, clientY: 0 });
    });
    await act(async () => {
      fireEvent.mouseUp(document, { clientX: 400, clientY: 0 });
    });

    expect(warnsBeforeLeaving()).toBe(true);
  });

  it('follows the grid width again after leaving the tab mid drag', async () => {
    const { rerender } = render(dashboard());
    await resizeTo(LG);
    fireEvent.click(screen.getByText('Edit'));

    const handle = dragHandleOf('HELP_CENTER');
    await act(async () => {
      fireEvent.mouseDown(handle, { clientX: 0, clientY: 0, button: 0 });
    });
    await act(async () => {
      fireEvent.mouseMove(document, { clientX: 400, clientY: 0 });
    });

    mocks.query = { resourceCategory: 'Node' };
    rerender(dashboard());
    fireEvent.mouseUp(document, { clientX: 400, clientY: 0 });
    mocks.query = {};
    rerender(dashboard());
    await resizeTo(MD);

    expect(placement('HELP_CENTER')).toEqual({ left: 606, top: 418, width: 293, height: 310 });

    const saved = await save();
    expect(saved.lg.find(({ i }) => i === 'HELP_CENTER')).toMatchObject({ x: 0, w: 3, h: 2 });
  });

  it('falls back to the default breakpoint layout when saved preferences only include some breakpoints', async () => {
    mocks.prefs.dashboardPreferences = {
      lg: removeWidgetFromLayout(DEFAULT_LAYOUT, 'lg', 'HELP_CENTER').lg,
    };
    render(dashboard());
    await resizeTo(LG);
    expect(screen.queryByTestId('HELP_CENTER')).not.toBeInTheDocument();

    await resizeTo(MD);
    expect(placement('HELP_CENTER')).toEqual({ left: 606, top: 418, width: 293, height: 310 });
  });
});
