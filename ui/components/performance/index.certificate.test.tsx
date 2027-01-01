import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { saveProfileSpy, USER_PREF_RESULT, REDUX_STATE } = vi.hoisted(() => ({
  saveProfileSpy: vi.fn(),
  USER_PREF_RESULT: { data: undefined, isSuccess: false },
  REDUX_STATE: { ui: { selectedK8sContexts: ['all'], k8sConfig: [] } },
}));

vi.mock('@sistent/sistent', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@sistent/sistent')>()),
  useHasPermission: () => true,
}));
vi.mock('react-redux', () => ({
  useDispatch: () => vi.fn(),
  useSelector: (selector: any) => selector(REDUX_STATE),
}));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));
vi.mock('@/store/slices/prefTest', () => ({ updateLoadTest: vi.fn() }));
vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify: vi.fn() }),
}));
vi.mock('@/graphql/queries/ControlPlanesQuery', () => ({ default: vi.fn() }));
vi.mock('../../rtk-query', () => ({ api: { util: { invalidateTags: vi.fn() } } }));
vi.mock('@/rtk-query/user', () => ({ useGetUserPrefWithContextQuery: () => USER_PREF_RESULT }));
vi.mock('@/rtk-query/performance-profile', () => ({
  useSavePerformanceProfileMutation: () => [saveProfileSpy],
}));
vi.mock('@/api/meshmodel', () => ({
  getMeshModels: vi.fn().mockResolvedValue({ models: [] }),
}));
vi.mock('@/components/general/error-404/index', () => ({ default: () => null }));
vi.mock('../load-test-timer-dialog', () => ({ default: () => null }));
vi.mock('./PerformanceTestResults', () => ({ default: () => null }));
vi.mock('../meshery-mesh-interface/PatternService/CustomTextTooltip', () => ({
  CustomTextTooltip: ({ children }: any) => <>{children}</>,
}));
vi.mock('./PerformanceFormActions', () => ({
  default: ({ onAbort, onSaveProfile }: any) => (
    <>
      <button onClick={onAbort}>Clear</button>
      <button onClick={onSaveProfile}>Save Profile</button>
    </>
  ),
}));

import MesheryPerformanceComponent from './index';

const renderForm = async (props = {}) => {
  render(
    <SistentThemeProvider initialMode="light">
      <MesheryPerformanceComponent {...props} />
    </SistentThemeProvider>,
  );
  await act(async () => {});
};

const fileInput = (id: string) => document.getElementById(id) as HTMLInputElement;

const savedCertificate = () => {
  fireEvent.click(screen.getByText('Save Profile'));
  return saveProfileSpy.mock.lastCall?.[0].body.metadata.ca_certificate;
};

describe('performance form certificate selection', () => {
  beforeEach(() => {
    saveProfileSpy.mockReset();
    saveProfileSpy.mockReturnValue({ unwrap: () => new Promise(() => {}) });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('empties the displayed certificate name on Clear', async () => {
    await renderForm({ metadata: { ca_certificate: { name: 'ca.crt', file: 'CERT' } } });
    expect(screen.getByDisplayValue('ca.crt')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Clear'));

    expect(screen.queryByDisplayValue('ca.crt')).toBeNull();
    expect(screen.getByLabelText('Upload SSL Certificate e.g. .crt file')).toHaveValue('');
  });

  describe('with reads in flight', () => {
    const reads: Array<(content: string) => void> = [];

    beforeEach(() => {
      reads.length = 0;
      vi.stubGlobal(
        'FileReader',
        class extends EventTarget {
          result = '';
          readAsText() {
            reads.push((content) => {
              this.result = content;
              this.dispatchEvent(new Event('load'));
            });
          }
        },
      );
    });

    const selectCertificate = (name: string) =>
      fireEvent.change(fileInput('upload-cacertificate'), {
        target: { files: [new File(['unused'], name)] },
      });

    it('does not restore a certificate whose read finishes after Clear', async () => {
      await renderForm();
      selectCertificate('ca.crt');
      fireEvent.click(screen.getByText('Clear'));
      act(() => reads[0]('CERT'));

      expect(savedCertificate()).toEqual({ name: undefined, file: undefined });
    });

    it('keeps the newest certificate when reads finish out of order', async () => {
      await renderForm();
      selectCertificate('older.crt');
      selectCertificate('newer.crt');
      act(() => reads[1]('NEWER'));
      act(() => reads[0]('OLDER'));

      expect(savedCertificate()).toEqual({ name: 'newer.crt', file: 'NEWER' });
    });

    it('does not pair a new certificate name with the previous contents', async () => {
      await renderForm({ metadata: { ca_certificate: { name: 'old.crt', file: 'OLD' } } });
      selectCertificate('new.crt');

      expect(savedCertificate()).toEqual({ name: 'new.crt', file: undefined });
    });
  });

  it.each(['upload-cacertificate', 'upload-additional-options'])(
    'drops the previous selection of %s when its picker is reopened',
    async (id) => {
      await renderForm();
      const input = fileInput(id);
      const file = new File(['{}'], id === 'upload-cacertificate' ? 'ca.crt' : 'options.json');
      await userEvent.upload(input, file);
      await waitFor(() => expect(input.files).toHaveLength(1));

      fireEvent.click(screen.getByText('Clear'));
      fireEvent.click(input);

      expect(input.files).toHaveLength(0);
    },
  );
});
