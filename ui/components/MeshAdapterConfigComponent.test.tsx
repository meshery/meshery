import React from 'react';
import { render, screen, act, fireEvent, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const showPrompt = vi.fn();
const manageAdapterMutator = vi.fn();
const getUserPrefTrigger = vi.fn();
const pingAdapterTrigger = vi.fn();
const notify = vi.fn();
const updateProgress = vi.fn();
const dispatch = vi.fn();

const makeAdapterPrefSavedLocallyError = () => ({
  status: 503,
  data: {
    error: 'unable to save user config data',
    code: 'meshery-server-1016',
    severity: 'ALERT',
    probableCause: ['User token might be invalid', 'db might be corrupted'],
    suggestedRemediation: ['Relogin to Meshery'],
    longDescription: [
      'preference saved locally but remote synchronization was not queued: remote preference queue is full',
    ],
  },
});

const defaultAdapters = [
  {
    name: 'ISTIO',
    adapterLocation: 'localhost:10000',
    uniqueID: 'adapter-istio-1',
  },
  {
    name: 'Linkerd',
    adapterLocation: 'localhost:10001',
    uniqueID: 'adapter-linkerd-2',
  },
];

vi.mock('@/rtk-query/system', () => ({
  useGetAdaptersQuery: () => ({ data: defaultAdapters }),
  useGetAvailableAdaptersQuery: () => ({ data: [] }),
  useLazyPingAdapterQuery: () => [pingAdapterTrigger],
  useManageAdapterMutation: () => [manageAdapterMutator],
}));

vi.mock('@/rtk-query/user', async () => {
  const { isPreferenceSavedLocallyError } = await import('@/rtk-query/preferenceSyncError');
  return {
    useLazyGetUserPrefQuery: () => [getUserPrefTrigger],
    isPreferenceSavedLocallyError,
  };
});

vi.mock('react-redux', () => ({
  useDispatch: () => dispatch,
  useSelector: (selector: (state: unknown) => unknown) =>
    selector({
      adapter: {
        meshAdapters: defaultAdapters,
        meshAdaptersts: {},
      },
    }),
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: (...args: any[]) => updateProgress(...args),
}));

vi.mock('@/store/slices/adapter', () => ({
  updateAdaptersInfo: (payload: any) => ({ type: 'adapter/updateAdaptersInfo', payload }),
}));

vi.mock('../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('./general/PromptComponent', () => ({
  default: React.forwardRef(function Prompt(_props, ref) {
    React.useImperativeHandle(ref, () => ({ show: showPrompt }));
    return <div data-testid="prompt-component" />;
  }),
}));

vi.mock('./general/ReactSelectWrapper', () => ({
  default: ({ label, value, onChange }: any) => (
    <div data-testid={`select-${label}`}>
      <input
        data-testid={`select-input-${label}`}
        value={value?.value ?? value ?? ''}
        onChange={(e) => onChange?.({ value: e.target.value, label: e.target.value })}
      />
    </div>
  ),
}));

vi.mock('./general/CustomAvatar', () => ({
  default: ({ children, color }: any) => (
    <div data-testid="adapter-badge" data-color={color}>
      {children}
    </div>
  ),
}));

vi.mock('@meshery/schemas/permissions', () => ({
  Keys: new Proxy({}, { get: () => ({ id: 'id', function: 'fn' }) }),
}));

vi.mock('css/icons.styles', () => ({
  iconMedium: {},
}));

vi.mock('@sistent/sistent', () => {
  const styled = (Component: any) => () => {
    const Styled = (props: any) => <Component {...props}>{props.children}</Component>;
    Styled.displayName = 'StyledMock';
    return Styled;
  };

  return {
    styled,
    NoSsr: ({ children }: any) => <>{children}</>,
    Grid2: ({ children }: any) => <div>{children}</div>,
    Typography: ({ children }: any) => <span>{children}</span>,
    Button: ({ children, onClick, ...rest }: any) => (
      <button onClick={onClick} {...rest}>
        {children}
      </button>
    ),
    Chip: ({ label, onDelete, onClick, icon }: any) => (
      <div data-testid={`adapter-chip-${label}`}>
        {icon}
        <span data-testid="chip-label" onClick={onClick}>
          {label}
        </span>
        {onDelete && (
          <button data-testid={`chip-delete-btn-${label}`} onClick={onDelete}>
            delete
          </button>
        )}
      </div>
    ),
    TextField: (props: any) => <input data-testid="text-field" {...props} />,
    Tooltip: ({ children }: any) => <>{children}</>,
    Avatar: () => <img data-testid="avatar" alt="" />,
    useTheme: () => ({
      spacing: (val: number) => `${val * 8}px`,
      palette: {
        background: { card: '#fff' },
        icon: { default: '#000' },
      },
    }),
    PROMPT_VARIANTS: { DANGER: 'danger' },
  };
});

import MeshAdapterConfigComponent from './MeshAdapterConfigComponent';

describe('MeshAdapterConfigComponent - Adapter Deletion Confirmation', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    showPrompt.mockResolvedValue('CANCEL');
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.resolve([]),
    });
  });

  it('clicking the adapter delete icon opens the confirmation prompt without calling manageAdapter', async () => {
    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const deleteBtn = screen.getByTestId('chip-delete-btn-localhost:10000');
    await user.click(deleteBtn);

    expect(showPrompt).toHaveBeenCalledTimes(1);
    expect(showPrompt).toHaveBeenCalledWith(
      expect.objectContaining({
        title: 'Delete Adapter?',
        subtitle: expect.stringContaining('localhost:10000'),
        primaryOption: 'DELETE',
        variant: 'danger',
      }),
    );
    expect(manageAdapterMutator).not.toHaveBeenCalled();
  });

  it('clicking Cancel closes the dialog and does not send any DELETE mutation', async () => {
    showPrompt.mockResolvedValue('CANCEL');
    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const deleteBtn = screen.getByTestId('chip-delete-btn-localhost:10000');
    await user.click(deleteBtn);

    expect(showPrompt).toHaveBeenCalledTimes(1);
    expect(manageAdapterMutator).not.toHaveBeenCalled();
    expect(dispatch).not.toHaveBeenCalled();
  });

  it('confirming Delete calls manageAdapter with correct payload and updates adapter state', async () => {
    showPrompt.mockResolvedValue('DELETE');
    const updatedAdapters: any[] = [];
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.resolve(updatedAdapters),
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const deleteBtn = screen.getByTestId('chip-delete-btn-localhost:10000');
    await user.click(deleteBtn);

    expect(showPrompt).toHaveBeenCalledTimes(1);
    expect(manageAdapterMutator).toHaveBeenCalledTimes(1);
    expect(manageAdapterMutator).toHaveBeenCalledWith({
      method: 'DELETE',
      adapter: 'localhost:10000',
    });

    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter removed.',
      }),
    );
    expect(dispatch).toHaveBeenCalledWith({
      type: 'adapter/updateAdaptersInfo',
      payload: { meshAdapters: updatedAdapters },
    });
  });

  it('prompt rejection displays prompt error and does not report adapter deletion error', async () => {
    const promptError = new Error('Dialog cancelled unexpectedly');
    showPrompt.mockRejectedValue(promptError);

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const deleteBtn = screen.getByTestId('chip-delete-btn-localhost:10000');
    await user.click(deleteBtn);

    expect(showPrompt).toHaveBeenCalledTimes(1);
    expect(manageAdapterMutator).not.toHaveBeenCalled();
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Failed to display confirmation prompt',
        details: promptError.toString(),
      }),
    );
    expect(notify).not.toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter was not removed due to an error',
      }),
    );
  });

  it('failed deletion preserves existing error handling and does not update adapter state', async () => {
    showPrompt.mockResolvedValue('DELETE');
    const deleteError = new Error('Network failure');
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.reject(deleteError),
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const deleteBtn = screen.getByTestId('chip-delete-btn-localhost:10000');
    await user.click(deleteBtn);

    expect(showPrompt).toHaveBeenCalledTimes(1);
    expect(manageAdapterMutator).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter was not removed due to an error',
        details: deleteError.toString(),
      }),
    );
    expect(dispatch).not.toHaveBeenCalled();
  });

  it('allows clicking delete on another adapter while first prompt is waiting, without locking', async () => {
    // Keep the prompt unresolved for the first adapter
    let resolveFirstPrompt: (val: string) => void;
    const firstPromptPromise = new Promise<string>((resolve) => {
      resolveFirstPrompt = resolve;
    });

    showPrompt.mockReturnValueOnce(firstPromptPromise).mockResolvedValueOnce('CANCEL');

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const firstDeleteBtn = screen.getByTestId('chip-delete-btn-localhost:10000');
    const secondDeleteBtn = screen.getByTestId('chip-delete-btn-localhost:10001');

    // Click first adapter delete
    await user.click(firstDeleteBtn);
    expect(showPrompt).toHaveBeenCalledTimes(1);

    // Deletion lock is NOT held while prompt is waiting, so clicking second adapter's delete icon is not blocked
    await user.click(secondDeleteBtn);
    expect(showPrompt).toHaveBeenCalledTimes(2);

    // Resolve first prompt as CANCEL
    await act(async () => {
      resolveFirstPrompt('CANCEL');
    });

    expect(manageAdapterMutator).not.toHaveBeenCalled();
  });

  it('repeated clicks while deletion is in progress do not trigger duplicate mutations', async () => {
    let resolveDeletePromise: (val: any) => void;
    const deletePromise = new Promise((resolve) => {
      resolveDeletePromise = resolve;
    });

    showPrompt.mockResolvedValue('DELETE');
    manageAdapterMutator.mockReturnValue({
      unwrap: () => deletePromise,
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const deleteBtn = screen.getByTestId('chip-delete-btn-localhost:10000');

    // First click initiates delete flow and resolves prompt to DELETE
    const firstClick = user.click(deleteBtn);

    // Second click during active in-flight mutation
    await user.click(deleteBtn);

    // Finish first deletion
    await act(async () => {
      resolveDeletePromise!([]);
      await firstClick;
    });

    expect(manageAdapterMutator).toHaveBeenCalledTimes(1);
  });

  it('clicking the adapter chip label still invokes pingAdapter (preserves selection/ping)', async () => {
    pingAdapterTrigger.mockReturnValue({
      unwrap: () => Promise.resolve({}),
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    const chipLabels = screen.getAllByTestId('chip-label');
    await user.click(chipLabels[0]);

    expect(pingAdapterTrigger).toHaveBeenCalledWith('localhost:10000');
    expect(manageAdapterMutator).not.toHaveBeenCalled();
    expect(showPrompt).not.toHaveBeenCalled();
  });
});

describe('MeshAdapterConfigComponent - Adapter Configuration & Partial Save', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.resolve(defaultAdapters),
    });
    getUserPrefTrigger.mockResolvedValue({
      isError: false,
      data: { meshAdapters: defaultAdapters },
    });
  });

  it('configures adapter on 200 OK and updates UI and Redux state', async () => {
    const newAdapter = {
      name: 'Cilium',
      adapterLocation: 'localhost:10012',
      uniqueID: 'adapter-cilium-3',
    };
    const updated = [...defaultAdapters, newAdapter];
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.resolve(updated),
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    await user.type(screen.getByTestId('select-input-Mesh Adapter URL'), 'localhost:10012');
    await user.click(screen.getByTestId('adapter-connect-button'));

    expect(manageAdapterMutator).toHaveBeenCalledWith({
      meshLocationURL: 'localhost:10012',
    });
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter configured.',
        event_type: { type: 'success' },
      }),
    );
    expect(dispatch).toHaveBeenCalledWith({
      type: 'adapter/updateAdaptersInfo',
      payload: { meshAdapters: updated },
    });
    expect(screen.getByTestId('adapter-chip-localhost:10012')).toBeInTheDocument();
  });

  it('updates UI and Redux from GET /api/user/prefs when POST returns 503 local-save envelope', async () => {
    const newAdapter = {
      name: 'Cilium',
      adapterLocation: 'localhost:10012',
      uniqueID: 'adapter-cilium-3',
    };
    const persisted = [...defaultAdapters, newAdapter];
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.reject(makeAdapterPrefSavedLocallyError()),
    });
    getUserPrefTrigger.mockResolvedValue({
      isError: false,
      data: { meshAdapters: persisted },
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    await user.type(screen.getByTestId('select-input-Mesh Adapter URL'), 'localhost:10012');
    await user.click(screen.getByTestId('adapter-connect-button'));

    expect(getUserPrefTrigger).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter configured locally, but remote synchronization was not queued.',
        event_type: { type: 'warning' },
      }),
    );
    expect(notify).not.toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter was not configured due to an error',
      }),
    );
    expect(dispatch).toHaveBeenCalledWith({
      type: 'adapter/updateAdaptersInfo',
      payload: { meshAdapters: persisted },
    });
    expect(screen.getByTestId('adapter-chip-localhost:10012')).toBeInTheDocument();
    expect(screen.getByTestId('select-input-Mesh Adapter URL')).toHaveValue('');
  });

  it('falls back to local merge when GET /api/user/prefs resolves with isError and stale data after 503', async () => {
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.reject(makeAdapterPrefSavedLocallyError()),
    });
    getUserPrefTrigger.mockResolvedValue({
      isError: true,
      error: { status: 500 },
      data: { meshAdapters: defaultAdapters },
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    await user.type(screen.getByTestId('select-input-Mesh Adapter URL'), 'localhost:10012');
    await user.click(screen.getByTestId('adapter-connect-button'));

    expect(getUserPrefTrigger).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter configured locally, but remote synchronization was not queued.',
        event_type: { type: 'warning' },
      }),
    );
    const expectedMerged = [
      ...defaultAdapters,
      {
        adapterLocation: 'localhost:10012',
        name: '',
        version: '',
        uniqueID: 'localhost:10012',
      },
    ];
    expect(dispatch).toHaveBeenCalledWith({
      type: 'adapter/updateAdaptersInfo',
      payload: { meshAdapters: expectedMerged },
    });
    expect(screen.getByTestId('adapter-chip-localhost:10012')).toBeInTheDocument();
  });

  it('shows error toast and does not update state for non-local-save errors', async () => {
    const err = {
      status: 503,
      data: { error: 'service unavailable' },
    };
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.reject(err),
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    await user.type(screen.getByTestId('select-input-Mesh Adapter URL'), 'localhost:10012');
    await user.click(screen.getByTestId('adapter-connect-button'));

    expect(getUserPrefTrigger).not.toHaveBeenCalled();
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter was not configured due to an error',
        event_type: { type: 'error' },
      }),
    );
    expect(dispatch).not.toHaveBeenCalled();
    expect(screen.queryByTestId('adapter-chip-localhost:10012')).not.toBeInTheDocument();
  });

  it('explains an already-connected adapter on 409 and shows the saved list from GET /api/user/prefs', async () => {
    // The saved list has an adapter this page hasn't seen yet, as after a connect whose
    // response never arrived.
    const saved = [
      ...defaultAdapters,
      { name: 'Cilium', adapterLocation: 'localhost:10012', uniqueID: 'adapter-cilium-3' },
    ];
    manageAdapterMutator.mockReturnValue({
      unwrap: () =>
        Promise.reject({
          status: 409,
          data: {
            error: 'Adapter is already connected',
            code: 'meshery-server-1539',
            severity: 'ALERT',
            longDescription: [
              'An adapter at this address is already connected, so nothing was added.',
              'Address: localhost:10012',
            ],
          },
        }),
    });
    getUserPrefTrigger.mockResolvedValue({ isError: false, data: { meshAdapters: saved } });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    await user.type(screen.getByTestId('select-input-Mesh Adapter URL'), 'localhost:10012');
    await user.click(screen.getByTestId('adapter-connect-button'));

    expect(getUserPrefTrigger).toHaveBeenCalledTimes(1);
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter at localhost:10012 is already connected.',
        event_type: { type: 'info' },
      }),
    );
    expect(notify).not.toHaveBeenCalledWith(
      expect.objectContaining({ message: 'Adapter was not configured due to an error' }),
    );
    expect(dispatch).toHaveBeenCalledWith({
      type: 'adapter/updateAdaptersInfo',
      payload: { meshAdapters: saved },
    });
    expect(screen.getByTestId('adapter-chip-localhost:10012')).toBeInTheDocument();
  });

  it('keeps the current list on 409 when the saved list cannot be read', async () => {
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.reject({ status: 409, data: { code: 'meshery-server-1539' } }),
    });
    getUserPrefTrigger.mockRejectedValue(new Error('network down'));

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    await user.type(screen.getByTestId('select-input-Mesh Adapter URL'), 'localhost:10000');
    await user.click(screen.getByTestId('adapter-connect-button'));

    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter at localhost:10000 is already connected.',
        event_type: { type: 'info' },
      }),
    );
    expect(dispatch).toHaveBeenCalledWith({
      type: 'adapter/updateAdaptersInfo',
      payload: { meshAdapters: defaultAdapters },
    });
  });

  it('shows the generic error for a 409 that is not the already-connected error', async () => {
    manageAdapterMutator.mockReturnValue({
      unwrap: () => Promise.reject({ status: 409, data: { code: 'meshery-server-9999' } }),
    });

    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);

    await user.type(screen.getByTestId('select-input-Mesh Adapter URL'), 'localhost:10012');
    await user.click(screen.getByTestId('adapter-connect-button'));

    expect(getUserPrefTrigger).not.toHaveBeenCalled();
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        message: 'Adapter was not configured due to an error',
        event_type: { type: 'error' },
      }),
    );
    expect(dispatch).not.toHaveBeenCalled();
  });
});

describe('MeshAdapterConfigComponent - Adapter Deployment', () => {
  it('keeps the adapter state when Deploy is clicked without a port', async () => {
    const user = userEvent.setup();
    render(<MeshAdapterConfigComponent />);
    const badgeColor = () =>
      within(screen.getByTestId('adapter-chip-localhost:10000')).getByTestId('adapter-badge')
        .dataset.color;
    const port = document.querySelector('#deployPort') as HTMLInputElement;
    // The component animates the label that the mocked TextField does not render.
    port.after(document.createElement('label'));
    fireEvent.change(screen.getByTestId('select-input-Available Adapters'), {
      target: { value: 'ISTIO' },
    });
    fireEvent.change(port, { target: { value: '' } });
    const colorBeforeDeploy = badgeColor();
    expect(colorBeforeDeploy).toBeTruthy();

    await user.click(screen.getByTestId('adapter-deploy-button'));

    expect(badgeColor()).toBe(colorBeforeDeploy);
  });
});
