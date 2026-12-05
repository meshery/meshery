import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';

vi.mock('@sistent/sistent', () => ({
  CustomTooltip: ({ children }: any) => <div data-testid="tooltip">{children}</div>,
  DeleteIcon: () => <svg data-testid="delete-icon" />,
  IconButton: ({ children, onClick, disabled }: any) => (
    <button type="button" onClick={onClick} disabled={disabled}>
      {children}
    </button>
  ),
}));

vi.mock('@/utils/can', () => ({
  default: () => true,
}));

import CustomToolbarSelect from './CustomToolbarSelect';

describe('CustomToolbarSelect', () => {
  it('renders a delete trigger button', () => {
    render(
      <CustomToolbarSelect
        selectedRows={{ data: [] }}
        patterns={[]}
        showModal={vi.fn()}
        deletePatterns={vi.fn()}
        setSelectedRows={vi.fn()}
      />,
    );
    expect(screen.getByTestId('delete-icon')).toBeInTheDocument();
  });

  it('asks for confirmation before delete and aborts on "CANCEL"', async () => {
    const showModal = vi.fn().mockResolvedValue('CANCEL');
    const deletePatterns = vi.fn();
    const setSelectedRows = vi.fn();

    render(
      <CustomToolbarSelect
        selectedRows={{ data: [{ index: 0 }] }}
        patterns={[{ id: 'a', name: 'Design A' }]}
        showModal={showModal}
        deletePatterns={deletePatterns}
        setSelectedRows={setSelectedRows}
      />,
    );

    fireEvent.click(screen.getByRole('button'));
    await waitFor(() => expect(showModal).toHaveBeenCalled());
    expect(deletePatterns).not.toHaveBeenCalled();
    expect(setSelectedRows).not.toHaveBeenCalled();
  });

  it('aborts without throwing when showModal resolves with null', async () => {
    const showModal = vi.fn().mockResolvedValue(null);
    const deletePatterns = vi.fn();
    const setSelectedRows = vi.fn();

    render(
      <CustomToolbarSelect
        selectedRows={{ data: [{ index: 0 }] }}
        patterns={[{ id: 'a', name: 'Design A' }]}
        showModal={showModal}
        deletePatterns={deletePatterns}
        setSelectedRows={setSelectedRows}
      />,
    );

    fireEvent.click(screen.getByRole('button'));
    await waitFor(() => expect(showModal).toHaveBeenCalled());
    expect(deletePatterns).not.toHaveBeenCalled();
    expect(setSelectedRows).not.toHaveBeenCalled();
  });

  it('aborts without throwing when showModal resolves with undefined', async () => {
    const showModal = vi.fn().mockResolvedValue(undefined);
    const deletePatterns = vi.fn();
    const setSelectedRows = vi.fn();

    render(
      <CustomToolbarSelect
        selectedRows={{ data: [{ index: 0 }] }}
        patterns={[{ id: 'a', name: 'Design A' }]}
        showModal={showModal}
        deletePatterns={deletePatterns}
        setSelectedRows={setSelectedRows}
      />,
    );

    fireEvent.click(screen.getByRole('button'));
    await waitFor(() => expect(showModal).toHaveBeenCalled());
    expect(deletePatterns).not.toHaveBeenCalled();
    expect(setSelectedRows).not.toHaveBeenCalled();
  });

  it('forwards delete on "DELETE" and clears selection after the returned promise resolves', async () => {
    const showModal = vi.fn().mockResolvedValue('DELETE');
    let resolveDelete!: () => void;
    const deletePromise = new Promise<void>((resolve) => {
      resolveDelete = resolve;
    });
    const deletePatterns = vi.fn().mockReturnValue(deletePromise);
    const setSelectedRows = vi.fn();

    render(
      <CustomToolbarSelect
        selectedRows={{ data: [{ index: 0 }, { index: 1 }] }}
        patterns={[
          { id: 'a', name: 'Design A' },
          { id: 'b', name: 'Design B' },
        ]}
        showModal={showModal}
        deletePatterns={deletePatterns}
        setSelectedRows={setSelectedRows}
      />,
    );

    fireEvent.click(screen.getByRole('button'));
    await waitFor(() => expect(deletePatterns).toHaveBeenCalled());

    expect(deletePatterns).toHaveBeenCalledWith({
      patterns: [
        { id: 'a', name: 'Design A' },
        { id: 'b', name: 'Design B' },
      ],
    });
    expect(setSelectedRows).not.toHaveBeenCalled();

    resolveDelete();
    await waitFor(() => expect(setSelectedRows).toHaveBeenCalledWith([]));
  });
});
