// Renders LayoutActionButton with the real Sistent CustomTooltip (components.test.tsx
// stubs it), because the behaviour under test lives in MUI's Tooltip: whether an
// open tooltip labels or describes the element it wraps.
import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';
import { LayoutActionButton } from './components';

vi.mock('css/icons.styles', () => ({ iconMedium: {} }));

const FakeIcon = () => <svg data-testid="fake-icon" />;

const renderButton = () =>
  render(
    <Provider
      store={configureStore({ reducer: { ui: (state = { isDrawerCollapsed: false }) => state } })}
    >
      <SistentThemeProvider>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Cancel"
          action={vi.fn()}
          description="Stop editing and discard any unsaved changes"
          isShown
        />
      </SistentThemeProvider>
    </Provider>,
  );

describe('LayoutActionButton tooltip accessibility', () => {
  it('keeps the button named by its label while the tooltip is open', async () => {
    const user = userEvent.setup();
    renderButton();

    await user.hover(screen.getByText('Cancel'));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Stop editing and discard any unsaved changes',
    );

    // Hovering used to rename the button to the tooltip text (aria-labelledby),
    // which stalled the dashboard E2E test's click on { name: 'Cancel' }.
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Stop editing and discard any unsaved changes' }),
    ).not.toBeInTheDocument();
  });
});
