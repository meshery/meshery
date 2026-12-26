// Renders the widget with the real Sistent IconButton and CustomTooltip
// (HoneyCombComponent.test.tsx stubs both), because what is under test is how
// MUI's Tooltip names or describes the element it wraps.
import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';

vi.mock('next/router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('./ResponsiveHoneycomb', () => ({ default: () => null }));
vi.mock('../../charts/ConnectCluster', () => ({ default: () => null }));
vi.mock('../../utils', () => ({ default: () => null }));
vi.mock('../../resources/config', () => ({
  generateDynamicURL: (kind: string) => `?kind=${kind}`,
  ResourceMenuConfig: {},
}));

import HoneycombComponent from './HoneyCombComponent';

describe('HoneyComb sort button accessibility', () => {
  it('is named by its direction and shows its tooltip as a description on keyboard focus', async () => {
    const user = userEvent.setup();
    render(
      <SistentThemeProvider>
        <HoneycombComponent kinds={[{ kind: 'Pod', count: 5 }]} />
      </SistentThemeProvider>,
    );

    const button = screen.getByRole('button', { name: 'Sort by count' });
    // Tab through the controls until the sort button has focus.
    for (let i = 0; i < 5 && document.activeElement !== button; i++) {
      await user.tab();
    }
    expect(button).toHaveFocus();

    expect(await screen.findByRole('tooltip')).toHaveTextContent('Sort by Count');
    expect(screen.getByRole('button', { name: 'Sort by count' })).toBe(button);
    expect(button).toHaveAccessibleDescription('Sort by Count');
  });
});
