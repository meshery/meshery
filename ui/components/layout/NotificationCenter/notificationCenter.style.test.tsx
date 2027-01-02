import React from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const capturedStyleCallbacks = vi.hoisted(() => new Map<any, (props: any) => any>());

vi.mock('@sistent/sistent', () => {
  const styled = (Component: any) => (styleFn: any) => {
    const Styled = ({ children, ...props }: any) => {
      if (typeof Component === 'string') {
        return React.createElement(Component, props, children);
      }
      return <div {...props}>{children}</div>;
    };
    Styled.displayName = 'StyledNotificationCenterMock';
    capturedStyleCallbacks.set(Styled, styleFn);
    return Styled;
  };

  return {
    styled,
    alpha: (color: string) => color,
    Badge: ({ children, ...props }: any) => <div {...props}>{children}</div>,
    Box: ({ children, ...props }: any) => <div {...props}>{children}</div>,
    Button: ({ children, ...props }: any) => <button {...props}>{children}</button>,
    Drawer: ({ children, ...props }: any) => <div {...props}>{children}</div>,
    Grid: ({ children, ...props }: any) => <div {...props}>{children}</div>,
    IconButton: ({ children, ...props }: any) => <button {...props}>{children}</button>,
    Typography: ({ children, ...props }: any) => <span {...props}>{children}</span>,
    InfoIcon: () => null,
    CheckCircleIcon: () => null,
    createTheme: () => ({ breakpoints: { up: () => '', down: () => '' } }),
    notificationColors: {
      info: { main: '#info' },
      error: { main: '#error', dark: '#error_dark' },
      warning: { main: '#warning', light: '#warning_light' },
      success: { main: '#success' },
    },
  };
});

vi.mock('../../../assets/icons/AlertIcon', () => ({ default: () => null }));
vi.mock('../../../assets/icons/ErrorIcon', () => ({ default: () => null }));
vi.mock('../../../assets/icons/ReadIcon', () => ({ default: () => null }));

import {
  DarkBackdrop,
  SideList,
  StyledSubtitle,
  NotificationButton,
  NotificationDrawer,
  StyledNotificationDrawer,
  FullView,
  PeekView,
  Container,
  Header,
  NotificationContainer,
  Title,
  TitleBellIcon,
  SeverityChip,
  SeverityChips,
  Notification,
  DetailsContainer,
  ListDetails,
  ListItem,
  SoicialListItem,
  ListButton,
  Expanded,
  StyledAvatarStack,
  ActorAvatar,
  Message,
  GridItem,
  MenuPaper,
  OptionList,
  OptionListItem,
  SocialListItem,
  StyledBadge,
  Root,
  Summary,
} from './notificationCenter.style';

const mockTheme = {
  shadows: Array(10).fill('none'),
  palette: {
    text: { default: '#000', brand: '#00b39f' },
    icon: { secondary: '#333' },
    background: {
      card: '#fff',
      surfaces: '#f5f5f5',
      brand: { disabled: '#eee' },
    },
  },
  breakpoints: {
    up: (bp: string) => `@media (min-width:${bp})`,
    down: (bp: string) => `@media (max-width:${bp})`,
  },
  spacing: (...args: number[]) => args.map((n) => `${n * 8}px`).join(' '),
};

describe('notificationCenter styled components', () => {
  it('exports all named styled components', () => {
    [
      DarkBackdrop,
      SideList,
      StyledSubtitle,
      NotificationButton,
      NotificationDrawer,
      StyledNotificationDrawer,
      FullView,
      PeekView,
      Container,
      Header,
      NotificationContainer,
      Title,
      TitleBellIcon,
      SeverityChip,
      SeverityChips,
      Notification,
      DetailsContainer,
      ListDetails,
      ListItem,
      SoicialListItem,
      ListButton,
      Expanded,
      StyledAvatarStack,
      ActorAvatar,
      Message,
      GridItem,
      MenuPaper,
      OptionList,
      OptionListItem,
      SocialListItem,
      StyledBadge,
      Root,
      Summary,
    ].forEach((component) => {
      expect(component).toBeDefined();
    });
  });

  it('renders Container with children', () => {
    render(
      <Container>
        <span data-testid="content">Content</span>
      </Container>,
    );
    expect(screen.getByTestId('content')).toHaveTextContent('Content');
  });

  it('renders title content', () => {
    render(
      <Title>
        <span data-testid="title">A title</span>
      </Title>,
    );
    expect(screen.getByTestId('title')).toBeInTheDocument();
  });

  it('renders SeverityChip / SeverityChips composition', () => {
    render(
      <SeverityChips>
        <SeverityChip>
          <span data-testid="chip-label">warning</span>
        </SeverityChip>
      </SeverityChips>,
    );
    expect(screen.getByTestId('chip-label')).toHaveTextContent('warning');
  });

  it('renders DarkBackdrop component', () => {
    render(<DarkBackdrop data-testid="backdrop" />);
    expect(screen.getByTestId('backdrop')).toBeInTheDocument();
  });

  it('applies overflow and mobile width bounds to SideList', () => {
    render(
      <SideList data-testid="side-list">
        <span>inside</span>
      </SideList>,
    );
    expect(screen.getByTestId('side-list')).toBeInTheDocument();

    const sideListStyle = capturedStyleCallbacks.get(SideList)?.({ theme: mockTheme });
    expect(sideListStyle).toMatchObject({
      maxWidth: '95vw',
      boxSizing: 'border-box',
      overflowX: 'hidden',
      ['@media (max-width:md)']: {
        width: '100%',
        maxWidth: '100vw',
      },
    });
  });

  it('applies responsive and open/closed styles to StyledNotificationDrawer', () => {
    const { rerender } = render(
      <StyledNotificationDrawer data-testid="notification-drawer" isNotificationCenterOpen={true}>
        <div>Drawer body</div>
      </StyledNotificationDrawer>,
    );
    expect(screen.getByTestId('notification-drawer')).toBeInTheDocument();

    const drawerStyleFn = capturedStyleCallbacks.get(StyledNotificationDrawer);
    const openStyles = drawerStyleFn?.({ theme: mockTheme, isNotificationCenterOpen: true });
    expect(openStyles?.['& .MuiDrawer-paper']).toMatchObject({
      maxWidth: '100vw',
      boxSizing: 'border-box',
      overflowX: 'hidden',
      right: 0,
      ['@media (max-width:sm)']: {
        width: '100%',
        maxWidth: '100%',
        right: 0,
      },
    });

    rerender(
      <StyledNotificationDrawer data-testid="notification-drawer" isNotificationCenterOpen={false}>
        <div>Drawer body</div>
      </StyledNotificationDrawer>,
    );
    expect(screen.getByTestId('notification-drawer')).toBeInTheDocument();

    const closedStyles = drawerStyleFn?.({ theme: mockTheme, isNotificationCenterOpen: false });
    expect(closedStyles?.['& .MuiDrawer-paper']).toMatchObject({
      right: '-42.8rem',
      ['@media (max-width:sm)']: {
        width: '100%',
        maxWidth: '100%',
        right: '-100%',
      },
    });
  });

  it('applies bounded width styles to DetailsContainer and MenuPaper', () => {
    render(
      <>
        <DetailsContainer data-testid="details-container">Details</DetailsContainer>
        <MenuPaper data-testid="menu-paper">Menu</MenuPaper>
      </>,
    );
    expect(screen.getByTestId('details-container')).toBeInTheDocument();
    expect(screen.getByTestId('menu-paper')).toBeInTheDocument();

    const detailsStyles = capturedStyleCallbacks.get(DetailsContainer)?.({ theme: mockTheme });
    expect(detailsStyles).toMatchObject({
      width: '12.5rem',
      maxWidth: '100%',
      boxSizing: 'border-box',
    });

    const menuStyles = capturedStyleCallbacks.get(MenuPaper)?.({ theme: mockTheme });
    expect(menuStyles).toMatchObject({
      width: '12.5rem',
      maxWidth: '100%',
      boxSizing: 'border-box',
    });
  });
});
