import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { PINNED_NAV_ITEMS_STORAGE_KEY } from '@/utils/hooks/usePinnedNavItems';

const stateContainer: {
  providerPayload: Record<string, any>;
} = {
  providerPayload: {
    capabilities: [{ feature: 'persist-meshery-patterns', endpoint: '/api/pattern' }],
  },
};

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (sel: any) =>
    sel({
      ui: { isDrawerCollapsed: false, catalogVisibility: true },
      adapter: { meshAdapters: [] },
    }),
}));

vi.mock('next/router', () => ({
  useRouter: () => ({ asPath: '/', push: vi.fn() }),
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
  PinIcon: (props: any) => <svg data-testid="pin-icon" {...props} />,
  OutlinedPinIcon: (props: any) => <svg data-testid="outlined-pin-icon" {...props} />,
  ListItemIcon: ({ children }: any) => <div>{children}</div>,
  Grow: ({ children, in: open }: any) => (open ? <div>{children}</div> : null),
  ListItem: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  List: ({ children }: any) => <ul>{children}</ul>,
  Collapse: ({ children, in: open }: any) => (open ? <div>{children}</div> : null),
  Box: ({ children, ...props }: any) => <div {...props}>{children}</div>,
  NoSsr: ({ children }: any) => <>{children}</>,
  ClickAwayListener: ({ children }: any) => <>{children}</>,
  Zoom: ({ children }: any) => <>{children}</>,
  HelpOutlinedIcon: () => <svg />,
  LeftArrowIcon: () => <svg />,
  ExternalLinkIcon: () => <svg />,
  OpenInNewIcon: () => <svg />,
  RemoveIcon: () => <svg />,
  SlackIcon: () => <svg />,
  FileIcon: () => <svg />,
  GithubIcon: () => <svg />,
  DiscussForumIcon: () => <svg />,
  useMediaQuery: () => false,
  useTheme: () => ({
    breakpoints: { down: vi.fn((bp: string) => bp) },
    palette: {
      icon: { default: '#000', brand: '#brand' },
      background: { constant: { white: '#fff' }, brand: { default: '#brand-default' } },
      common: { white: '#fff' },
      navigation: { secondary: '#nav-secondary', active: '#nav-active', hover: '#nav-hover' },
    },
  }),
}));

vi.mock('../../meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <>{children}</>,
}));
vi.mock('@/components/console/MinimizedConsoles', () => ({ default: () => null }));
vi.mock('../../../utils/ExtensionPointSchemaValidator', () => ({
  default:
    () =>
    (extensions: any[] = []) =>
      extensions,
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
    isNavigatorComponentEnabled(path: string[]) {
      if (!this.providerPayload?.restrictedAccess?.isMesheryUIRestricted) {
        return true;
      }
      const result = path.reduce(
        (acc, key) => (acc && typeof acc === 'object' ? acc[key] : undefined),
        this.providerPayload?.restrictedAccess?.allowedComponents?.navigator,
      );
      if (result && typeof result === 'object') {
        return Object.keys(result).length > 0;
      }
      return Boolean(result);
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
vi.mock('../../../css/icons.styles', () => ({ iconSmall: {} }));
vi.mock('@/utils/can', () => ({ default: () => true }));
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
    MainLogo: make(),
    MainLogoCollapsed: make(),
    MainLogoText: make(),
    MainLogoTextCollapsed: make(),
    NavigatorList: make(),
    NavigatorListItem: make(),
    NavigatorListItemII: make(),
    NavigatorListItemIII: make(),
    RootDiv: make(),
    SecondaryDivider: make(),
    SideBarListItem: ({ children, component: Component, href, onClick, ...props }: any) =>
      Component ? (
        <Component href={href} onClick={onClick} {...props}>
          {children}
        </Component>
      ) : (
        <div onClick={onClick} {...props}>
          {children}
        </div>
      ),
    SideBarText: make(),
    StyledListItem: make(),
    NavigatorLink: make(),
    NavigatorHelpIcons: make(),
    HelpListItem: make(),
    HelpButton: ({ children, onClick }: any) => (
      <button type="button" onClick={onClick}>
        {children}
      </button>
    ),
    ChevronButtonWrapper: make(),
    FixedSidebarFooter: make(),
    SidebarDrawer: make(),
    ExpandMore: () => <svg />,
  };
});
vi.mock('@/rtk-query/user', () => ({
  getProviderCapabilities: vi.fn(() =>
    Promise.resolve({
      data: { providerUrl: '', extensions: { navigator: [] }, ...stateContainer.providerPayload },
      isSuccess: true,
      isError: false,
    }),
  ),
  getSystemVersion: vi.fn(() =>
    Promise.resolve({
      data: { build: '1.0.0', latest: '1.0.0', outdated: false, commitsha: 'abc' },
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
      icon: <span>D</span>,
      href: '/',
      show: providerUiAccessControl.isNavigatorComponentEnabled(['DASHBOARD']),
      link: true,
      submenu: true,
    },
    {
      id: 'CONFIGURATION',
      title: 'Configuration',
      icon: <span data-testid="config-icon">C</span>,
      href: '/configuration',
      show: providerUiAccessControl.isNavigatorComponentEnabled(['CONFIGURATION']),
      link: true,
      submenu: true,
      children: [
        {
          id: 'design',
          title: 'Designs',
          icon: <span>d</span>,
          href: '/configuration/designs',
          show: providerUiAccessControl.isNavigatorComponentEnabled(['CONFIGURATION', 'design']),
          link: true,
        },
        {
          id: 'CATALOG',
          title: 'Catalog',
          icon: <span>c</span>,
          href: '/configuration/catalog',
          show: providerUiAccessControl.isNavigatorComponentEnabled(['CONFIGURATION', 'CATALOG']),
          link: true,
        },
      ],
    },
  ],
}));

import Navigator from './Navigator';

describe('Navigator favorites focus restoration & provider capabilities', () => {
  beforeEach(() => {
    window.localStorage.clear();
    stateContainer.providerPayload = {
      capabilities: [{ feature: 'persist-meshery-patterns', endpoint: '/api/pattern' }],
    };
  });

  it('restores focus to collapsed parent category or visible main-nav pin control when removing the final favorite', async () => {
    const user = userEvent.setup();
    window.localStorage.setItem(PINNED_NAV_ITEMS_STORAGE_KEY, JSON.stringify(['design']));
    render(<Navigator />);
    await screen.findByTestId('favorite-design');

    // Collapsed parent category receives focus when the final nested favorite is removed.
    screen.getByTestId('unpin-button-design').focus();
    await user.keyboard('{Enter}');
    expect(screen.getByTestId('CONFIGURATION').closest('a')).toHaveFocus();

    // Expanded item's main-nav pin button receives focus when visible.
    fireEvent.click(screen.getByTestId('CONFIGURATION'));
    fireEvent.click(await screen.findByTestId('pin-button-design'));
    (await screen.findByTestId('unpin-button-design')).focus();
    await user.keyboard('{Enter}');
    expect(screen.getByTestId('pin-button-design')).toHaveFocus();

    // Unpinning from main-nav keeps focus on main-nav.
    fireEvent.click(screen.getByTestId('pin-button-design'));
    await screen.findByTestId('favorite-design');
    screen.getByTestId('pin-button-design').focus();
    await user.keyboard('{Enter}');
    expect(screen.getByTestId('pin-button-design')).toHaveFocus();
  });

  it('does not focus a hidden main-nav control when restoring focus after final favorite removal', async () => {
    const user = userEvent.setup();
    window.localStorage.setItem(PINNED_NAV_ITEMS_STORAGE_KEY, JSON.stringify(['DASHBOARD']));
    render(<Navigator />);
    await screen.findByTestId('favorite-DASHBOARD');

    const mainPin = screen.getByTestId('pin-button-DASHBOARD');
    mainPin.style.display = 'none';
    screen.getByTestId('unpin-button-DASHBOARD').focus();
    await user.keyboard('{Enter}');

    expect(mainPin).not.toHaveFocus();
    expect(screen.getByTestId('DASHBOARD').closest('a')).toHaveFocus();
  });

  it.each([
    [
      'present',
      { capabilities: [{ feature: 'persist-meshery-patterns', endpoint: '/api/pattern' }] },
      true,
    ],
    ['absent', {}, false],
    ['unrelated', { capabilities: [{ feature: 'other-feature', endpoint: '/api/other' }] }, false],
    [
      'unauthorized',
      {
        capabilities: [{ feature: 'persist-meshery-patterns', endpoint: '/api/pattern' }],
        restrictedAccess: {
          isMesheryUIRestricted: true,
          allowedComponents: {
            navigator: {
              DASHBOARD: true,
              CONFIGURATION: { design: false, CATALOG: true },
            },
          },
        },
      },
      false,
    ],
  ])(
    'gates Designs visibility and Favorites resolution when capability is %s',
    async (_case, payload, expectedVisible) => {
      stateContainer.providerPayload = payload;
      window.localStorage.setItem(
        PINNED_NAV_ITEMS_STORAGE_KEY,
        JSON.stringify(['design', 'Designs']),
      );
      render(<Navigator />);
      await screen.findByTestId('config-icon');
      fireEvent.click(screen.getByTestId('CONFIGURATION'));

      if (expectedVisible) {
        expect(await screen.findByTestId('favorite-design')).toBeInTheDocument();
        expect(screen.getByTestId('pin-button-design')).toBeInTheDocument();
        expect(screen.queryByTestId('favorite-Designs')).not.toBeInTheDocument();
      } else {
        expect(screen.queryByTestId('favorite-design')).not.toBeInTheDocument();
        expect(screen.queryByTestId('pin-button-design')).not.toBeInTheDocument();
      }
      // Persisted IDs (including unresolved legacy strings) remain untouched without migration.
      expect(JSON.parse(window.localStorage.getItem(PINNED_NAV_ITEMS_STORAGE_KEY)!)).toEqual([
        'design',
        'Designs',
      ]);
    },
  );
});
