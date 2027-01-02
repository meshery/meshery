import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { SistentThemeProvider } from '@sistent/sistent';

vi.mock('next/router', () => ({ useRouter: () => ({ push: vi.fn() }) }));
vi.mock('@/assets/gifs/add-kubeconfig.gif', () => ({ default: { src: '/add-kubeconfig.gif' } }));
vi.mock('@/assets/gifs/switch-clusters.gif', () => ({ default: { src: '/switch-clusters.gif' } }));

import MeshSyncEmptyState from './MeshSyncEmptyState';

describe('MeshSyncEmptyState', () => {
  it('describes each illustration in the Getting Started guide', async () => {
    const user = userEvent.setup();
    render(
      <SistentThemeProvider>
        <MeshSyncEmptyState />
      </SistentThemeProvider>,
    );

    await user.click(screen.getByRole('button', { name: 'Learn More' }));

    expect(
      await screen.findByRole('img', {
        name: 'Add Kubernetes connections by importing your kubeconfig',
      }),
    ).toHaveAttribute('src', '/add-kubeconfig.gif');
    expect(
      screen.getByRole('img', {
        name: 'Select a cluster with the Cluster Switcher in the navigation bar',
      }),
    ).toHaveAttribute('src', '/switch-clusters.gif');
    // Every image in the guide has alt text.
    for (const img of document.querySelectorAll('img')) {
      expect(img).toHaveAttribute('alt');
    }
  });
});
