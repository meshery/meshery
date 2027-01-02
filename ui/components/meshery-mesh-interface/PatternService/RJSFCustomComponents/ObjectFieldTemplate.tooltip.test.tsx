import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it } from 'vitest';
import ObjectFieldTemplate from './ObjectFieldTemplate';

const renderTemplate = (errorSchema: Record<string, any> = {}) =>
  render(
    <SistentThemeProvider initialMode="light">
      <ObjectFieldTemplate
        {...({
          description: 'an object',
          title: 'Settings',
          properties: [{ name: 'name', content: <div>name field</div> }],
          disabled: false,
          readonly: false,
          uiSchema: { 'ui:options': { expand: true } },
          idSchema: { $id: 'root' },
          schema: { properties: { name: { type: 'string' } } },
          formData: {},
          errorSchema,
          onAddProperty: () => {},
          registry: {},
        } as any)}
      />
    </SistentThemeProvider>,
  );

describe('ObjectFieldTemplate tooltip accessibility', () => {
  it('keeps the help button accessible name and describes it when the tooltip opens', async () => {
    const user = userEvent.setup();
    renderTemplate();

    const help = screen.getByRole('button', { name: 'Help for Settings: an object' });
    await user.hover(help);
    const tooltip = await screen.findByRole('tooltip');

    expect(tooltip).toHaveTextContent('an object');
    expect(screen.getByRole('button', { name: 'Help for Settings: an object' })).toBe(help);
    expect(screen.queryByRole('button', { name: 'an object' })).not.toBeInTheDocument();
    expect(help).toHaveAttribute('aria-describedby', tooltip.id);
    expect(help).not.toHaveAttribute('aria-labelledby');
    expect(help).toHaveAccessibleDescription('an object');
  });

  it('keeps the validation error button accessible name and describes it when the tooltip opens', async () => {
    const user = userEvent.setup();
    renderTemplate({ name: { __errors: ['bad'] } });

    const error = screen.getByRole('button', { name: 'Validation errors for Settings: bad' });
    await user.hover(error);
    const tooltip = await screen.findByRole('tooltip');

    expect(tooltip).toHaveTextContent('bad');
    expect(screen.getByRole('button', { name: 'Validation errors for Settings: bad' })).toBe(error);
    expect(screen.queryByRole('button', { name: 'bad' })).not.toBeInTheDocument();
    expect(error).toHaveAttribute('aria-describedby', tooltip.id);
    expect(error).not.toHaveAttribute('aria-labelledby');
    expect(error).toHaveAccessibleDescription('bad');
  });
});
