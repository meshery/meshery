import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const notify = vi.fn();
const dispatch = vi.fn();
const updateLoadTestPrefs = vi.fn().mockImplementation(() => ({
  unwrap: () => Promise.resolve(),
}));
let isSaving = false;

let selectedStore: any = {
  prefTest: {
    loadTestPref: { qps: 10, c: 5, t: '30s', gen: 'fortio' },
  },
  ui: { selectedK8sContexts: [] },
};

vi.mock('../../lib/prePopulatedOptions', () => ({
  durationOptions: ['10s', '30s', '1m', '5m'],
}));

vi.mock('../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('../../lib/event-types', () => ({
  EVENT_TYPES: { ERROR: 'error', SUCCESS: 'success' },
}));

vi.mock('@sistent/sistent', () => ({
  FormControl: ({ children, ...rest }: any) => <div {...rest}>{children}</div>,
  CircularProgress: ({ size }: any) => <div data-testid="loading" data-size={size} />,
  RadioGroup: ({ value, onChange, children, ...rest }: any) => (
    <div data-testid="radio-group" data-value={value} {...rest}>
      {React.Children.map(children, (child) =>
        React.cloneElement(child, {
          onClick: () => onChange?.({ target: { value: child.props.value } }),
        }),
      )}
    </div>
  ),
  FormControlLabel: ({ label, value, control, onClick, ...rest }: any) => (
    <label data-radio-value={value} onClick={onClick}>
      {control}
      <span>{label}</span>
    </label>
  ),
  TextField: ({ id, label, value, onChange, type }: any) => (
    <label>
      {label}
      <input
        data-testid={`textfield-${id}`}
        id={id}
        type={type}
        value={value || ''}
        onChange={onChange}
      />
    </label>
  ),
  Grid2: ({ children }: any) => <div>{children}</div>,
  Button: ({ children, onClick, disabled, ...rest }: any) => (
    <button onClick={onClick} disabled={disabled} {...rest}>
      {children}
    </button>
  ),
  CustomTooltip: ({ children }: any) => <>{children}</>,
  useTheme: () => ({
    palette: { mode: 'light', primary: { main: '#06f' } },
    spacing: (n: number) => n,
  }),
  styled: (Component: any) => () => {
    const StyledComponent = ({ children, ...props }: any) =>
      React.createElement(Component, props, children);
    return StyledComponent;
  },
  Autocomplete: ({ value, inputValue, onChange, onInputChange, renderInput }: any) => (
    <div data-testid="autocomplete">
      <input
        data-testid="duration-input"
        value={inputValue || ''}
        onChange={(e) => onInputChange?.(e, e.target.value, 'input')}
      />
      <button onClick={() => onChange?.({}, value)}>autocomplete-change</button>
      {renderInput && renderInput({})}
    </div>
  ),
  NoSsr: ({ children }: any) => <>{children}</>,
  Radio: () => <input type="radio" />,
  Box: ({ children, sx, ...rest }: any) => (
    <div data-sx={JSON.stringify(sx || {})} {...rest}>
      {children}
    </div>
  ),
  SaveIcon: () => <svg data-testid="save-icon" />,
}));

vi.mock('@/rtk-query/user', () => ({
  useGetLoadTestPrefsQuery: () => ({ data: undefined }),
  useUpdateLoadTestPrefsMutation: () => [
    (...args: any[]) => updateLoadTestPrefs(...args),
    { isLoading: isSaving },
  ],
}));

vi.mock('react-redux', () => ({
  useSelector: (fn: any) => fn(selectedStore),
  useDispatch: () => dispatch,
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: vi.fn(),
}));

vi.mock('@/store/slices/prefTest', () => ({
  updateLoadTestPref: vi.fn((arg: any) => arg),
}));

vi.mock('../../lib/load-test-prefs', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../lib/load-test-prefs')>();
  return {
    normalizeLoadTestPrefs: (p: any) => p,
    isRunnableLoadTestDuration: actual.isRunnableLoadTestDuration,
  };
});

import { updateProgress } from '@/store/slices/mesheryUi';
import MesherySettingsPerformanceComponent from './MesherySettingsPerformanceComponent';

describe('MesherySettingsPerformanceComponent', () => {
  beforeEach(() => {
    notify.mockReset();
    dispatch.mockReset();
    updateLoadTestPrefs.mockClear();
    (updateProgress as ReturnType<typeof vi.fn>).mockClear();
    isSaving = false;
    selectedStore = {
      prefTest: {
        loadTestPref: { qps: 10, c: 5, t: '30s', gen: 'fortio' },
      },
      ui: { selectedK8sContexts: [] },
    };
  });

  it('renders the form with initial values from redux state', () => {
    render(<MesherySettingsPerformanceComponent />);

    expect(screen.getByTestId('textfield-c')).toHaveValue(5);
    expect(screen.getByTestId('textfield-qps')).toHaveValue(10);
  });

  it('updates c (concurrent requests) when input changes', () => {
    render(<MesherySettingsPerformanceComponent />);
    const cInput = screen.getByTestId('textfield-c') as HTMLInputElement;
    fireEvent.change(cInput, { target: { value: '20' } });
    expect(cInput).toHaveValue(20);
  });

  it('updates qps when input changes', () => {
    render(<MesherySettingsPerformanceComponent />);
    const qpsInput = screen.getByTestId('textfield-qps') as HTMLInputElement;
    fireEvent.change(qpsInput, { target: { value: '50' } });
    expect(qpsInput).toHaveValue(50);
  });

  it('renders only fortio as a load generator radio option', () => {
    render(<MesherySettingsPerformanceComponent />);
    expect(screen.getByText('fortio')).toBeInTheDocument();
    expect(screen.queryByText('wrk2')).not.toBeInTheDocument();
  });

  it('calls updateLoadTestPrefs with the form values when Save is clicked', async () => {
    const user = userEvent.setup();
    render(<MesherySettingsPerformanceComponent />);

    const saveButton = screen.getByRole('button', { name: /Save/ });
    await user.click(saveButton);

    expect(updateLoadTestPrefs).toHaveBeenCalledWith(
      expect.objectContaining({
        loadTestPrefs: { qps: 10, c: 5, t: '30s', gen: 'fortio' },
      }),
    );
  });

  it('does not submit when t is invalid (no unit suffix)', async () => {
    render(<MesherySettingsPerformanceComponent />);
    const durationInput = screen.getByTestId('duration-input') as HTMLInputElement;

    fireEvent.change(durationInput, { target: { value: 'invalid' } });
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    expect(updateLoadTestPrefs).not.toHaveBeenCalled();
  });

  it.each([
    '1d',
    '1d1h',
    '1H30m',
    '0s',
    '0h0m',
    '1h30m',
    '0h45m',
    '1.5h',
    '500ms',
    '1s500ms',
    '1h.5m',
    '0h30m',
  ])('does not submit an unsupported duration (%s)', (duration) => {
    render(<MesherySettingsPerformanceComponent />);

    fireEvent.change(screen.getByTestId('duration-input'), { target: { value: duration } });
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    expect(updateLoadTestPrefs).not.toHaveBeenCalled();
  });

  it('saves other changes with an unchanged stored zero duration', () => {
    selectedStore.prefTest.loadTestPref.t = '0s';
    render(<MesherySettingsPerformanceComponent />);

    fireEvent.change(screen.getByTestId('textfield-qps'), { target: { value: '20' } });
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    expect(updateLoadTestPrefs).toHaveBeenCalledWith(
      expect.objectContaining({ loadTestPrefs: expect.objectContaining({ t: '0s', qps: 20 }) }),
    );
  });

  it('saves other changes with an unchanged stored compound duration', () => {
    selectedStore.prefTest.loadTestPref.t = '1h30m';
    render(<MesherySettingsPerformanceComponent />);

    fireEvent.change(screen.getByTestId('textfield-qps'), { target: { value: '20' } });
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    expect(updateLoadTestPrefs).toHaveBeenCalledWith(
      expect.objectContaining({ loadTestPrefs: expect.objectContaining({ t: '1h30m', qps: 20 }) }),
    );
  });

  it('rejects a zero duration entered after editing a stored zero', () => {
    selectedStore.prefTest.loadTestPref.t = '0s';
    render(<MesherySettingsPerformanceComponent />);

    fireEvent.change(screen.getByTestId('duration-input'), { target: { value: '1s' } });
    fireEvent.change(screen.getByTestId('duration-input'), { target: { value: '0s' } });
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    expect(updateLoadTestPrefs).not.toHaveBeenCalled();
  });

  it.each(['30s', '90s', '5m', '1h', '2h', '24h'])(
    'submits the supported duration %s',
    (duration) => {
      render(<MesherySettingsPerformanceComponent />);

      fireEvent.change(screen.getByTestId('duration-input'), { target: { value: duration } });
      fireEvent.click(screen.getByRole('button', { name: /Save/ }));

      expect(updateLoadTestPrefs).toHaveBeenCalledWith(
        expect.objectContaining({
          loadTestPrefs: expect.objectContaining({ t: duration }),
        }),
      );
    },
  );

  it('lowercases an uppercase duration before saving', () => {
    render(<MesherySettingsPerformanceComponent />);

    fireEvent.change(screen.getByTestId('duration-input'), { target: { value: '24H' } });
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    expect(updateLoadTestPrefs).toHaveBeenCalledWith(
      expect.objectContaining({
        loadTestPrefs: expect.objectContaining({ t: '24h' }),
      }),
    );
  });

  it('clears progress indicator when saving preferences fails', async () => {
    updateLoadTestPrefs.mockImplementationOnce(() => ({
      unwrap: () => Promise.reject(new Error('network failure')),
    }));

    render(<MesherySettingsPerformanceComponent />);
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    await waitFor(() => {
      expect(updateProgress).toHaveBeenNthCalledWith(1, { showProgress: true });
      expect(updateProgress).toHaveBeenNthCalledWith(2, { showProgress: false });
      expect(notify).toHaveBeenCalledWith(expect.objectContaining({ event_type: 'error' }));
      expect(dispatch).not.toHaveBeenCalled();
    });
  });

  it('rejects negative and fractional values for c and qps', () => {
    render(<MesherySettingsPerformanceComponent />);
    const cInput = screen.getByTestId('textfield-c') as HTMLInputElement;
    const qpsInput = screen.getByTestId('textfield-qps') as HTMLInputElement;

    for (const invalid of ['-5', '-0.5', '-0', '1.5', '1e21']) {
      fireEvent.change(cInput, { target: { value: invalid } });
      expect(cInput).toHaveValue(5);
    }
    for (const invalid of ['-10', '-0.5', '-0', '2.5', '1e21']) {
      fireEvent.change(qpsInput, { target: { value: invalid } });
      expect(qpsInput).toHaveValue(10);
    }

    fireEvent.click(screen.getByRole('button', { name: /Save/ }));
    expect(updateLoadTestPrefs).toHaveBeenCalledWith(
      expect.objectContaining({
        loadTestPrefs: expect.objectContaining({ c: 5, qps: 10 }),
      }),
    );
  });

  it('resets c and qps to 0 when cleared', () => {
    render(<MesherySettingsPerformanceComponent />);

    fireEvent.change(screen.getByTestId('textfield-c'), { target: { value: '' } });
    fireEvent.change(screen.getByTestId('textfield-qps'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /Save/ }));

    expect(updateLoadTestPrefs).toHaveBeenCalledWith(
      expect.objectContaining({
        loadTestPrefs: expect.objectContaining({ c: 0, qps: 0 }),
      }),
    );
  });

  it.each([
    [
      'RTK Query 500 error',
      { status: 500, data: { message: 'database unavailable' } },
      'There was an error saving your preferences: database unavailable',
    ],
    [
      'MeshKit error envelope',
      {
        status: 500,
        meshkit: {
          message: 'Unable to save preferences',
          code: 'meshery-server-1001',
          suggestedRemediation: ['Check database connection'],
        },
      },
      'There was an error saving your preferences: **Unable to save preferences**\n\n*Try:*\n- Check database connection\n\n`meshery-server-1001`',
    ],
    [
      'standard JS Error',
      new Error('network failure'),
      'There was an error saving your preferences: network failure',
    ],
    [
      'string rejection',
      'request timed out',
      'There was an error saving your preferences: request timed out',
    ],
    [
      'error without message',
      { status: 500, data: {} },
      'There was an error saving your preferences',
    ],
    [
      'MeshKit envelope with a blank message',
      { status: 500, meshkit: { message: ' ', code: '' } },
      '**There was an error saving your preferences**',
    ],
    [
      'MeshKit envelope with remediation but no message',
      {
        status: 500,
        meshkit: {
          message: '',
          code: 'meshery-server-1002',
          suggestedRemediation: ['Retry the request'],
        },
      },
      '**There was an error saving your preferences**\n\n*Try:*\n- Retry the request\n\n`meshery-server-1002`',
    ],
  ])(
    'shows the reason from a %s in the toast when saving preferences fails',
    async (_label, err, expectedMessage) => {
      updateLoadTestPrefs.mockImplementationOnce(() => ({
        unwrap: () => Promise.reject(err),
      }));

      render(<MesherySettingsPerformanceComponent />);
      fireEvent.click(screen.getByRole('button', { name: /Save/ }));

      await waitFor(() => {
        expect(notify).toHaveBeenCalledWith({
          message: expectedMessage,
          event_type: 'error',
        });
      });
    },
  );
});
