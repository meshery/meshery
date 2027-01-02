import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ConnectionStatusSelect } from './ConnectionStatusSelect';

vi.mock('@sistent/sistent', async () => {
  const { FormControl, MenuItem } = await import('@mui/material');
  return { FormControl, MenuItem };
});

// Use MUI directly so the test exercises the select semantics without the theme wrapper.
vi.mock('./styles', async () => {
  const { Select, MenuItem } = await import('@mui/material');
  return { ConnectionStyledSelect: Select, ConnectionStyledMenuItem: MenuItem };
});

vi.mock('./ConnectionChip', () => ({
  ConnectionStateChip: ({ status }: { status: string }) => <span>{status}</span>,
}));

it('gives each connection status control a unique id and an accessible name', () => {
  render(
    <>
      <ConnectionStatusSelect status="connected" onChange={vi.fn()} />
      <ConnectionStatusSelect status="disconnected" onChange={vi.fn()} disabled />
    </>,
  );

  const controls = screen.getAllByRole('combobox', { name: 'Connection status' });
  expect(controls).toHaveLength(2);
  for (const control of controls) {
    expect(control.id).toBeTruthy();
    const labelIds = control.getAttribute('aria-labelledby')?.split(/\s+/) ?? [];
    for (const id of labelIds) {
      expect(document.getElementById(id)).not.toBeNull();
    }
  }
  expect(controls[0].id).not.toBe(controls[1].id);
});
