// Renders the widget with the real Sistent IconButton and CustomTooltip
// (HoneyCombComponent.test.tsx stubs both), because what is under test is how
// MUI's Tooltip names or describes the element it wraps.
import React from 'react';
import { act, render, screen } from '@testing-library/react';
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
    render(
      <SistentThemeProvider>
        <HoneycombComponent kinds={[{ kind: 'Pod', count: 5 }]} />
      </SistentThemeProvider>,
    );

    const button = screen.getByRole('button', { name: 'Sort by count' });
    // Focus the button directly, so the test does not depend on how many
    // controls come before it in the tab order.
    act(() => button.focus());
    expect(button).toHaveFocus();

    expect(await screen.findByRole('tooltip')).toHaveTextContent('Sort by Count');
    expect(screen.getByRole('button', { name: 'Sort by count' })).toBe(button);
    expect(button).toHaveAccessibleDescription('Sort by Count');
  });
});
