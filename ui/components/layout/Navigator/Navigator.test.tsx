import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { PINNED_NAV_ITEMS_STORAGE_KEY } from '@/utils/hooks/usePinnedNavItems';

const dispatchMock = vi.fn();
const useMediaQueryMock = vi.fn(() => false);

const stateContainer: {
  isDrawerCollapsed: boolean;
  catalogVisibility: boolean;
  meshAdapters: any[];
  extraComponents: any[];
  asPath: string;
} = {
  isDrawerCollapsed: false,
  catalogVisibility: true,
  meshAdapters: [],
  extraComponents: [],
  asPath: '/',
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
  useRouter: () => ({ asPath: stateContainer.asPath, push: vi.fn() }),
}));

vi.mock('next/link', () => ({
  default: ({ href, children, onClick, ...props }: any) => (
    <a
      href={href}
      onClick={(e) => {
        e.preventDefault();
        onClick?.(e);
      }}
      {...props}
    >
      {children}
    </a>
  ),
}));

vi.mock('@sistent/sistent', () => ({
  styled: (Base: any) => () => Base,
  CustomTooltip: ({ children }: any) => <>{children}</>,
  IconButton: React.forwardRef<HTMLButtonElement, any>(
    ({ children, pinned: _pinned, ...props }, ref) => (
      <button ref={ref} type="button" {...props}>
        {children}
      </button>
    ),
  ),
  PinIcon: ({ ...props }: any) => <svg data-testid="pin-icon" {...props} />,
  OutlinedPinIcon: ({ ...props }: any) => <svg data-testid="outlined-pin-icon" {...props} />,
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
    providerPayload: any;
    constructor(caps: any) {
      this.providerPayload = caps;
    }
    get providerCapabilities() {
      return Array.isArray(this.providerPayload?.capabilities)
        ? this.providerPayload.capabilities
        : [];
    }
    isNavigatorComponentEnabled() {
      return true;
    }
  },
}));

vi.mock('../../../constants/navigator', () => ({
  CONFIGURATION: 'CONFIGURATION',
  DASHBOARD: 'DASHBOARD',
  CATALOG: 'CATALOG',
  DESIGN: 'design',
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
    NavigatorListItemIII: ({ isActive, children, ...props }: any) => (
      <div data-active={String(Boolean(isActive))} {...props}>
        {children}
      </div>
    ),
    RootDiv: make(),
    SecondaryDivider: make(),
    SideBarListItem: ({
      children,
      component: Component,
      href,
      onClick,
      isActive,
      ...props
    }: any) =>
      Component ? (
        <Component href={href} onClick={onClick} data-active={String(Boolean(isActive))} {...props}>
          {children}
        </Component>
      ) : (
        <div onClick={onClick} data-active={String(Boolean(isActive))} {...props}>
          {children}
        </div>
      ),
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
        capabilities: [{ feature: 'persist-meshery-patterns' }],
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

vi.mock('./navigatorComponents', () => ({
  getNavigatorComponents: (providerUiAccessControl: any) => [
    {
      id: 'DASHBOARD',
      title: 'Dashboard',
      icon: <span data-testid="dash-icon">D</span>,
      hovericon: <span data-testid="dash-hover-icon">D</span>,
      href: '/',
      show: providerUiAccessControl.isNavigatorComponentEnabled(['DASHBOARD']),
      link: true,
      submenu: true,
    },
    {
      id: 'CONFIGURATION',
      title: 'Configuration',
      icon: <span data-testid="config-icon">C</span>,
      hovericon: <span data-testid="config-hover-icon">C</span>,
      href: '/configuration',
      show: providerUiAccessControl.isNavigatorComponentEnabled(['CONFIGURATION']),
      link: true,
      submenu: true,
      children: [
        {
          id: 'design',
          title: 'Designs',
          icon: <span data-testid="design-icon">d</span>,
          href: '/configuration/designs',
          show: providerUiAccessControl.isNavigatorComponentEnabled(['CONFIGURATION', 'design']),
          link: true,
        },
        {
          id: 'CATALOG',
          title: 'Catalog',
          icon: <span data-testid="catalog-icon">c</span>,
          href: '/configuration/catalog',
          show: providerUiAccessControl.isNavigatorComponentEnabled(['CONFIGURATION', 'CATALOG']),
          link: true,
        },
      ],
    },
    ...stateContainer.extraComponents,
  ],
}));

import Navigator from './Navigator';

describe('Navigator', () => {
  beforeEach(() => {
    window.localStorage.clear();
    dispatchMock.mockReset();
    useMediaQueryMock.mockReset().mockReturnValue(false);
    stateContainer.isDrawerCollapsed = false;
    stateContainer.catalogVisibility = true;
    stateContainer.meshAdapters = [];
    stateContainer.extraComponents = [];
    stateContainer.asPath = '/';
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

  describe('Navigator Favorites integration', () => {
    const lifecycleCategory = (extraChildren: any[] = []) => ({
      id: 'LIFECYCLE',
      title: 'Lifecycle',
      icon: <span data-testid="lifecycle-icon">L</span>,
      href: '/management/connections',
      show: true,
      link: true,
      submenu: true,
      children: [
        {
          id: 'SERVICE_MESH',
          title: 'Adapters',
          icon: <span data-testid="adapters-icon">A</span>,
          href: '/management/adapter',
          show: true,
          link: true,
        },
        ...extraChildren,
      ],
    });
    const syntheticAdapter = (title: string) => ({
      id: title,
      title,
      href: '/management/adapter',
      show: true,
      link: true,
    });

    it('pins, unpins from Favorites, and updates localStorage and aria metadata', async () => {
      render(<Navigator />);
      await screen.findByTestId('config-icon');

      const pinButton = screen.getByTestId('pin-button-DASHBOARD');
      expect(pinButton).toHaveAttribute('aria-pressed', 'false');
      expect(pinButton).toHaveAttribute('aria-label', 'Pin Dashboard to Favorites');

      fireEvent.click(pinButton);
      const favoriteItem = await screen.findByTestId('favorite-DASHBOARD');
      expect(favoriteItem.closest('a')).toHaveAttribute('href', '/');
      expect(pinButton).toHaveAttribute('aria-pressed', 'true');
      expect(pinButton).toHaveAttribute('aria-label', 'Unpin Dashboard from Favorites');
      expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([
        'DASHBOARD',
      ]);

      fireEvent.click(screen.getByTestId('unpin-button-DASHBOARD'));
      expect(screen.queryByTestId('favorite-DASHBOARD')).not.toBeInTheDocument();
      expect(screen.getByTestId('favorites-empty-state')).toBeInTheDocument();
      expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([]);
    });

    it('persists across remount, preserves order, deduplicates, and preserves unresolved IDs in storage', async () => {
      window.localStorage.setItem(
        PINNED_NAV_ITEMS_STORAGE_KEY,
        JSON.stringify(['CATALOG', 'DASHBOARD', 'DASHBOARD', 'NON_EXISTENT_ID']),
      );

      const { unmount } = render(<Navigator />);
      await screen.findByTestId('favorite-CATALOG');
      expect(screen.getAllByTestId('favorite-DASHBOARD')).toHaveLength(1);
      expect(screen.queryByTestId('favorite-NON_EXISTENT_ID')).not.toBeInTheDocument();
      expect(
        screen.getAllByTestId(/^favorite-/).map((el) => el.getAttribute('data-testid')),
      ).toEqual(['favorite-CATALOG', 'favorite-DASHBOARD']);
      expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toContain(
        'NON_EXISTENT_ID',
      );

      unmount();
      render(<Navigator />);
      expect(await screen.findByTestId('favorite-CATALOG')).toBeInTheDocument();
    });

    it('supports keyboard Enter/Space toggling and hides pin controls when collapsed', async () => {
      const user = userEvent.setup();
      render(<Navigator />);
      await screen.findByTestId('config-icon');

      const pinButton = screen.getByTestId('pin-button-DASHBOARD');
      pinButton.focus();
      await user.keyboard('{Enter}');
      expect(await screen.findByTestId('favorite-DASHBOARD')).toBeInTheDocument();
      expect(pinButton).toHaveAttribute('aria-pressed', 'true');

      await user.keyboard('{ }');
      expect(screen.queryByTestId('favorite-DASHBOARD')).not.toBeInTheDocument();
      expect(pinButton).toHaveAttribute('aria-pressed', 'false');
    });

    it('pins nested children, places pin buttons directly inside unique row wrappers, and gates on show/collapsed state', async () => {
      stateContainer.extraComponents = [
        {
          id: 'HIDDEN_LEAF',
          title: 'Hidden Leaf',
          href: '/hidden',
          show: false,
          link: true,
        },
        {
          id: 'UNDEFINED_SHOW_LEAF',
          title: 'Undefined Show Leaf',
          href: '/undef',
          link: true,
        },
      ];

      const { unmount } = render(<Navigator />);
      await screen.findByTestId('config-icon');

      expect(screen.queryByTestId('pin-button-HIDDEN_LEAF')).not.toBeInTheDocument();
      expect(screen.getByTestId('pin-button-UNDEFINED_SHOW_LEAF')).toBeInTheDocument();
      expect(screen.queryByTestId('pin-button-design')).not.toBeInTheDocument();

      const topPin = screen.getByTestId('pin-button-DASHBOARD');
      const topWrapper = screen.getByTestId('nav-row-DASHBOARD');
      expect(topWrapper).toHaveAttribute('data-nav-row-wrapper');
      expect(topPin).toHaveAttribute('aria-pressed', 'false');

      fireEvent.click(screen.getByTestId('CONFIGURATION'));
      const designsPin = await screen.findByTestId('pin-button-design');
      const designsWrapper = await screen.findByTestId('nav-row-design');
      expect(designsWrapper).toHaveAttribute('data-nav-row-wrapper');
      expect(designsPin).toHaveAttribute('aria-pressed', 'false');

      fireEvent.click(designsPin);
      expect(await screen.findByTestId('favorite-design')).toBeInTheDocument();
      expect(screen.getAllByTestId('nav-row-design')).toHaveLength(1);
      expect(screen.getAllByTestId('favorites-row-design')).toHaveLength(1);

      unmount();
      stateContainer.isDrawerCollapsed = true;
      render(<Navigator />);
      await screen.findByTestId('favorite-design');
      expect(screen.queryByTestId('pin-button-DASHBOARD')).not.toBeInTheDocument();
      expect(screen.queryByTestId('unpin-button-design')).not.toBeInTheDocument();
    });

    it('pins static Adapters (SERVICE_MESH) to /management/adapter without attaching production meshAdapters', async () => {
      stateContainer.extraComponents = [lifecycleCategory()];
      stateContainer.meshAdapters = [{ name: 'Istio', adapterLocation: 'meshery-istio:10000' }];

      render(<Navigator />);
      await screen.findByTestId('lifecycle-icon');
      fireEvent.click(screen.getByTestId('LIFECYCLE'));

      const adaptersPin = await screen.findByTestId('pin-button-SERVICE_MESH');
      expect(screen.queryByTestId('pin-button-meshery-istio:10000')).not.toBeInTheDocument();

      fireEvent.click(adaptersPin);
      const favoriteItem = await screen.findByTestId('favorite-SERVICE_MESH');
      expect(favoriteItem.closest('a')).toHaveAttribute('href', '/management/adapter');
    });

    it('activates only the selected encoded adapter and updates the title', async () => {
      const istioLocation = 'meshery-istio:10000';
      const linkerdLocation = 'http://localhost:10001/linkerd?env=dev&mode=a';
      stateContainer.extraComponents = [
        lifecycleCategory([syntheticAdapter('Istio'), syntheticAdapter('Linkerd')]),
      ];
      stateContainer.meshAdapters = [
        { name: 'Istio', adapterLocation: istioLocation },
        { name: 'Linkerd', adapterLocation: linkerdLocation },
      ];
      window.localStorage.setItem(
        PINNED_NAV_ITEMS_STORAGE_KEY,
        JSON.stringify([istioLocation, linkerdLocation]),
      );
      stateContainer.asPath = `/management/adapter?adapter=${encodeURIComponent(linkerdLocation)}`;

      render(<Navigator />);
      await screen.findByTestId('lifecycle-icon');
      fireEvent.click(screen.getByTestId('LIFECYCLE'));

      const istioRow = await screen.findByTestId(`nav-row-${istioLocation}`);
      const linkerdRow = await screen.findByTestId(`nav-row-${linkerdLocation}`);
      expect(istioRow.querySelector('[data-active]')).toHaveAttribute('data-active', 'false');
      expect(linkerdRow.querySelector('[data-active]')).toHaveAttribute('data-active', 'true');

      expect(
        screen.getByTestId(`favorites-row-${linkerdLocation}`).querySelector('[data-active]'),
      ).toHaveAttribute('data-active', 'true');
      expect(
        screen.getByTestId(`favorites-row-${istioLocation}`).querySelector('[data-active]'),
      ).toHaveAttribute('data-active', 'false');
      expect(dispatchMock).toHaveBeenCalledWith({
        type: 'ui/updateTitle',
        payload: { title: `Management - ${linkerdLocation}` },
      });
    });

    it.each([
      ['canonical adapterLocation', 'meshery-istio:10000'],
      ['special URL characters', 'http://localhost:10000/istio?env=dev&mode=a#1'],
    ])('encodes %s for synthetic dynamic adapter children', async (_label, location) => {
      stateContainer.extraComponents = [lifecycleCategory([syntheticAdapter('Istio')])];
      stateContainer.meshAdapters = [{ name: 'Istio', adapterLocation: location }];

      render(<Navigator />);
      await screen.findByTestId('lifecycle-icon');
      fireEvent.click(screen.getByTestId('LIFECYCLE'));

      fireEvent.click(await screen.findByTestId(`pin-button-${location}`));
      const favoriteItem = await screen.findByTestId(`favorite-${location}`);
      expect(favoriteItem.closest('a')).toHaveAttribute(
        'href',
        `/management/adapter?adapter=${encodeURIComponent(location)}`,
      );
      expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([
        location,
      ]);
    });

    it('skips dynamic adapter entries with missing or blank adapterLocation', async () => {
      stateContainer.extraComponents = [lifecycleCategory([syntheticAdapter('Istio')])];
      stateContainer.meshAdapters = [
        { name: 'Istio' },
        { name: 'Istio', adapterLocation: '' },
        { name: 'Istio', adapterLocation: '   ' },
      ];

      render(<Navigator />);
      await screen.findByTestId('lifecycle-icon');
      fireEvent.click(screen.getByTestId('LIFECYCLE'));

      expect(screen.queryByTestId('pin-button-undefined')).not.toBeInTheDocument();
      expect(screen.queryByTestId('pin-button-')).not.toBeInTheDocument();
      expect(screen.queryByTestId('pin-button-   ')).not.toBeInTheDocument();
    });
  });
});
