import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const getMeshModelComponent = vi.fn();
const notify = vi.fn();

vi.mock('../../../../api/meshmodel', () => ({
  getMeshModelComponent: (...args: unknown[]) => getMeshModelComponent(...args),
}));

vi.mock('../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

// The RJSF form is out of scope here; these tests pin which schema is requested.
vi.mock('../../../meshery-mesh-interface/PatternServiceForm', () => ({
  default: () => <div data-testid="pattern-service-form" />,
}));

import LazyComponentForm from './LazyComponentForm';

const istioModel = { name: 'istio-base', model: { version: 'v1.24.0' } };

function virtualService(overrides: Record<string, unknown> = {}) {
  return {
    displayName: 'Virtual Service',
    component: { kind: 'VirtualService', version: 'networking.istio.io/v1alpha3' },
    model: istioModel,
    ...overrides,
  };
}

async function expand() {
  await userEvent.click(screen.getByText(/Virtual Service/));
}

describe('LazyComponentForm', () => {
  beforeEach(() => {
    getMeshModelComponent.mockReset();
    notify.mockReset();
    getMeshModelComponent.mockResolvedValue({
      components: [{ component: { schema: { type: 'object', properties: {} } } }],
    });
  });

  it('requests the most recent apiVersion chosen for the kind', async () => {
    render(
      <LazyComponentForm component={virtualService({ apiVersion: 'networking.istio.io/v1' })} />,
    );

    await expand();

    await waitFor(() =>
      expect(getMeshModelComponent).toHaveBeenCalledWith(
        'istio-base',
        'VirtualService',
        'v1.24.0',
        'networking.istio.io/v1',
      ),
    );
    expect(await screen.findByTestId('pattern-service-form')).toBeTruthy();
    expect(notify).not.toHaveBeenCalled();
  });

  it("falls back to the definition's own apiVersion when none was chosen", async () => {
    render(<LazyComponentForm component={virtualService()} />);

    await expand();

    await waitFor(() =>
      expect(getMeshModelComponent).toHaveBeenCalledWith(
        'istio-base',
        'VirtualService',
        'v1.24.0',
        'networking.istio.io/v1alpha3',
      ),
    );
  });

  it('does not request a schema while disabled', async () => {
    render(<LazyComponentForm component={virtualService()} disabled />);

    await expand();

    expect(getMeshModelComponent).not.toHaveBeenCalled();
  });
});
