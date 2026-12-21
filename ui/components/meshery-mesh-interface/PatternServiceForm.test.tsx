import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

const formCoreMock = vi.fn();

vi.mock('./PatternServiceFormCore', () => ({
  default: (props: any) => {
    formCoreMock(props);
    const SettingsForm = () => <div data-testid="settings-form" />;
    return <div data-testid="pattern-form-core">{props.children(SettingsForm)}</div>;
  },
}));

vi.mock('@sistent/sistent', () => ({
  AppBar: ({ children }: any) => <div data-testid="appbar">{children}</div>,
  Box: ({ children }: any) => <div>{children}</div>,
  IconButton: ({ children, onClick, component: Component = 'button', ...rest }: any) => (
    <Component data-testid="icon-btn" onClick={onClick} {...rest}>
      {children}
    </Component>
  ),
  Toolbar: ({ children }: any) => <div data-testid="toolbar">{children}</div>,
  Tooltip: ({ children, title }: any) => <div data-tooltip={title}>{children}</div>,
  useTheme: () => ({ palette: { mode: 'light' } }),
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

describe('PatternServiceForm', () => {
  beforeEach(() => {
    formCoreMock.mockClear();
  });

  it('augments the workload schema with name/namespace/labels/annotations', () => {
    const workload: any = { properties: {} };
    render(
      <PatternServiceForm
        formData={{}}
        schemaSet={{ workload, type: 'workload' }}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
      />,
    );

    expect(workload.properties.name).toBeDefined();
    expect(workload.properties.namespace).toBeDefined();
    expect(workload.properties.labels).toBeDefined();
    expect(workload.properties.annotations).toBeDefined();
  });

  it('hints the name via a placeholder rather than defaulting it to placeholder text', () => {
    const workload: any = { properties: {} };
    render(
      <PatternServiceForm
        formData={{}}
        schemaSet={{ workload, type: 'workload' }}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
      />,
    );

    // A default here would ship the literal placeholder text as the component
    // name whenever the user never edits the field.
    expect(workload.properties.name.default).toBeUndefined();
    expect(workload.properties.name['x-rjsf-placeholder']).toBe('<Name of the Component>');
    // namespace keeps its real Kubernetes default; it is clearable via ui:emptyValue.
    expect(workload.properties.namespace.default).toBe('default');
  });

  it.each([['invalid'], [1], [true], [null], [undefined], [[]]])(
    'normalizes malformed workload properties before augmentation: %j',
    (properties) => {
      const workload: any = { properties };
      render(
        <PatternServiceForm
          formData={{}}
          schemaSet={{ workload, type: 'workload' }}
          onSubmit={vi.fn()}
          onDelete={vi.fn()}
          namespace="default"
        />,
      );

      expect(workload.properties).not.toBeNull();
      expect(typeof workload.properties).toBe('object');
      expect(Array.isArray(workload.properties)).toBe(false);
      expect(workload.properties).toEqual(
        expect.objectContaining({
          name: expect.any(Object),
          namespace: expect.any(Object),
          labels: expect.any(Object),
          annotations: expect.any(Object),
        }),
      );
    },
  );

    it('renders the settings toolbar with a Settings label and accessible Help button', () => {
    const workload: any = { properties: {}, description: 'A description' };
    render(
      <PatternServiceForm
        formData={{}}
        schemaSet={{ workload, type: 'workload' }}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
      />,
    );
    expect(screen.getByText('Settings')).toBeInTheDocument();
    expect(screen.getByTestId('settings-icon')).toBeInTheDocument();
    const helpBtn = screen.getByRole('button', { name: 'Help' });
    expect(helpBtn).toHaveAttribute('type', 'button');
    expect(helpBtn.parentElement).toHaveAttribute('data-tooltip', 'A description');
    expect(document.querySelector('label[for="help-button"]')).toBeNull();
  });

  it('invokes reference.current.delete when the Delete component button is clicked', () => {
    const deleteSpy = vi.fn();
    const reference = { current: { delete: deleteSpy } };
    const workload: any = { properties: {} };
    render(
      <PatternServiceForm
        formData={{}}
        schemaSet={{ workload, type: 'workload' }}
        onSubmit={vi.fn()}
        onDelete={vi.fn()}
        namespace="default"
        reference={reference}
      />,
    );
    expect(screen.queryByRole('button', { name: 'Help' })).not.toBeInTheDocument();
    const deleteBtn = screen.getByRole('button', { name: 'Delete component' });
    expect(deleteBtn).toHaveAttribute('type', 'button');
    expect(deleteBtn.parentElement).toHaveAttribute('data-tooltip', 'Delete component');
    fireEvent.click(deleteBtn);
    expect(deleteSpy).toHaveBeenCalled();
  });
});
