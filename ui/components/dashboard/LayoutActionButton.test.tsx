import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';
import { LayoutActionButton } from './components';

// components.test.tsx mocks Sistent's CustomTooltip. These tests render the real
// tooltip, because its open state is what used to change the button's name.
const FakeIcon = (props: any) => <svg data-testid="fake-icon" {...props} />;

const renderButton = (label: string, description: string) =>
  render(
    <Provider
      store={configureStore({
        reducer: { ui: (state = { isDrawerCollapsed: true }) => state },
      })}
    >
      <SistentThemeProvider>
        <LayoutActionButton
          Icon={FakeIcon}
          label={label}
          description={description}
          action={vi.fn()}
          isShown
        />
      </SistentThemeProvider>
    </Provider>,
  );

describe('LayoutActionButton accessible name', () => {
  it('keeps the label as the button name while the description tooltip is open', async () => {
    const user = userEvent.setup();
    renderButton('Cancel', 'Stop editing and discard any unsaved changes');

    expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument();

    await user.hover(screen.getByText('Cancel'));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Stop editing and discard any unsaved changes',
    );

    expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument();
  });
});
