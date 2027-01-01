import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SistentThemeProvider } from '@sistent/sistent';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const { savePerformanceProfileSpy, USER_PREF_RESULT, REDUX_STATE } = vi.hoisted(() => ({
  savePerformanceProfileSpy: vi.fn(),
  USER_PREF_RESULT: { data: {}, isSuccess: true },
  REDUX_STATE: { ui: { selectedK8sContexts: ['all'], k8sConfig: [] } },
}));

vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (fn: any) => fn(REDUX_STATE),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({ updateLoadTest: vi.fn() }));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('@/graphql/queries/ControlPlanesQuery', () => ({ default: vi.fn() }));
vi.mock('@/rtk-query/user', () => ({ useGetUserPrefWithContextQuery: () => USER_PREF_RESULT }));
vi.mock('@/rtk-query/performance-profile', () => ({
  useSavePerformanceProfileMutation: () => [savePerformanceProfileSpy],
}));
vi.mock('@/api/meshmodel', () => ({
  getMeshModels: vi.fn().mockResolvedValue({ models: [] }),
}));
vi.mock('@/components/general/error-404/index', () => ({ default: () => null }));
vi.mock('./PerformanceTestResults', () => ({ default: () => null }));
vi.mock('../load-test-timer-dialog', () => ({ default: () => null }));
// The tooltip pulls in the pattern-service tree, which this test does not need.
vi.mock('../meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <>{children}</>,
}));
vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));

import MesheryPerformanceComponent from './index';

describe('MesheryPerformanceComponent Clear', () => {
  beforeEach(() => {
    savePerformanceProfileSpy.mockReset();
    savePerformanceProfileSpy.mockReturnValue({
      unwrap: () => Promise.resolve({ id: 'profile-2', name: 'next' }),
    });
  });

  it('carries neither the certificate nor a blank load generator into the next profile', async () => {
    render(
      <SistentThemeProvider initialMode="light">
        <MesheryPerformanceComponent
          url="https://example.com"
          t="30s"
          metadata={{ ca_certificate: { name: 'old-ca.crt', file: 'old certificate' } }}
        />
      </SistentThemeProvider>,
    );
    expect(screen.getByLabelText('old-ca.crt')).toHaveValue('old-ca.crt');

    fireEvent.click(screen.getByText('Clear'));

    expect(screen.getByLabelText(/^Upload SSL Certificate/)).toHaveValue('');
    expect(screen.getByRole('radio', { name: 'fortio' })).toBeChecked();

    fireEvent.change(screen.getByLabelText(/^URL to test/), {
      target: { value: 'https://next.example.com' },
    });
    fireEvent.click(screen.getByText('Save Profile'));
    await waitFor(() => expect(savePerformanceProfileSpy).toHaveBeenCalledTimes(1));

    const { body } = savePerformanceProfileSpy.mock.calls[0][0];
    expect(body.endpoints).toEqual(['https://next.example.com']);
    expect(body.loadGenerators).toEqual(['fortio']);
    // The server loads a certificate whenever a name is present, even an empty one.
    expect(body.metadata.ca_certificate).toEqual({ name: undefined, file: undefined });
  });
});
