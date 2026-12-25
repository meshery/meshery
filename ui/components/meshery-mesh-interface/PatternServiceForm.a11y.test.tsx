import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';

vi.mock('./PatternServiceFormCore', () => ({
  default: (props: any) => {
    const SettingsForm = () => <div data-testid="settings-form" />;
    return <div data-testid="pattern-form-core">{props.children(SettingsForm)}</div>;
  },
}));

vi.mock('@/theme', () => ({
  darken: (c: string) => `dark(${c})`,
}));

vi.mock('@/assets/icons', () => ({
  Delete: () => <svg data-testid="delete-icon" />,
  HelpOutlined: () => <svg data-testid="help-icon" />,
  Settings: () => <svg data-testid="settings-icon" />,
}));

vi.mock('../../css/icons.styles', () => ({ iconSmall: {} }));

import PatternServiceForm from './PatternServiceForm';

const renderForm = (workload: Record<string, any>) =>
  render(
    <SistentThemeProvider initialMode="light">
      <PatternServiceForm
        formData={{}}
        schemaSet={{ workload, type: 'workload' }}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
      />
    </SistentThemeProvider>,
  );

describe('PatternServiceForm tooltip accessibility', () => {
  it('describes the Help button with the workload description on hover', async () => {
    const user = userEvent.setup();
    renderForm({ properties: {}, description: 'A description' });

    const helpBtn = screen.getByRole('button', { name: 'Help' });
    expect(helpBtn).toHaveAttribute('type', 'button');

    await user.hover(helpBtn);
    const tooltip = await screen.findByRole('tooltip');
    expect(tooltip).toHaveTextContent('A description');

    expect(screen.getByRole('button', { name: 'Help' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'A description' })).not.toBeInTheDocument();
    expect(helpBtn).toHaveAttribute('aria-describedby', tooltip.id);
    expect(helpBtn).not.toHaveAttribute('aria-labelledby');
    expect(helpBtn).toHaveAccessibleDescription('A description');
  });

  it('describes the Help button with the workload description on focus', async () => {
    const user = userEvent.setup();
    renderForm({ properties: {}, description: 'A description' });

    await user.tab();
    const helpBtn = screen.getByRole('button', { name: 'Help' });
    expect(helpBtn).toHaveFocus();

    const tooltip = await screen.findByRole('tooltip');
    expect(tooltip).toHaveTextContent('A description');

    expect(screen.getByRole('button', { name: 'Help' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'A description' })).not.toBeInTheDocument();
    expect(helpBtn).toHaveAttribute('aria-describedby', tooltip.id);
    expect(helpBtn).not.toHaveAttribute('aria-labelledby');
    expect(helpBtn).toHaveAccessibleDescription('A description');
  });

  it('keeps Help as the button name when the description is a React node', async () => {
    const user = userEvent.setup();
    renderForm({ properties: {}, description: <span>Rich description</span> });

    const helpBtn = screen.getByRole('button', { name: 'Help' });
    await user.hover(helpBtn);
    const tooltip = await screen.findByRole('tooltip');
    expect(tooltip).toHaveTextContent('Rich description');

    expect(screen.getByRole('button', { name: 'Help' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Rich description' })).not.toBeInTheDocument();
    expect(helpBtn).toHaveAttribute('aria-describedby', tooltip.id);
    expect(helpBtn).not.toHaveAttribute('aria-labelledby');
    expect(helpBtn).toHaveAccessibleDescription('Rich description');
  });

  it('opens the Delete component tooltip on hover while keeping its name', async () => {
    const user = userEvent.setup();
    renderForm({ properties: {} });

    const deleteBtn = screen.getByRole('button', { name: 'Delete component' });
    expect(deleteBtn).toHaveAttribute('type', 'button');

    await user.hover(deleteBtn);
    const tooltip = await screen.findByRole('tooltip');
    expect(tooltip).toHaveTextContent('Delete component');

    expect(screen.getByRole('button', { name: 'Delete component' })).toBeInTheDocument();
    expect(deleteBtn).not.toHaveAttribute('aria-describedby');
    expect(deleteBtn).not.toHaveAttribute('aria-labelledby');
  });

  it('opens the Delete component tooltip on focus while keeping its name', async () => {
    const user = userEvent.setup();
    renderForm({ properties: {} });

    await user.tab();
    const deleteBtn = screen.getByRole('button', { name: 'Delete component' });
    expect(deleteBtn).toHaveFocus();

    const tooltip = await screen.findByRole('tooltip');
    expect(tooltip).toHaveTextContent('Delete component');

    expect(screen.getByRole('button', { name: 'Delete component' })).toBeInTheDocument();
    expect(deleteBtn).not.toHaveAttribute('aria-describedby');
    expect(deleteBtn).not.toHaveAttribute('aria-labelledby');
  });
});
