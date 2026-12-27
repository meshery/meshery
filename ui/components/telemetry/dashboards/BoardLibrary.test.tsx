import React from 'react';
import { render, screen } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { expect, it, vi } from 'vitest';
import BoardLibrary from './BoardLibrary';

const search = vi.hoisted(() => vi.fn());
vi.mock('@/rtk-query/telemetryGrafana', () => ({ useSearchGrafanaBoardsQuery: search }));

function renderBoard(baseURL: string, url: string, uid = 'new') {
  search.mockReturnValue({ currentData: [{ uid, title: 'New dashboard', url }] });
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
  ['/d', '/d/d/new', '/d/d/new'],
  ['/metrics/d', '/d/d/new', '/metrics/d/d/new'],
  ['', '/d/a+b/node', '/d/a+b/node', 'a+b'],
  ['/grafana', '/d/a%2bb/node', '/grafana/d/a%2bb/node', 'a+b'],
  ['/grafana', '/grafana/d/d/d', '/grafana/d/d/d', 'd'],
  ['/grafana', '/d/d/d', '/grafana/d/d/d', 'd'],
  ['/metrics/grafana', '/grafana/d/d/d/', '/metrics/grafana/d/d/d/', 'd'],
  [
    '/metrics/grafana',
    '/grafana/d/new/node?orgId=1#panel',
    '/metrics/grafana/d/new/node?orgId=1#panel',
  ],
])(
  'opens the dashboard at its public path for base %j and search URL %j',
  (base, path, expected, uid) => {
    renderBoard('https://grafana.example' + base, path, uid);
    expect(screen.getByRole('link', { name: 'Open dashboard in Grafana' })).toHaveAttribute(
      'href',
      'https://grafana.example' + expected,
    );
  },
);

it('preserves the dashboard slug when the hit also matches a mounted slugless route', () => {
  renderBoard('https://grafana.example/d', '/d/d/d', 'd');
  expect(screen.getByRole('link', { name: 'Open dashboard in Grafana' })).toHaveAttribute(
    'href',
    'https://grafana.example/d/d/d/d',
  );
});

it('requires a whole mount segment to disambiguate a slugless hit', () => {
  renderBoard('https://grafana.example/metrics/board', '/d/d/new');
  expect(screen.queryByRole('link', { name: 'Open dashboard in Grafana' })).toBeNull();
});

it.each([
  'd/new',
  'https://grafana.example/d/new',
  '//grafana.example/d/new',
  '//other.example/d/new',
  '/d/newer/node',
  '/d/d/new',
])('keeps the dashboard available without linking to %j', (path) => {
  renderBoard('https://grafana.example', path);
  expect(screen.getByText('New dashboard')).toBeInTheDocument();
  expect(screen.queryByRole('link', { name: 'Open dashboard in Grafana' })).toBeNull();
});
