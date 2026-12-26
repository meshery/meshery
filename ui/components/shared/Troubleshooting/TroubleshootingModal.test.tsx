import React from 'react';
import { render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

let mockThemeMode: 'light' | 'dark' = 'light';

const lightTheme = {
  shadows: ['none', '0 1px 1px', '0 2px 2px', '0 3px 3px'],
  palette: {
    mode: 'light',
    divider: '#e0e0e0',
    common: { white: '#ffffff' },
    info: { main: '#2196f3' },
    grey: { 300: '#e0e0e0', 700: '#616161' },
    background: {
      card: '#ffffff',
      tabs: '#f5f5f5',
      brand: { default: '#123456' },
    },
  },
};

const darkTheme = {
  shadows: ['none', '0 1px 1px', '0 2px 2px', '0 3px 3px'],
  palette: {
    mode: 'dark',
    divider: '#424242',
    common: { white: '#ffffff' },
    info: { main: '#2196f3' },
    grey: { 300: '#e0e0e0', 700: '#616161' },
    background: {
      card: '#1e1e1e',
      tabs: '#2c2c2c',
      brand: { default: '#00d3a9' },
    },
  },
};

vi.mock('@/theme', () => ({
  styled:
    (Component: React.ElementType) =>
    (
      styleArg:
        | Record<string, unknown>
        | ((props: { theme: typeof lightTheme }) => Record<string, unknown>),
    ) =>
    (props: Record<string, unknown>) => {
      const theme = mockThemeMode === 'dark' ? darkTheme : lightTheme;
      const computedStyle = typeof styleArg === 'function' ? styleArg({ theme }) : styleArg;
      return <Component style={computedStyle} {...props} />;
    },
}));

vi.mock('@/components/shared/Modal', () => ({
  Modal: ({
    isOpen,
    children,
    actions,
  }: {
    isOpen: boolean;
    children: React.ReactNode;
    actions: React.ReactNode;
  }) =>
    isOpen ? (
      <div data-testid="troubleshooting-modal">
        {children}
        {actions}
      </div>
    ) : null,
}));

vi.mock('@/assets/icons', () => ({
  ExpandMore: () => <svg data-testid="expand-more-icon" />,
}));

vi.mock('@sistent/sistent', () => ({
  LIGHT_TEAL: '#00b39f',
  Typography: ({ children, style, ...props }: React.ComponentProps<'span'>) => (
    <span style={style} {...props}>
      {children}
    </span>
  ),
  Accordion: ({
    children,
    expanded: _expanded,
    ...props
  }: {
    children: React.ReactNode;
    expanded?: boolean;
  }) => <div {...props}>{children}</div>,
  AccordionDetails: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  AccordionSummary: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  InfoIcon: ({ style }: { style?: React.CSSProperties }) => (
    <svg data-testid="troubleshooting-info-icon" style={style} />
  ),
}));

import TroubleshootingModal from './TroubleshootingModal';

describe('TroubleshootingModal', () => {
  beforeEach(() => {
    mockThemeMode = 'light';
  });

  afterEach(() => {
    mockThemeMode = 'light';
  });

  it('uses LIGHT_TEAL in light mode and theme.palette.background.brand.default in dark mode for InfoIcon', () => {
    mockThemeMode = 'light';
    const { rerender } = render(<TroubleshootingModal open={true} setOpen={vi.fn()} />);

    const wrappersLight = screen.getAllByTestId('troubleshooting-info-icon-wrapper');
    expect(wrappersLight.length).toBeGreaterThan(0);
    for (const wrapper of wrappersLight) {
      expect(wrapper).toHaveStyle({ color: '#00b39f' });
    }

    mockThemeMode = 'dark';
    rerender(<TroubleshootingModal open={true} setOpen={vi.fn()} />);

    const wrappersDark = screen.getAllByTestId('troubleshooting-info-icon-wrapper');
    for (const wrapper of wrappersDark) {
      expect(wrapper).toHaveStyle({ color: darkTheme.palette.background.brand.default });
    }
  });
});
