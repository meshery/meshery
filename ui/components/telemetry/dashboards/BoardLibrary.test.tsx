import React from 'react';
import { render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { expect, it, vi } from 'vitest';
import BoardLibrary from './BoardLibrary';

const search = vi.hoisted(() => vi.fn());
vi.mock('@/rtk-query/telemetryGrafana', () => ({ useSearchGrafanaBoardsQuery: search }));

function renderBoard(baseURL: string, url: string) {
  search.mockReturnValue({ currentData: [{ uid: 'new', title: 'New dashboard', url }] });
  render(
    <SistentThemeProvider initialMode="light">
      <BoardLibrary connectionID="a" baseURL={baseURL} pinned={[]} canEdit onTogglePin={vi.fn()} />
    </SistentThemeProvider>,
  );
}

it.each([
  ['/grafana', '/grafana/d/new'],
  ['/grafana/', '/grafana/d/new'],
  ['/grafana', '/d/new'],
  ['', '/grafana/d/new'],
])('opens the dashboard at its public path for base %j and search URL %j', (base, path) => {
  renderBoard('https://grafana.example' + base, path);
  expect(screen.getByRole('link', { name: 'Open dashboard in Grafana' })).toHaveAttribute(
    'href',
    'https://grafana.example/grafana/d/new',
  );
});

it('keeps the dashboard available without linking to a different origin', () => {
  renderBoard('https://grafana.example', '//other.example/d/new');
  expect(screen.getByText('New dashboard')).toBeInTheDocument();
  expect(screen.queryByRole('link', { name: 'Open dashboard in Grafana' })).toBeNull();
});
