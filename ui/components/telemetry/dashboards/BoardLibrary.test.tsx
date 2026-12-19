import React from 'react';
import { render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { describe, expect, it, vi } from 'vitest';
import BoardLibrary from './BoardLibrary';

vi.mock('@/rtk-query/telemetryGrafana', () => ({
  useSearchGrafanaBoardsQuery: () => ({
    currentData: [
      {
        uid: 'node-exporter',
        title: 'Node Exporter Full',
        url: '/d/node-exporter',
        tags: ['linux'],
      },
    ],
    isFetching: false,
    isError: false,
    error: undefined,
  }),
}));

describe('BoardLibrary accessibility', () => {
  it('exposes "Add to telemetry" when the board is not pinned', () => {
    render(
      <SistentThemeProvider>
        <BoardLibrary
          connectionID="conn-1"
          baseURL="https://grafana.example.com"
          pinned={[]}
          canEdit
          onTogglePin={vi.fn()}
        />
      </SistentThemeProvider>,
    );

    expect(screen.getByRole('button', { name: 'Add to telemetry' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Remove from telemetry' })).not.toBeInTheDocument();
  });

  it('exposes "Remove from telemetry" when the board is pinned', () => {
    render(
      <SistentThemeProvider>
        <BoardLibrary
          connectionID="conn-1"
          baseURL="https://grafana.example.com"
          pinned={[{ uid: 'node-exporter', title: 'Node Exporter Full' }]}
          canEdit
          onTogglePin={vi.fn()}
        />
      </SistentThemeProvider>,
    );

    expect(screen.getByRole('button', { name: 'Remove from telemetry' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Add to telemetry' })).not.toBeInTheDocument();
  });
});
