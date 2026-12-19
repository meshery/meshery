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
  ['/grafana', '/grafana/d/new', '/grafana/d/new'],
  ['/grafana/', '/grafana/d/new', '/grafana/d/new'],
  ['/grafana', '/d/new', '/grafana/d/new'],
  ['', '/grafana/d/new', '/grafana/d/new'],
  ['', '/d/new/node', '/d/new/node'],
  ['/d', '/d/new/node', '/d/d/new/node'],
  [
    '/metrics/grafana',
    '/grafana/d/new/node?orgId=1#panel',
    '/metrics/grafana/d/new/node?orgId=1#panel',
  ],
])(
  'opens the dashboard at its public path for base %j and search URL %j',
  (base, path, expected) => {
    renderBoard('https://grafana.example' + base, path);
    expect(screen.getByRole('link', { name: 'Open dashboard in Grafana' })).toHaveAttribute(
      'href',
      'https://grafana.example' + expected,
    );
  },
);

it.each([
  'd/new',
  'https://grafana.example/d/new',
  '//grafana.example/d/new',
  '//other.example/d/new',
  '/d/newer/node',
])('keeps the dashboard available without linking to %j', (path) => {
  renderBoard('https://grafana.example', path);
  expect(screen.getByText('New dashboard')).toBeInTheDocument();
  expect(screen.queryByRole('link', { name: 'Open dashboard in Grafana' })).toBeNull();
});
