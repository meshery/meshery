import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const dispatchMock = vi.fn();
const routerPushMock = vi.fn();
let mockAsPath = '/';
const useMediaQueryMock = vi.fn(() => false);

const stateContainer: {
  isDrawerCollapsed: boolean;
  catalogVisibility: boolean;
  meshAdapters: any[];
} = {
  isDrawerCollapsed: false,
  catalogVisibility: true,
  meshAdapters: [],
};

vi.mock('react-redux', () => ({
  useDispatch: () => dispatchMock,
  useSelector: (sel: any) =>
    sel({
      ui: {
        isDrawerCollapsed: stateContainer.isDrawerCollapsed,
        catalogVisibility: stateContainer.catalogVisibility,
      },
      adapter: { meshAdapters: stateContainer.meshAdapters },
    }),
  Provider: ({ children }: any) => <>{children}</>,
}));

vi.mock('next/router', () => ({
  useRouter: () => ({ asPath: mockAsPath, push: routerPushMock }),
}));

vi.mock('next/link', () => ({
  default: ({ href, children }: any) => <a href={href}>{children}</a>,
}));

vi.mock('@sistent/sistent', () => ({
  CustomTooltip: ({ children }: any) => <>{children}</>,
  ListItemIcon: ({ children }: any) => <div>{children}</div>,
  Grow: ({ children, in: open }: any) => (open ? <div>{children}</div> : null),
  ListItem: ({ children, button, ...props }: any) => (
    <div {...(button ? { role: 'button' } : {})} {...props}>
      {children}
    </div>
  ),
  List: ({ children }: any) => <ul>{children}</ul>,
  Collapse: ({ children, in: open }: any) => (open ? <div>{children}</div> : null),
  Box: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  NoSsr: ({ children }: any) => <>{children}</>,
  ClickAwayListener: ({ children, onClickAway }: any) => (
    <div>
      <button data-testid="click-away-trigger" type="button" onClick={onClickAway} />
      {children}
    </div>
  ),
  Zoom: ({ children, in: open }: any) => (open ? <div>{children}</div> : null),
  HelpOutlinedIcon: () => <svg data-testid="help-outlined" />,
  LeftArrowIcon: () => <svg data-testid="left-arrow" />,
  ExternalLinkIcon: () => <svg data-testid="external-link" />,
  OpenInNewIcon: () => <svg data-testid="open-in-new" />,
  RemoveIcon: () => <svg data-testid="remove" />,
  useTheme: () => ({
    breakpoints: { down: vi.fn((breakpoint: string) => breakpoint) },
    palette: {
      icon: { default: '#000', brand: '#brand' },
      background: {
        constant: { white: '#fff' },
        brand: { default: '#brand-default' },
      },
      common: { white: '#fff' },
      navigation: { secondary: '#nav-secondary', active: '#nav-active', hover: '#nav-hover' },
    },
  }),
  SlackIcon: () => <svg data-testid="slack-icon" />,
  FileIcon: () => <svg data-testid="file-icon" />,
  GithubIcon: () => <svg data-testid="github-icon" />,
  DiscussForumIcon: () => <svg data-testid="discuss-forum-icon" />,
  useMediaQuery: () => useMediaQueryMock(),
}));

vi.mock('../../meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <>{children}</>,
}));

vi.mock('@/components/console/MinimizedConsoles', () => ({
  default: () => null,
}));

vi.mock('../../../utils/ExtensionPointSchemaValidator', () => ({
  default: () => {
    return (extensions: any[] = []) => extensions;
  },
}));

vi.mock('../../../css/disableComponent.styles', () => ({
  cursorNotAllowed: {},
  disabledStyle: {},
}));

vi.mock('../../../utils/disabledComponents', () => ({
  ProviderUiAccessControl: class {
    constructor(_caps: any) {}
    isNavigatorComponentEnabled() {
      return true;
    }
    providerCapabilities = [];
  },
}));

vi.mock('../../../constants/navigator', () => ({
  CONFIGURATION: 'CONFIGURATION',
  DASHBOARD: 'DASHBOARD',
  CATALOG: 'CATALOG',
  LIFECYCLE: 'LIFECYCLE',
  SERVICE_MESH: 'SERVICE_MESH',
  TOGGLER: 'TOGGLER',
}));

vi.mock('../../../css/icons.styles', () => ({
  iconSmall: {},
}));

vi.mock('@/utils/can', () => ({
  default: () => true,
}));

vi.mock('../../general/style', () => {
  const make = (testId?: string) => {
    const Mock = ({ children, ...props }: any) => (
      <div {...(testId ? { 'data-testid': testId } : {})} {...props}>
        {children}
      </div>
    );
    return Mock;
  };
  return {
    HideScrollbar: make('hide-scrollbar'),
    LinkContainer: make(),
    ListIconSide: make(),
    MainListIcon: make(),
    MainLogo: ({ src, onClick }: any) => (
      <img data-testid="main-logo" src={src} onClick={onClick} />
    ),
    MainLogoCollapsed: ({ src, onClick }: any) => (
      <img data-testid="main-logo-collapsed" src={src} onClick={onClick} />
    ),
    MainLogoText: ({ src, onClick }: any) => (
      <img data-testid="main-logo-text" src={src} onClick={onClick} />
    ),
    MainLogoTextCollapsed: ({ src, onClick }: any) => (
      <img data-testid="main-logo-text-collapsed" src={src} onClick={onClick} />
    ),
    NavigatorList: make('nav-list'),
    NavigatorListItem: make(),
    NavigatorListItemII: make(),
    NavigatorListItemIII: ({
      children,
      isActive,
      isDrawerCollapsed: _isDrawerCollapsed,
      isShow: _isShow,
      depth: _depth,
      permissionKey: _permissionKey,
      permissionAction: _permissionAction,
      ...props
    }: any) => (
      <div data-is-active={String(Boolean(isActive))} {...props}>
        {children}
      </div>
    ),
    RootDiv: make(),
    SecondaryDivider: make(),
    SideBarListItem: make(),
    SideBarText: make(),
    StyledListItem: ({ children, component, onClick, ...props }: any) => {
      const Comp = component || 'div';
      return (
        <Comp {...props} onClick={onClick} data-testid="title-link">
          {children}
        </Comp>
      );
    },
    NavigatorLink: make(),
    NavigatorHelpIcons: make(),
    HelpListItem: make(),
    HelpButton: ({ children, onClick }: any) => (
      <button data-testid="help-button" type="button" onClick={onClick}>
        {children}
      </button>
    ),
    ChevronButtonWrapper: ({ children, ...props }: any) => (
      <div data-testid="chevron-wrapper" {...props}>
        {children}
      </div>
    ),
    FixedSidebarFooter: make('sidebar-footer'),
    SidebarDrawer: ({ children, isCollapsed }: any) => (
      <aside data-testid="sidebar-drawer" data-collapsed={String(Boolean(isCollapsed))}>
        {children}
      </aside>
    ),
    ExpandMore: () => <svg data-testid="expand-more" />,
  };
});

// fake user RTK-style helpers
vi.mock('@/rtk-query/user', () => ({
  getProviderCapabilities: vi.fn(() =>
    Promise.resolve({
      data: {
        providerUrl: '',
        extensions: {
          navigator: [
            {
              id: 'kanvas',
              title: 'Kanvas',
              icon: '/provider/navigator/img/kanvas-icon.svg',
              href: '/meshmap',
              show: true,
            },
          ],
        },
      },
      isSuccess: true,
      isError: false,
    }),
  ),
  getSystemVersion: vi.fn(() =>
    Promise.resolve({
      data: {
        build: '1.0.0',
        latest: '1.0.0',
        outdated: false,
        commitsha: 'abc',
        release_channel: 'stable',
      },
      isSuccess: true,
      isError: false,
    }),
  ),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  toggleDrawer: (payload: any) => ({ type: 'ui/toggleDrawer', payload }),
  updateBetaBadge: (payload: any) => ({ type: 'ui/updateBetaBadge', payload }),
  updateExtensionType: (payload: any) => ({ type: 'ui/updateExtensionType', payload }),
  updateProviderCapabilities: (payload: any) => ({
    type: 'ui/updateProviderCapabilities',
    payload,
  }),
  updateTitle: (payload: any) => ({ type: 'ui/updateTitle', payload }),
}));

vi.mock('@/store/slices/adapter', () => ({
  setAdapter: (payload: any) => ({ type: 'adapter/setAdapter', payload }),
}));

const defaultNavigatorComponents = () => [
  {
    id: 'DASHBOARD',
    title: 'Dashboard',
    icon: <span data-testid="dash-icon">D</span>,
    hovericon: <span data-testid="dash-hover-icon">D</span>,
    href: '/',
    show: true,
    link: true,
    submenu: true,
  },
  {
    id: 'CONFIGURATION',
    title: 'Configuration',
    icon: <span data-testid="config-icon">C</span>,
    hovericon: <span data-testid="config-hover-icon">C</span>,
    href: '/configuration',
    show: true,
    link: true,
    submenu: true,
    children: [
      {
        id: 'Designs',
        title: 'Designs',
        icon: <span data-testid="design-icon">d</span>,
        href: '/configuration/designs',
        link: true,
      },
      {
        id: 'CATALOG',
        title: 'Catalog',
        icon: <span data-testid="catalog-icon">c</span>,
        href: '/configuration/catalog',
        link: true,
      },
    ],
  },
];

let navigatorComponentsFactory = defaultNavigatorComponents;

vi.mock('./navigatorComponents', () => ({
  getNavigatorComponents: () => navigatorComponentsFactory(),
}));

import Navigator from './Navigator';

describe('Navigator', () => {
  beforeEach(() => {
    dispatchMock.mockReset();
    routerPushMock.mockReset();
    mockAsPath = '/';
    navigatorComponentsFactory = defaultNavigatorComponents;
    useMediaQueryMock.mockReset().mockReturnValue(false);
    stateContainer.isDrawerCollapsed = false;
    stateContainer.catalogVisibility = true;
    stateContainer.meshAdapters = [];
  });

  it('renders the sidebar drawer wrapper and logo', () => {
    render(<Navigator />);
    expect(screen.getByTestId('sidebar-drawer')).toBeInTheDocument();
    expect(screen.getByTestId('main-logo')).toHaveAttribute(
      'src',
      '/static/img/meshery-logo/meshery-logo.png',
    );
  });

  it('renders the collapsed logos when the drawer is collapsed', () => {
    stateContainer.isDrawerCollapsed = true;
    render(<Navigator />);
    expect(screen.getByTestId('main-logo-collapsed')).toBeInTheDocument();
    expect(screen.getByTestId('main-logo-text-collapsed')).toBeInTheDocument();
  });

  it('marks the sidebar as collapsed via data-collapsed when collapsed', () => {
    stateContainer.isDrawerCollapsed = true;
    render(<Navigator />);
    expect(screen.getByTestId('sidebar-drawer')).toHaveAttribute('data-collapsed', 'true');
  });

  it('dispatches toggleDrawer when on a small screen and the drawer is not yet collapsed', () => {
    useMediaQueryMock.mockReturnValue(true);
    stateContainer.isDrawerCollapsed = false;
    render(<Navigator />);
    expect(dispatchMock.mock.calls.some(([action]) => action?.type === 'ui/toggleDrawer')).toBe(
      true,
    );
  });

  it('collapses the open drawer when clicking away on a small screen', () => {
    useMediaQueryMock.mockReturnValue(true);
    stateContainer.isDrawerCollapsed = false;
    render(<Navigator />);
    dispatchMock.mockClear();

    fireEvent.click(screen.getByTestId('click-away-trigger'));

    expect(dispatchMock).toHaveBeenCalledWith({
      type: 'ui/toggleDrawer',
      payload: { isDrawerCollapsed: true },
    });
  });

  it('renders the chevron and version footer area', () => {
    render(<Navigator />);
    expect(screen.getByTestId('sidebar-footer')).toBeInTheDocument();
    expect(screen.getByTestId('chevron-wrapper')).toBeInTheDocument();
  });

  it('renders an expand/collapse caret only for nav items that have children', async () => {
    render(<Navigator />);
    // The list populates once provider capabilities resolve; wait for the parent row.
    await screen.findByTestId('config-icon');
    // The mocked navigator list has one leaf item (DASHBOARD, no children) and one
    // parent item (CONFIGURATION, with children). The caret is gated on children, so
    // leaf items must not render one - this keeps the caret button out of leaf anchors.
    expect(screen.getByTestId('dash-icon')).toBeInTheDocument();
    expect(screen.queryAllByTestId('expand-more')).toHaveLength(1);
  });

  it('keeps extension icons aligned when hovered', async () => {
    render(<Navigator />);
    const kanvasIcon = await screen.findByRole('img', { name: 'Kanvas icon' });
    const styleBeforeHover = kanvasIcon.getAttribute('style');

    fireEvent.mouseOver(kanvasIcon);

    expect(kanvasIcon).toHaveAttribute('style', styleBeforeHover);
    expect(kanvasIcon.style.transform).toBe('');
    expect(kanvasIcon.style.top).toBe('');
    expect(kanvasIcon.style.right).toBe('');
  });

  describe('lifecycle adapter routing', () => {
    beforeEach(() => {
      navigatorComponentsFactory = () => [
        {
          id: 'LIFECYCLE',
          title: 'Lifecycle',
          icon: <span data-testid="lifecycle-icon">L</span>,
          href: '/management/connections',
          show: true,
          link: true,
          submenu: true,
          children: [
            {
              id: 'istio',
              title: 'Istio',
              icon: <span data-testid="istio-icon">I</span>,
              href: '/management',
              show: true,
              link: false,
            },
            {
              id: 'linkerd',
              title: 'Linkerd',
              icon: <span data-testid="linkerd-icon">K</span>,
              href: '/management?adapter=legacy',
              show: true,
              link: true,
            },
            {
              id: 'SERVICE_MESH',
              title: 'Adapters',
              icon: <span data-testid="adapters-icon">A</span>,
              href: '/management/adapter',
              show: true,
              link: true,
            },
          ],
        },
      ];
    });

    const renderExpandedLifecycle = async () => {
      render(<Navigator />);
      const lifecycleItem = await screen.findByTestId('LIFECYCLE');
      fireEvent.click(lifecycleItem);
    };

    it('routes adapter children with encoded adapter_location to /management/adapter', async () => {
      stateContainer.meshAdapters = [{ name: 'ISTIO', adapter_location: 'localhost:10000' }];

      await renderExpandedLifecycle();
      const adapterItem = await screen.findByTestId('localhost:10000');

      fireEvent.click(adapterItem);

      expect(dispatchMock).toHaveBeenCalledWith({
        type: 'adapter/setAdapter',
        payload: { selectedAdapter: 'localhost:10000' },
      });
      expect(routerPushMock).toHaveBeenCalledTimes(1);
      expect(routerPushMock).toHaveBeenCalledWith('/management/adapter?adapter=localhost%3A10000');
    });

    it('falls back to /management/adapter when adapter_location is falsy', async () => {
      stateContainer.meshAdapters = [{ name: 'ISTIO', adapter_location: '' }];

      await renderExpandedLifecycle();
      const fallbackItem = await screen.findByText('Management -');

      fireEvent.click(fallbackItem);

      expect(dispatchMock).toHaveBeenCalledWith({
        type: 'adapter/setAdapter',
        payload: { selectedAdapter: '' },
      });
      expect(routerPushMock).toHaveBeenCalledTimes(1);
      expect(routerPushMock).toHaveBeenCalledWith('/management/adapter');
    });

    it('routes handleAdapterClick to /management/adapter once when link is false', async () => {
      await renderExpandedLifecycle();
      const istioItem = await screen.findByTestId('istio');

      fireEvent.click(istioItem);

      expect(dispatchMock).toHaveBeenCalledWith({
        type: 'adapter/setAdapter',
        payload: { selectedAdapter: 'istio' },
      });
      expect(routerPushMock).toHaveBeenCalledTimes(1);
      expect(routerPushMock).toHaveBeenCalledWith('/management/adapter');
    });

    it('normalizes legacy /management?adapter=... href and avoids duplicate router.push calls', async () => {
      await renderExpandedLifecycle();
      const linkerdItem = await screen.findByTestId('linkerd');

      fireEvent.click(linkerdItem);

      expect(dispatchMock).toHaveBeenCalledWith({
        type: 'adapter/setAdapter',
        payload: { selectedAdapter: 'linkerd' },
      });
      expect(routerPushMock).toHaveBeenCalledTimes(1);
      expect(routerPushMock).toHaveBeenCalledWith('/management/adapter?adapter=legacy');
    });

    it('strips query params when computing isActive for adapter routes', async () => {
      mockAsPath = '/management/adapter?adapter=localhost%3A10000';
      stateContainer.meshAdapters = [{ name: 'ISTIO', adapter_location: 'localhost:10000' }];

      await renderExpandedLifecycle();
      const adaptersItem = await screen.findByTestId('SERVICE_MESH');
      const adapterChildItem = screen.getByTestId('localhost:10000');

      expect(adaptersItem).toHaveAttribute('data-is-active', 'true');
      expect(adapterChildItem).toHaveAttribute('data-is-active', 'true');
    });
  });
});
