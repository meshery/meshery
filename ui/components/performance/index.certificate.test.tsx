import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { SistentThemeProvider } from '@sistent/sistent';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const { saveProfileSpy, notifySpy, USER_PREF_RESULT, REDUX_STATE } = vi.hoisted(() => ({
  saveProfileSpy: vi.fn(),
  notifySpy: vi.fn(),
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
  useNotification: () => ({ notify: notifySpy }),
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
  // Save Profile is only enabled once the form has a valid URL.
  fireEvent.change(document.getElementById('url') as HTMLInputElement, {
    target: { value: 'https://example.com' },
  });
  fireEvent.click(screen.getByText('Save Profile'));
  return saveProfileSpy.mock.lastCall?.[0].body.metadata.ca_certificate;
};

describe('performance form certificate selection', () => {
  beforeEach(() => {
    saveProfileSpy.mockReset();
    saveProfileSpy.mockReturnValue({ unwrap: () => new Promise(() => {}) });
    notifySpy.mockReset();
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
    const reads: Array<{
      load: (content: string) => void;
      error: () => void;
      abort: () => void;
    }> = [];

    beforeEach(() => {
      reads.length = 0;
      vi.stubGlobal(
        'FileReader',
        class extends EventTarget {
          result = '';
          readAsText() {
            reads.push({
              load: (content) => {
                this.result = content;
                this.dispatchEvent(new Event('load'));
              },
              error: () => {
                this.dispatchEvent(new Event('error'));
              },
              abort: () => {
                this.dispatchEvent(new Event('abort'));
              },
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
      act(() => reads[0].load('CERT'));

      expect(savedCertificate()).toEqual({ name: undefined, file: undefined });
    });

    it('keeps the newest certificate when reads finish out of order', async () => {
      await renderForm();
      selectCertificate('older.crt');
      selectCertificate('newer.crt');
      act(() => reads[1].load('NEWER'));
      act(() => reads[0].load('OLDER'));

      expect(savedCertificate()).toEqual({ name: 'newer.crt', file: 'NEWER' });
    });

    it('does not pair a new certificate name with the previous contents', async () => {
      await renderForm({ metadata: { ca_certificate: { name: 'old.crt', file: 'OLD' } } });
      selectCertificate('new.crt');

      expect(savedCertificate()).toEqual({ name: 'new.crt', file: undefined });
    });

    it('clears the certificate and notifies when the current read fails', async () => {
      await renderForm();
      selectCertificate('broken.crt');
      expect(screen.getByDisplayValue('broken.crt')).toBeInTheDocument();

      act(() => reads[0].error());

      expect(screen.queryByDisplayValue('broken.crt')).toBeNull();
      expect(screen.getByLabelText('Upload SSL Certificate e.g. .crt file')).toHaveValue('');
      expect(savedCertificate()).toEqual({ name: undefined, file: undefined });
      expect(notifySpy).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Failed to read CA certificate broken.crt',
        }),
      );
    });

    it('clears the certificate and notifies when the current read is aborted', async () => {
      await renderForm();
      selectCertificate('aborted.crt');
      expect(screen.getByDisplayValue('aborted.crt')).toBeInTheDocument();

      act(() => reads[0].abort());

      expect(screen.queryByDisplayValue('aborted.crt')).toBeNull();
      expect(screen.getByLabelText('Upload SSL Certificate e.g. .crt file')).toHaveValue('');
      expect(savedCertificate()).toEqual({ name: undefined, file: undefined });
      expect(notifySpy).toHaveBeenCalledWith(
        expect.objectContaining({
          message: 'Reading CA certificate aborted.crt was aborted',
        }),
      );
    });

    it('ignores a stale read failure after a newer certificate is selected', async () => {
      await renderForm();
      selectCertificate('older.crt');
      selectCertificate('newer.crt');
      act(() => reads[1].load('NEWER'));
      act(() => reads[0].error());
      act(() => reads[0].abort());

      expect(screen.getByDisplayValue('newer.crt')).toBeInTheDocument();
      expect(savedCertificate()).toEqual({ name: 'newer.crt', file: 'NEWER' });
      expect(notifySpy).not.toHaveBeenCalled();
    });
  });

  it('drops the previous certificate selection when its picker is reopened', async () => {
    await renderForm();
    const input = fileInput('upload-cacertificate');
    await userEvent.upload(input, new File(['CERT'], 'ca.crt'));
    await waitFor(() => expect(input.files).toHaveLength(1));

    fireEvent.click(screen.getByText('Clear'));
    fireEvent.click(input);

    expect(input.files).toHaveLength(0);
  });
});

describe('performance form validation errors on Clear', () => {
  it.each([
    ['URL', 'not-a-valid-url', '', 'Please enter a valid URL along with protocol'],
    ['JSON', 'https://example.com', '{invalid json', 'Please enter a valid JSON string'],
  ])('clears a lone %s validation error', async (_field, url, options, message) => {
    await renderForm();
    const urlInput = document.getElementById('url') as HTMLInputElement;
    const optionsInput = document.getElementById('additional_options') as HTMLTextAreaElement;
    fireEvent.change(urlInput, { target: { value: url } });
    if (options) fireEvent.change(optionsInput, { target: { value: options } });
    expect(screen.getByText(message)).toBeInTheDocument();

    await userEvent.click(screen.getByRole('button', { name: 'Clear' }));

    expect(urlInput).toHaveValue('');
    expect(optionsInput).toHaveValue('');
    expect(screen.queryByText(message)).toBeNull();
    expect(screen.getByRole('button', { name: 'Save Profile' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Run Test' })).toBeDisabled();
  });

  it('clears URL and JSON validation errors and keeps validation working afterward', async () => {
    await renderForm();

    const urlInput = document.getElementById('url') as HTMLInputElement;
    const additionalOptionsInput = document.getElementById(
      'additional_options',
    ) as HTMLTextAreaElement;

    fireEvent.change(urlInput, { target: { value: 'not-a-valid-url' } });
    fireEvent.change(additionalOptionsInput, { target: { value: '{invalid json' } });

    expect(screen.getByText('Please enter a valid URL along with protocol')).toBeInTheDocument();
    expect(screen.getByText('Please enter a valid JSON string')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Clear'));

    expect(urlInput).toHaveValue('');
    expect(additionalOptionsInput).toHaveValue('');
    expect(screen.queryByText('Please enter a valid URL along with protocol')).toBeNull();
    expect(screen.queryByText('Please enter a valid JSON string')).toBeNull();

    fireEvent.change(urlInput, { target: { value: 'still-invalid' } });
    fireEvent.change(additionalOptionsInput, { target: { value: '{bad' } });

    expect(screen.getByText('Please enter a valid URL along with protocol')).toBeInTheDocument();
    expect(screen.getByText('Please enter a valid JSON string')).toBeInTheDocument();

    fireEvent.change(urlInput, { target: { value: 'https://example.com' } });
    fireEvent.change(additionalOptionsInput, { target: { value: '{"qps": 10}' } });

    expect(screen.queryByText('Please enter a valid URL along with protocol')).toBeNull();
    expect(screen.queryByText('Please enter a valid JSON string')).toBeNull();
  });
});
