import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const canSpy = vi.fn((_key?: unknown) => true);
import { withMeshkitErrorTransform } from '@meshery/schemas/api';
import { Keys } from '@meshery/schemas/permissions';
import type { BaseQueryApi, FetchBaseQueryError } from '@reduxjs/toolkit/query';
import customValidator from '@/utils/rjsfValidator';
import InfoModal from './InfoModal';

const createRtkMutationResult = (outcome: { data?: unknown; error?: unknown } = { data: {} }) => {
  const promise = Promise.resolve(outcome) as Promise<{ data?: unknown; error?: unknown }> & {
    unwrap: () => Promise<unknown>;
  };
  promise.unwrap = () =>
    'error' in outcome && outcome.error !== undefined
      ? Promise.reject(outcome.error)
      : Promise.resolve(outcome.data);
  return promise;
};

const notify = vi.fn();
const enqueueSnackbar = vi.fn();
const closeSnackbar = vi.fn();
const updatePatternMock =
  vi.fn<(request: { updateBody: string }) => ReturnType<typeof createRtkMutationResult>>();
const publishMock =
  vi.fn<(request: { publishBody: string }) => ReturnType<typeof createRtkMutationResult>>();
const mockGetUserById = vi.fn();
const mockGetProviderCapabilities = vi.fn();
const mockGetMeshModels = vi.fn();

let mockState: any = { ui: { user: { id: 'u1', roleNames: ['admin'] } } };
let mockFormRefMounted = true;

vi.mock('react-redux', async (importOriginal) => ({
  ...(await importOriginal<typeof import('react-redux')>()),
  useSelector: (fn: any) => fn(mockState),
}));

vi.mock('@/rtk-query/design', () => ({
  usePublishPatternMutation: () => [publishMock],
  useUpdatePatternFileMutation: () => [updatePatternMock],
}));

// The options argument is forwarded on purpose: the `skip` guard that keeps the
// modal from firing a redundant by-id lookup lives there, so a mock that drops
// it would let the guard be deleted with the suite still green.
vi.mock('@/rtk-query/user', () => ({
  useGetUserByIdQuery: (id: string, options?: unknown) => mockGetUserById(id, options),
  useGetProviderCapabilitiesQuery: () => mockGetProviderCapabilities(),
}));

vi.mock('@/api/meshmodel', () => ({
  getMeshModels: () => mockGetMeshModels(),
}));

vi.mock('@/utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('@/store/ProviderStoreWrapper', () => ({
  default: ({ children }: any) => <div data-testid="provider-wrapper">{children}</div>,
}));

vi.mock('@/store/slices/mesheryUi', () => ({
  updateProgress: vi.fn(),
}));

vi.mock('@/utils/objects', () => ({
  filterEmptyFields: (obj: any) => obj || {},
}));

vi.mock('@/utils/TooltipButton', () => ({
  default: ({ children, title, onClick }: any) => (
    <span data-testid="tooltip-btn" data-title={title} onClick={onClick}>
      {children}
    </span>
  ),
}));

vi.mock('../../../../utils/utils', async () => {
  const { default: lodash } = await import('lodash');
  return {
    getDesignVersion: (r: any) => r?.version || '',
    getSharableCommonHostAndprotocolLink: (r: any) => `https://meshery.io/${r?.id}`,
    modifyRJSFSchema: (schema: object, path: string, value: unknown) =>
      lodash.set(lodash.cloneDeep(schema), path, value),
  };
});

vi.mock('../../../../utils/hooks/useNotification', () => ({
  useNotification: () => ({ notify }),
}));

vi.mock('../../../../rtk-query/user', () => ({
  useGetUserByIdQuery: (id: string, options?: unknown) => mockGetUserById(id, options),
  useGetProviderCapabilitiesQuery: () => mockGetProviderCapabilities(),
}));

vi.mock('../../../../lib/event-types', () => ({
  EVENT_TYPES: { SUCCESS: 'success', ERROR: 'error' },
}));

vi.mock('../../../../constants/endpoints', () => ({
  MESHERY_CLOUD_PROD: 'https://cloud.meshery.io',
}));

vi.mock('../../../../css/icons.styles', () => ({
  iconMedium: {},
  iconSmall: {},
}));

vi.mock('../../../../assets/icons/Pattern', () => ({
  default: () => <svg data-testid="pattern-icon" />,
}));

vi.mock('@/assets/icons/ServiceMesheryIcon', () => ({
  default: () => <svg data-testid="service-icon" />,
}));

vi.mock('@/assets/icons', () => ({
  Close: () => <svg data-testid="close-icon" />,
  Lock: () => <svg data-testid="lock-icon" />,
  Public: () => <svg data-testid="public-icon" />,
  InfoOutlinedIcon: () => <svg data-testid="info-outlined-icon" />,
}));

vi.mock(
  '@/components/meshery-mesh-interface/PatternService/RJSFCustomComponents/CustomSelectWidget',
  () => ({
    default: ({ value, disabled, options, onChange }: any) => (
      <select
        multiple
        aria-label="Technology"
        value={value ?? []}
        disabled={disabled}
        onChange={(event) => {
          event.stopPropagation();
          onChange(Array.from(event.target.selectedOptions, (option) => option.value));
        }}
      >
        {options.enumOptions?.map(({ label, value }: any) => (
          <option key={String(value)} value={String(value)}>
            {label}
          </option>
        ))}
      </select>
    ),
  }),
);

vi.mock('@/components/meshery-mesh-interface/PatternService/RJSF_wrapper', async () => {
  const { optionsList } = await import('@rjsf/utils');
  return {
    default: function MockCatalogForm({ formData, formRef, jsonSchema, onChange, uiSchema }: any) {
      const [data, setData] = React.useState(formData);
      const schemaRef = React.useRef({ ...jsonSchema });
      React.useEffect(() => {
        schemaRef.current = { ...jsonSchema };
      }, [jsonSchema]);
      React.useImperativeHandle(
        mockFormRefMounted ? formRef : null,
        () => ({
          state: {
            formData: data,
            get schema() {
              return schemaRef.current;
            },
            set schema(nextSchema: object) {
              schemaRef.current = nextSchema;
            },
          },
          setFieldValue: (field: string, value: unknown) =>
            setData((draft: object) => ({ ...draft, [field]: value })),
          validateForm: () =>
            customValidator.validateFormData(data, schemaRef.current).errors.length === 0,
        }),
        [data],
      );

      React.useEffect(() => {
        if (data === formData) return;
        const timer = setTimeout(() => onChange(data), 400);
        return () => clearTimeout(timer);
      }, [data, formData, onChange]);

      const choices = optionsList(jsonSchema.properties?.compatibility?.items ?? {});
      const TechnologyWidget = uiSchema.compatibility['ui:widget'];
      return (
        <>
          <input
            aria-label="Catalog description"
            value={data?.patternInfo ?? ''}
            onChange={(event) => setData({ ...data, patternInfo: event.target.value })}
          />
          <input
            aria-label="Catalog caveats"
            value={data?.patternCaveats ?? ''}
            onChange={(event) => setData({ ...data, patternCaveats: event.target.value })}
          />
          <TechnologyWidget
            value={data?.compatibility ?? []}
            disabled={uiSchema?.compatibility?.['ui:disabled']}
            options={{ enumOptions: choices }}
            onChange={(value) =>
              setData({
                ...data,
                compatibility: value,
              })
            }
          />
        </>
      );
    },
  };
});

vi.mock('notistack', () => ({
  useSnackbar: () => ({ enqueueSnackbar, closeSnackbar }),
}));

vi.mock('./styles', () => ({
  ActionContainer: ({ children }: any) => <div data-testid="action-container">{children}</div>,
  CopyLinkButton: ({ children }: any) => <span>{children}</span>,
  CreatAtContainer: ({ children }: any) => <span>{children}</span>,
  ResourceName: ({ children }: any) => <span data-testid="resource-name">{children}</span>,
}));

vi.mock('@sistent/sistent', () => {
  const styled = (Component: any) => () => {
    const Styled = (props: any) => <Component {...props}>{props.children}</Component>;
    Styled.displayName = 'StyledMock';
    return Styled;
  };
  return {
    Avatar: ({ src }: any) => <img data-testid="avatar" alt="avatar" src={src} />,
    Box: ({ children, style }: any) => <div style={style}>{children}</div>,
    Button: ({ children, onClick, disabled, ...rest }: any) => (
      <button onClick={onClick} disabled={disabled} {...rest}>
        {children}
      </button>
    ),
    CircularProgress: () => <div data-testid="progress" />,
    CustomTooltip: ({ children, title }: any) => (
      <span data-tooltip={String(title)}>{children}</span>
    ),
    getFormatDate: (d: string) => `date:${d}`,
    Grid: ({ children }: any) => <div>{children}</div>,
    IconButton: ({ children, onClick }: any) => <button onClick={onClick}>{children}</button>,
    Link: ({ children, href }: any) => <a href={href}>{children}</a>,
    Modal: ({ open, closeModal, title, children }: any) =>
      open ? (
        <div data-testid="modal" data-title={title}>
          <button onClick={closeModal} aria-label="modal-close">
            close
          </button>
          {children}
        </div>
      ) : null,
    ModalBody: ({ children }: any) => <div data-testid="modal-body">{children}</div>,
    ModalButtonPrimary: ({ children, onClick, disabled }: any) => (
      <button onClick={onClick} disabled={disabled} data-testid="save-btn">
        {children}
      </button>
    ),
    ModalButtonSecondary: ({ children, onClick, disabled }: any) => (
      <button onClick={onClick} disabled={disabled} data-testid="publish-btn">
        {children}
      </button>
    ),
    ModalFooter: ({ children }: any) => <div data-testid="modal-footer">{children}</div>,
    publishCatalogItemSchema: {
      type: 'object',
      properties: {
        compatibility: { type: 'array', uniqueItems: true, minItems: 1, items: { type: 'string' } },
        patternCaveats: { type: 'string', maxLength: 500 },
        patternInfo: { type: 'string', minLength: 1 },
        type: {
          type: 'string',
          enum: [
            'Deployment',
            'Observability',
            'Resiliency',
            'Scaling',
            'Security',
            'Traffic-management',
            'Troubleshooting',
            'Workloads',
          ],
        },
      },
      required: ['compatibility', 'patternCaveats', 'patternInfo', 'type'],
    },
    publishCatalogItemUiSchema: {},
    Skeleton: () => <div data-testid="skeleton" />,
    Typography: ({ children, variant }: any) => <span data-variant={variant}>{children}</span>,
    VisibilityChipMenu: ({ value, onChange, enabled }: any) => (
      <button
        data-testid="visibility-menu"
        data-value={value}
        data-enabled={String(enabled)}
        onClick={() => onChange('private')}
      >
        {value}
      </button>
    ),
    useTheme: () => ({
      palette: {
        common: { white: '#fff' },
        divider: '#ccc',
      },
      shadows: ['none', 's1', 's2', 's3', 's4', 's5', 's6', 's7', 's8'],
    }),
    styled,
    useHasPermission: (key: { id?: string }) => canSpy(key),
  };
});

const baseSelectedResource = {
  id: 'p1',
  name: 'My Design',
  userId: 'u1',
  visibility: 'public',
  catalogData: {
    patternCaveats: 'foo',
    patternInfo: 'bar',
    type: 'deployment',
    compatibility: ['kubernetes'],
  },
  patternFile: 'name: x\n',
  createdAt: '2024-01-01',
  updatedAt: '2024-02-01',
};

describe('InfoModal', () => {
  beforeEach(() => {
    canSpy.mockClear();
    canSpy.mockReturnValue(true);
    notify.mockReset();
    enqueueSnackbar.mockReset();
    closeSnackbar.mockReset();
    updatePatternMock.mockReset();
    updatePatternMock.mockImplementation(() => createRtkMutationResult({ data: {} }));
    publishMock.mockReset();
    publishMock.mockImplementation(() => createRtkMutationResult({ data: {} }));
    mockGetUserById.mockReset();
    mockGetUserById.mockReturnValue({
      data: { id: 'user-1', firstName: 'Bob', lastName: 'Jones', avatarUrl: '/b.png' },
    });
    mockGetProviderCapabilities.mockReset();
    mockGetProviderCapabilities.mockReturnValue({ data: { providerType: 'remote' } });
    mockGetMeshModels.mockResolvedValue({
      models: [{ name: 'kubernetes', displayName: 'Kubernetes' }],
    });
    mockState = { ui: { user: { id: 'u1', roleNames: ['admin'] } } };
  });

  it('renders the InfoModal with the resource name as title', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByTestId('modal')).toHaveAttribute('data-title', 'My Design');
    expect(screen.getByTestId('provider-wrapper')).toBeInTheDocument();
  });

  it('renders nothing when modal is closed', () => {
    render(
      <InfoModal
        infoModalOpen={false}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.queryByTestId('modal')).not.toBeInTheDocument();
  });

  it('shows the resource name in the content', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByTestId('resource-name')).toHaveTextContent('My Design');
  });

  it('renders the publish to catalog button', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByTestId('publish-btn')).toHaveTextContent('Publish to Catalog');
  });

  it('enables Publish to Catalog for an owner holding the publish permission', async () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByTestId('publish-btn')).toBeEnabled());
    expect(canSpy).toHaveBeenCalledWith(Keys.CatalogManagementPublishDesign);
  });

  it('disables Publish to Catalog when the publish permission is denied', async () => {
    canSpy.mockReturnValue(false);
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    await screen.findByDisplayValue('bar');
    expect(screen.getByTestId('publish-btn')).toBeDisabled();
  });

  it('disables Publish to Catalog when the signed-in user does not own the design', async () => {
    mockState = { ui: { user: { id: 'someone-else', roleNames: ['admin'] } } };
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    await screen.findByDisplayValue('bar');
    expect(screen.getByTestId('publish-btn')).toBeDisabled();
  });

  it('shows Published when the resource is already published', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={{ ...baseSelectedResource, visibility: 'published' }}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByTestId('publish-btn')).toHaveTextContent('Published');
  });

  it('renders the visibility menu', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByTestId('visibility-menu')).toHaveAttribute('data-value', 'public');
  });

  it('copies the link via the tooltip button', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn();
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      writable: true,
      configurable: true,
    });

    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    await user.click(screen.getByTestId('tooltip-btn'));
    expect(writeText).toHaveBeenCalledWith('https://meshery.io/p1');
    await waitFor(() => expect(enqueueSnackbar).toHaveBeenCalled());
  });

  describe('when the Clipboard API cannot write the link', () => {
    const originalClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    const originalExecCommand = Object.getOwnPropertyDescriptor(document, 'execCommand');

    afterEach(() => {
      if (originalClipboard) {
        Object.defineProperty(navigator, 'clipboard', originalClipboard);
      } else {
        delete (navigator as { clipboard?: unknown }).clipboard;
      }
      if (originalExecCommand) {
        Object.defineProperty(document, 'execCommand', originalExecCommand);
      } else {
        delete (document as { execCommand?: unknown }).execCommand;
      }
    });

    const clickCopyLink = async (clipboard: unknown, execCommandResult: boolean) => {
      const user = userEvent.setup();
      Object.defineProperty(navigator, 'clipboard', {
        value: clipboard,
        writable: true,
        configurable: true,
      });
      const copied: { value: string; insideDialog: boolean }[] = [];
      document.execCommand = vi.fn(() => {
        const textarea = document.querySelector<HTMLTextAreaElement>('textarea')!;
        copied.push({
          value: textarea.value,
          insideDialog: textarea.closest('[data-testid="modal"]') !== null,
        });
        return execCommandResult;
      });

      render(
        <InfoModal
          infoModalOpen={true}
          handleInfoModalClose={vi.fn()}
          resourceOwnerID="u1"
          selectedResource={baseSelectedResource}
          patternFetcher={vi.fn()}
        />,
      );
      await user.click(screen.getByTestId('tooltip-btn'));
      return copied;
    };

    it('copies the link over plain HTTP, where navigator.clipboard is missing', async () => {
      const copied = await clickCopyLink(undefined, true);

      await waitFor(() => expect(enqueueSnackbar).toHaveBeenCalled());
      expect(copied).toEqual([{ value: 'https://meshery.io/p1', insideDialog: true }]);
      expect(document.querySelector('textarea')).toBeNull();
      expect(notify).not.toHaveBeenCalled();
    });

    it('reports a failure instead of claiming the link was copied', async () => {
      const copied = await clickCopyLink(
        { writeText: vi.fn().mockRejectedValue(new Error('denied')) },
        false,
      );

      await waitFor(() =>
        expect(notify).toHaveBeenCalledWith({
          message: 'Failed to copy link',
          event_type: 'error',
        }),
      );
      expect(copied).toEqual([{ value: 'https://meshery.io/p1', insideDialog: true }]);
      expect(enqueueSnackbar).not.toHaveBeenCalled();
    });
  });

  it('shows the design image fallback when imageURL is not present', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={{
          ...baseSelectedResource,
          catalogData: { ...baseSelectedResource.catalogData, imageURL: undefined },
        }}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByTestId('service-icon')).toBeInTheDocument();
  });

  it('renders the design image when imageURL is provided', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={{
          ...baseSelectedResource,
          catalogData: {
            ...baseSelectedResource.catalogData,
            imageURL: ['/design-1.png'],
          },
        }}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByAltText('My Design')).toHaveAttribute('src', '/design-1.png');
  });

  it('renders the owner from the design embedded user profile', () => {
    // The schemas design.MesheryPattern contract joins the owner profile onto
    // the design as `user`. The modal must render it directly (no lookup), the
    // root-cause fix for "Owner: undefined undefined".
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={{
          ...baseSelectedResource,
          user: { id: 'u9', firstName: 'Ada', lastName: 'Lovelace', avatarUrl: '/a.png' },
        }}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByText('Ada Lovelace')).toBeInTheDocument();
    // The embedded profile wins over the by-id lookup mock (Bob Jones).
    expect(screen.queryByText('Bob Jones')).not.toBeInTheDocument();
    const tooltips = Array.from(document.querySelectorAll('[data-tooltip]')).map((el) =>
      el.getAttribute('data-tooltip'),
    );
    expect(tooltips).toContain('Owner: Ada Lovelace');
    // The redundant by-id request must actually be suppressed, not merely
    // out-ranked by the `??`.
    expect(mockGetUserById.mock.calls[0][1]).toEqual(expect.objectContaining({ skip: true }));
  });

  it('falls back to the by-id user lookup when the design has no embedded user', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByText('Bob Jones')).toBeInTheDocument();
    expect(mockGetUserById.mock.calls[0][0]).toBe('u1');
    expect(mockGetUserById.mock.calls[0][1]).toEqual(expect.objectContaining({ skip: false }));
  });

  it('links the owner avatar to the Meshery Cloud profile on a remote provider', () => {
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    const avatarLink = screen.getByTestId('avatar').closest('a');
    expect(avatarLink).toHaveAttribute('href', 'https://cloud.meshery.io/user/user-1');
  });

  it('does not link the owner avatar to Meshery Cloud on the built-in local provider', () => {
    // The local provider's user is a synthetic, local-only identity, so the
    // cloud profile URL would 404.
    mockGetProviderCapabilities.mockReturnValue({ data: { providerType: 'local' } });

    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    expect(screen.getByText('Bob Jones')).toBeInTheDocument();
    expect(screen.getByTestId('avatar').closest('a')).toBeNull();
    expect(document.querySelector('a[href*="cloud.meshery.io/user"]')).toBeNull();
  });

  it('shows a bare "Owner" label, never "undefined undefined", when the owner cannot be resolved', () => {
    mockGetUserById.mockReturnValue({ data: undefined });

    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID=""
        selectedResource={{ ...baseSelectedResource, userId: undefined, user: undefined }}
        patternFetcher={vi.fn()}
      />,
    );

    const tooltips = Array.from(document.querySelectorAll('[data-tooltip]')).map((el) =>
      el.getAttribute('data-tooltip'),
    );
    expect(tooltips).toContain('Owner');
    expect(tooltips.some((t) => t?.includes('undefined'))).toBe(false);
    expect(screen.queryByText(/undefined/)).not.toBeInTheDocument();
  });

  it.each(['available', 'pending', 'unavailable', 'empty'])(
    'keeps catalog metadata on a visibility-only save when the registry is %s',
    async (registry) => {
      const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
      if (registry === 'pending') mockGetMeshModels.mockReturnValueOnce(new Promise(() => {}));
      if (registry === 'unavailable') {
        mockGetMeshModels.mockRejectedValueOnce('<html>502 Bad Gateway</html>');
      }
      if (registry === 'empty') {
        mockGetMeshModels.mockResolvedValueOnce({ models: [] });
      }

      const user = userEvent.setup();
      const handleInfoModalClose = vi.fn();
      const patternFetcher = vi.fn();

      try {
        render(
          <InfoModal
            infoModalOpen={true}
            handleInfoModalClose={handleInfoModalClose}
            resourceOwnerID="u1"
            selectedResource={baseSelectedResource}
            patternFetcher={patternFetcher}
          />,
        );

        await user.click(screen.getByTestId('visibility-menu'));
        await user.click(screen.getByTestId('save-btn'));

        await waitFor(() => {
          expect(notify).toHaveBeenCalledWith({
            message: 'My Design data saved',
            event_type: 'success',
          });
        });
        expect(updatePatternMock).toHaveBeenCalledTimes(1);
        const updateBody = updatePatternMock.mock.calls[0]![0].updateBody;
        expect(JSON.parse(updateBody)).toMatchObject({
          catalogData: baseSelectedResource.catalogData,
          expectedUpdatedAt: baseSelectedResource.updatedAt,
          visibility: 'private',
        });
        expect(patternFetcher).toHaveBeenCalledTimes(1);
        expect(handleInfoModalClose).toHaveBeenCalledTimes(1);
        if (registry === 'unavailable') {
          expect(consoleErrorSpy).toHaveBeenCalledWith(
            'Error while loading compatibility options',
            'Model registry request failed',
          );
          expect(JSON.stringify(consoleErrorSpy.mock.calls)).not.toContain('<html>');
        }
      } finally {
        consoleErrorSpy.mockRestore();
      }
    },
  );

  it.each(['unavailable', 'empty'])(
    'publishes saved compatibility when the registry is %s',
    async (registry) => {
      const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
      if (registry === 'unavailable') {
        mockGetMeshModels.mockRejectedValueOnce(new Error('Model registry unavailable'));
      }
      if (registry === 'empty') {
        mockGetMeshModels.mockResolvedValueOnce({ models: [] });
      }
      const user = userEvent.setup();
      const handleInfoModalClose = vi.fn();

      try {
        render(
          <InfoModal
            infoModalOpen={true}
            handleInfoModalClose={handleInfoModalClose}
            resourceOwnerID="u1"
            selectedResource={baseSelectedResource}
            patternFetcher={vi.fn()}
          />,
        );

        await user.click(screen.getByTestId('publish-btn'));

        await waitFor(() => {
          expect(notify).toHaveBeenCalledWith({
            message: 'My Design Design Published',
            event_type: 'success',
          });
        });
        expect(publishMock).toHaveBeenCalledTimes(1);
        const publishBody = publishMock.mock.calls[0]![0].publishBody;
        expect(JSON.parse(publishBody)).toMatchObject({
          id: baseSelectedResource.id,
          catalogData: baseSelectedResource.catalogData,
        });
        await waitFor(() => expect(handleInfoModalClose).toHaveBeenCalledTimes(1));
      } finally {
        consoleErrorSpy.mockRestore();
      }
    },
  );

  it.each([
    { action: 'Save', editTechnology: false },
    { action: 'Publish to Catalog', editTechnology: false },
    { action: 'Save', editTechnology: true },
    { action: 'Publish to Catalog', editTechnology: true },
  ])(
    'submits Technology on $action after registry load (selection edited: $editTechnology)',
    async ({ action, editTechnology }) => {
      const models = [
        { name: 'kubernetes', displayName: 'Kubernetes' },
        { name: 'crossplane', displayName: 'Crossplane' },
        { name: 'crossplane-types', displayName: 'Crossplane' },
      ];
      let resolveRegistry!: (response: { models: typeof models }) => void;
      mockGetMeshModels.mockReturnValueOnce(
        new Promise((resolve) => {
          resolveRegistry = resolve;
        }),
      );
      render(
        <InfoModal
          infoModalOpen={true}
          handleInfoModalClose={vi.fn()}
          resourceOwnerID="u1"
          selectedResource={{
            ...baseSelectedResource,
            catalogData: {
              ...baseSelectedResource.catalogData,
              compatibility: ['crossplane-types', 'unlisted-model'],
            },
          }}
          patternFetcher={vi.fn()}
        />,
      );

      fireEvent.change(screen.getByRole('textbox', { name: 'Catalog description' }), {
        target: { value: 'Edited before the registry responded' },
      });
      const retry = action === 'Save' && !editTechnology;
      if (retry) {
        const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
        updatePatternMock.mockReturnValueOnce(createRtkMutationResult({ error: 'Save failed' }));
        fireEvent.click(screen.getByTestId('visibility-menu'));
        try {
          await act(async () => {
            fireEvent.click(screen.getByTestId('save-btn'));
          });
          expect(JSON.parse(updatePatternMock.mock.calls[0]![0].updateBody)).toMatchObject({
            catalogData: {
              patternInfo: 'Edited before the registry responded',
              compatibility: ['crossplane-types', 'unlisted-model'],
            },
          });
          expect(notify).toHaveBeenCalledWith({
            message: 'Error while saving My Design data: Save failed',
            event_type: 'error',
          });
        } finally {
          consoleErrorSpy.mockRestore();
        }
      }
      await act(async () => {
        resolveRegistry({ models });
      });

      expect(screen.getAllByRole('option').map((option) => option.textContent)).toEqual([
        'Crossplane',
        'Kubernetes',
      ]);
      const technology = screen.getByRole('listbox', { name: 'Technology' });
      expect(technology).toHaveValue(['Crossplane']);
      if (editTechnology) {
        await userEvent.selectOptions(technology, 'Kubernetes');
      }
      const actionButton = screen.getByRole('button', { name: action, exact: true });
      await waitFor(() => expect(actionButton).toBeEnabled(), { timeout: 1000 });
      await act(async () => {
        fireEvent.click(actionButton);
      });

      const requestBody =
        action === 'Save'
          ? updatePatternMock.mock.calls[retry ? 1 : 0]?.[0].updateBody
          : publishMock.mock.calls[0]?.[0].publishBody;
      expect(JSON.parse(requestBody!)).toMatchObject({
        catalogData: {
          patternInfo: 'Edited before the registry responded',
          compatibility: editTechnology
            ? ['crossplane-types', 'unlisted-model', 'kubernetes']
            : ['crossplane-types', 'unlisted-model'],
        },
      });
    },
  );

  it.each([
    { label: 'Catalog description', field: 'patternInfo' },
    { label: 'Catalog caveats', field: 'patternCaveats' },
  ])('enables Save and retains a $label-only edit on failure', async ({ label, field }) => {
    const handleInfoModalClose = vi.fn();
    const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
    updatePatternMock.mockReturnValueOnce(
      createRtkMutationResult({ error: { status: 'FETCH_ERROR', error: 'Failed to fetch' } }),
    );

    try {
      render(
        <InfoModal
          infoModalOpen={true}
          handleInfoModalClose={handleInfoModalClose}
          resourceOwnerID="u1"
          selectedResource={baseSelectedResource}
          patternFetcher={vi.fn()}
        />,
      );

      const save = screen.getByTestId('save-btn');
      await waitFor(() => expect(save).toBeDisabled());
      const input = screen.getByRole('textbox', { name: label });
      fireEvent.change(input, { target: { value: 'Revised catalog text' } });
      await waitFor(() => expect(save).toBeEnabled());
      await act(async () => {
        fireEvent.click(save);
      });

      expect(JSON.parse(updatePatternMock.mock.calls[0]![0].updateBody)).toMatchObject({
        catalogData: { ...baseSelectedResource.catalogData, [field]: 'Revised catalog text' },
        visibility: baseSelectedResource.visibility,
      });
      expect(notify).toHaveBeenCalledWith({
        message: 'Error while saving My Design data: Failed to fetch',
        event_type: 'error',
      });
      expect(handleInfoModalClose).not.toHaveBeenCalled();
      expect(input).toHaveValue('Revised catalog text');

      await act(async () => {
        fireEvent.click(save);
      });
      expect(updatePatternMock.mock.calls[1]?.[0]).toEqual(updatePatternMock.mock.calls[0]?.[0]);
      expect(handleInfoModalClose).toHaveBeenCalledTimes(1);
    } finally {
      consoleErrorSpy.mockRestore();
    }
  });

  it.each([
    {
      failure: 'an invalid design version',
      error: {
        status: 400,
        data: {
          error: 'Invalid design version',
          code: 'meshery-server-1496',
          suggestedRemediation: [
            "Set the design file's version to a semver string such as 0.0.1 and save again",
          ],
        },
      },
      detail:
        "**Invalid design version**\n\n*Try:*\n- Set the design file's version to a semver string such as 0.0.1 and save again\n\n`meshery-server-1496`",
    },
    {
      failure: 'a plain JSON API error',
      error: { status: 400, data: { error: 'Invalid design metadata' } },
      detail: '**Invalid design metadata**',
    },
    {
      failure: 'a network error',
      error: { status: 'FETCH_ERROR', error: 'TypeError: Failed to fetch' },
      detail: 'TypeError: Failed to fetch',
    },
    {
      failure: 'a non-JSON gateway response',
      error: {
        status: 'PARSING_ERROR',
        originalStatus: 502,
        data: '<html>Bad Gateway</html>',
        error: 'SyntaxError: Unexpected token \'<\', "<html>Bad "... is not valid JSON',
      },
      detail: 'Invalid server response (HTTP 502)',
    },
  ] satisfies { failure: string; error: FetchBaseQueryError; detail: string }[])(
    'reports $failure and retains pending edits for retry',
    async ({ error, detail }) => {
      const handleInfoModalClose = vi.fn();
      const patternFetcher = vi.fn();
      const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});
      const transform = withMeshkitErrorTransform(() => ({ error }));
      const result = await transform(undefined, {} as BaseQueryApi, undefined);
      updatePatternMock.mockReturnValueOnce(createRtkMutationResult(result));

      try {
        render(
          <InfoModal
            infoModalOpen={true}
            handleInfoModalClose={handleInfoModalClose}
            resourceOwnerID="u1"
            selectedResource={baseSelectedResource}
            patternFetcher={patternFetcher}
          />,
        );

        const description = await screen.findByRole('textbox', { name: 'Catalog description' });
        vi.useFakeTimers();
        fireEvent.click(screen.getByTestId('visibility-menu'));
        fireEvent.change(description, { target: { value: 'Edited catalog description' } });
        const save = screen.getByTestId('save-btn');
        await act(async () => {
          fireEvent.click(save);
        });

        expect(notify).toHaveBeenCalledExactlyOnceWith({
          message: `Error while saving My Design data: ${detail}`,
          event_type: 'error',
        });
        if (error.status === 'PARSING_ERROR') {
          expect(consoleErrorSpy).toHaveBeenCalledWith('Error while saving pattern data', detail);
          expect(JSON.stringify(consoleErrorSpy.mock.calls)).not.toContain('<html>');
        }
        expect(patternFetcher).not.toHaveBeenCalled();
        expect(handleInfoModalClose).not.toHaveBeenCalled();
        expect(description).toHaveValue('Edited catalog description');
        expect(screen.getByTestId('visibility-menu')).toHaveAttribute('data-value', 'private');
        expect(save).toBeEnabled();

        await act(async () => {
          fireEvent.click(save);
        });

        expect(updatePatternMock).toHaveBeenCalledTimes(2);
        for (const [{ updateBody }] of updatePatternMock.mock.calls) {
          expect(JSON.parse(updateBody)).toMatchObject({
            catalogData: {
              ...baseSelectedResource.catalogData,
              patternInfo: 'Edited catalog description',
            },
            visibility: 'private',
          });
        }
        expect(handleInfoModalClose).toHaveBeenCalledTimes(1);
        expect(patternFetcher).toHaveBeenCalledTimes(1);
      } finally {
        vi.useRealTimers();
        consoleErrorSpy.mockRestore();
      }
    },
  );

  it('publishes saved compatibility when a partial registry omits the saved model and blocks when cleared', async () => {
    const user = userEvent.setup();
    const handleInfoModalClose = vi.fn();
    mockGetMeshModels.mockResolvedValueOnce({
      models: [{ name: 'kubernetes', displayName: 'Kubernetes' }],
    });

    const { unmount } = render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={handleInfoModalClose}
        resourceOwnerID="u1"
        selectedResource={{
          ...baseSelectedResource,
          catalogData: {
            ...baseSelectedResource.catalogData,
            compatibility: ['unlisted-model'],
          },
        }}
        patternFetcher={vi.fn()}
      />,
    );

    await waitFor(() =>
      expect(screen.getAllByRole('option').map((option) => option.textContent)).toEqual([
        'Kubernetes',
      ]),
    );
    await user.click(screen.getByTestId('publish-btn'));
    await waitFor(() => expect(publishMock).toHaveBeenCalledTimes(1));
    expect(JSON.parse(publishMock.mock.calls[0]![0].publishBody)).toMatchObject({
      catalogData: { compatibility: ['unlisted-model'], type: 'deployment' },
    });
    await waitFor(() => expect(handleInfoModalClose).toHaveBeenCalledTimes(1));
    unmount();

    publishMock.mockClear();
    mockGetMeshModels.mockResolvedValueOnce({
      models: [{ name: 'kubernetes', displayName: 'Kubernetes' }],
    });
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );
    const techList = await screen.findByRole('listbox', { name: 'Technology' });
    await waitFor(() => expect(techList).toHaveValue(['Kubernetes']));
    await user.deselectOptions(techList, 'Kubernetes');
    await user.click(screen.getByTestId('publish-btn'));
    expect(publishMock).not.toHaveBeenCalled();
  });

  it.each(['Save', 'Publish to Catalog'])(
    'preserves unlabeled saved compatibility after editing visible Technology on %s with a partial registry',
    async (action) => {
      const user = userEvent.setup();
      mockGetMeshModels.mockResolvedValueOnce({
        models: [{ name: 'kubernetes', displayName: 'Kubernetes' }],
      });
      render(
        <InfoModal
          infoModalOpen={true}
          handleInfoModalClose={vi.fn()}
          resourceOwnerID="u1"
          selectedResource={{
            ...baseSelectedResource,
            catalogData: { ...baseSelectedResource.catalogData, compatibility: ['unlisted-model'] },
          }}
          patternFetcher={vi.fn()}
        />,
      );
      const technology = await screen.findByRole('listbox', { name: 'Technology' });
      await screen.findByRole('option', { name: 'Kubernetes' });
      await user.selectOptions(technology, 'Kubernetes');
      if (action === 'Save') {
        await user.click(screen.getByTestId('visibility-menu'));
        await user.click(screen.getByRole('button', { name: action }));
        await waitFor(() => expect(updatePatternMock).toHaveBeenCalledTimes(1));
        expect(
          JSON.parse(updatePatternMock.mock.calls[0]![0].updateBody).catalogData.compatibility,
        ).toEqual(['unlisted-model', 'kubernetes']);
      } else {
        await user.click(screen.getByRole('button', { name: action }));
        await waitFor(() => expect(publishMock).toHaveBeenCalledTimes(1));
        expect(
          JSON.parse(publishMock.mock.calls[0]![0].publishBody).catalogData.compatibility,
        ).toEqual(['unlisted-model', 'kubernetes']);
      }
    },
  );

  it.each(['Save', 'Publish to Catalog'])(
    'keeps unlabeled saved compatibility when visible Technology is selected then cleared on %s',
    async (action) => {
      const user = userEvent.setup();
      mockGetMeshModels.mockResolvedValueOnce({
        models: [{ name: 'kubernetes', displayName: 'Kubernetes' }],
      });
      render(
        <InfoModal
          infoModalOpen={true}
          handleInfoModalClose={vi.fn()}
          resourceOwnerID="u1"
          selectedResource={{
            ...baseSelectedResource,
            catalogData: { ...baseSelectedResource.catalogData, compatibility: ['unlisted-model'] },
          }}
          patternFetcher={vi.fn()}
        />,
      );
      const technology = await screen.findByRole('listbox', { name: 'Technology' });
      await screen.findByRole('option', { name: 'Kubernetes' });
      await user.selectOptions(technology, 'Kubernetes');
      await user.deselectOptions(technology, 'Kubernetes');
      if (action === 'Save') {
        await user.click(screen.getByTestId('visibility-menu'));
        await user.click(screen.getByRole('button', { name: action }));
        await waitFor(() => expect(updatePatternMock).toHaveBeenCalledTimes(1));
        expect(
          JSON.parse(updatePatternMock.mock.calls[0]![0].updateBody).catalogData.compatibility,
        ).toEqual(['unlisted-model']);
      } else {
        await user.click(screen.getByRole('button', { name: action }));
        await waitFor(() => expect(publishMock).toHaveBeenCalledTimes(1));
        expect(
          JSON.parse(publishMock.mock.calls[0]![0].publishBody).catalogData.compatibility,
        ).toEqual(['unlisted-model']);
      }
    },
  );

  it('sends empty compatibility on Save when a visible saved Technology is cleared', async () => {
    const user = userEvent.setup();
    mockGetMeshModels.mockResolvedValueOnce({
      models: [{ name: 'kubernetes', displayName: 'Kubernetes' }],
    });
    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );
    const technology = await screen.findByRole('listbox', { name: 'Technology' });
    await waitFor(() => expect(technology).toHaveValue(['Kubernetes']));
    await user.deselectOptions(technology, 'Kubernetes');
    await user.click(screen.getByTestId('visibility-menu'));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(updatePatternMock).toHaveBeenCalledTimes(1));
    expect(
      JSON.parse(updatePatternMock.mock.calls[0]![0].updateBody).catalogData.compatibility,
    ).toEqual([]);
  });

  it('stops polling for formRef mount after bounded retries', async () => {
    mockFormRefMounted = false;
    mockGetMeshModels.mockResolvedValueOnce({
      models: [{ name: 'kubernetes', displayName: 'Kubernetes' }],
    });
    vi.useFakeTimers();
    const setIntervalSpy = vi.spyOn(globalThis, 'setInterval');
    const clearIntervalSpy = vi.spyOn(globalThis, 'clearInterval');
    try {
      render(
        <InfoModal
          infoModalOpen={true}
          handleInfoModalClose={vi.fn()}
          resourceOwnerID="u1"
          selectedResource={baseSelectedResource}
          patternFetcher={vi.fn()}
        />,
      );
      await act(async () => {
        await Promise.resolve();
      });
      const pollCallIndex = setIntervalSpy.mock.calls.findIndex(([, delay]) => delay === 50);
      expect(pollCallIndex).toBeGreaterThanOrEqual(0);
      const pollTimerId = setIntervalSpy.mock.results[pollCallIndex]?.value;
      expect(clearIntervalSpy).not.toHaveBeenCalledWith(pollTimerId);
      await act(async () => {
        vi.advanceTimersByTime(50 * 20);
      });
      expect(clearIntervalSpy).toHaveBeenCalledWith(pollTimerId);
    } finally {
      setIntervalSpy.mockRestore();
      clearIntervalSpy.mockRestore();
      mockFormRefMounted = true;
      vi.useRealTimers();
    }
  });

  it.each(['Traffic-management', 'traffic-management'])(
    'maps saved catalog type %s to its schema enum value for Publish',
    async (savedType) => {
      const user = userEvent.setup();
      render(
        <InfoModal
          infoModalOpen={true}
          handleInfoModalClose={vi.fn()}
          resourceOwnerID="u1"
          selectedResource={{
            ...baseSelectedResource,
            catalogData: {
              ...baseSelectedResource.catalogData,
              type: savedType,
            },
          }}
          patternFetcher={vi.fn()}
        />,
      );
      await waitFor(() =>
        expect(screen.getAllByRole('option').map((option) => option.textContent)).toEqual([
          'Kubernetes',
        ]),
      );
      await user.click(screen.getByTestId('publish-btn'));
      await waitFor(() => expect(publishMock).toHaveBeenCalledTimes(1));
      expect(JSON.parse(publishMock.mock.calls[0]![0].publishBody)).toMatchObject({
        catalogData: { type: 'traffic-management' },
      });
    },
  );

  it('keeps the modal open with edits intact when publish fails', async () => {
    const user = userEvent.setup();
    const handleInfoModalClose = vi.fn();
    publishMock
      .mockReturnValueOnce(createRtkMutationResult({ error: { status: 500, data: 'boom' } }))
      .mockReturnValueOnce(createRtkMutationResult({ data: {} }));

    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={handleInfoModalClose}
        resourceOwnerID="u1"
        selectedResource={baseSelectedResource}
        patternFetcher={vi.fn()}
      />,
    );

    const description = await screen.findByRole('textbox', { name: 'Catalog description' });
    await user.clear(description);
    await user.type(description, 'Keep this publish edit');
    await user.click(screen.getByTestId('publish-btn'));

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message: 'Error while publishing My Design Design',
        event_type: 'error',
      }),
    );
    expect(handleInfoModalClose).not.toHaveBeenCalled();
    expect(description).toHaveValue('Keep this publish edit');

    await user.click(screen.getByTestId('publish-btn'));
    await waitFor(() => expect(publishMock).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(handleInfoModalClose).toHaveBeenCalledTimes(1));
  });

  it.each(
    [
      { label: 'malformed flow collection', patternFile: 'a: [' },
      { label: 'bad indentation', patternFile: 'a: 1\n  b: 2' },
      { label: 'empty string', patternFile: '' },
      { label: 'whitespace only', patternFile: '   ' },
      { label: 'comment only', patternFile: '# only a comment' },
      { label: 'null scalar', patternFile: 'null' },
      { label: 'numeric scalar', patternFile: '123' },
      { label: 'boolean scalar', patternFile: 'true' },
      { label: 'false boolean scalar', patternFile: 'false' },
      { label: 'string scalar', patternFile: 'hello' },
      { label: 'YAML sequence', patternFile: '- a\n- b' },
      { label: 'timestamp scalar', patternFile: '2024-01-01' },
      { label: 'binary scalar', patternFile: '!!binary R0lGODlhAQABAAAAACw=' },
      { label: 'empty object', patternFile: '{}' },
      { label: 'recursive alias', patternFile: 'root: &self { child: *self }' },
      { label: 'null value', patternFile: null },
      { label: 'undefined value', patternFile: undefined },
    ].flatMap((testCase) =>
      ['Save', 'Publish to Catalog'].map((action) => ({ ...testCase, action })),
    ),
  )(
    'reports an error and keeps Save and Publish enabled for $action when patternFile is $label',
    async ({ patternFile, action }) => {
      const user = userEvent.setup();
      const handleInfoModalClose = vi.fn();
      const patternFetcher = vi.fn();
      const consoleErrorSpy = vi.spyOn(console, 'error').mockImplementation(() => {});

      try {
        render(
          <InfoModal
            infoModalOpen={true}
            handleInfoModalClose={handleInfoModalClose}
            resourceOwnerID="u1"
            selectedResource={{ ...baseSelectedResource, patternFile }}
            patternFetcher={patternFetcher}
          />,
        );

        await screen.findByRole('option', { name: 'Kubernetes' });
        await user.click(screen.getByTestId('visibility-menu'));

        const saveBtn = screen.getByTestId('save-btn');
        const publishBtn = screen.getByTestId('publish-btn');
        expect(saveBtn).toBeEnabled();
        expect(publishBtn).toBeEnabled();

        if (action === 'Save') {
          await user.click(saveBtn);
        } else {
          await user.click(publishBtn);
        }

        expect(updatePatternMock).not.toHaveBeenCalled();
        expect(publishMock).not.toHaveBeenCalled();
        expect(patternFetcher).not.toHaveBeenCalled();
        expect(handleInfoModalClose).not.toHaveBeenCalled();
        expect(notify).toHaveBeenCalledWith({
          message: expect.stringContaining(
            action === 'Save'
              ? 'Error while saving My Design data:'
              : 'Error while publishing My Design data:',
          ),
          event_type: 'error',
        });
        expect(screen.queryByTestId('progress')).not.toBeInTheDocument();
        expect(saveBtn).toHaveTextContent('Save');
        expect(saveBtn).toBeEnabled();
        expect(publishBtn).toBeEnabled();
      } finally {
        consoleErrorSpy.mockRestore();
      }
    },
  );

  it.each([
    { label: 'missing', currentUser: { id: 'u1' } },
    { label: 'null', currentUser: { id: 'u1', roleNames: null } },
    { label: 'string', currentUser: { id: 'u1', roleNames: 'admin' } },
  ])('treats $label roleNames as non-admin when publishing', async ({ currentUser }) => {
    const user = userEvent.setup();
    mockState = { ui: { user: currentUser } };
    publishMock.mockReturnValueOnce(createRtkMutationResult({ data: {} }));

    render(
      <InfoModal
        infoModalOpen={true}
        handleInfoModalClose={vi.fn()}
        resourceOwnerID="u1"
        selectedResource={{ ...baseSelectedResource, userId: 'u1' }}
        patternFetcher={vi.fn()}
      />,
    );

    await user.click(await screen.findByTestId('publish-btn'));

    await waitFor(() =>
      expect(notify).toHaveBeenCalledWith({
        message:
          'Design queued for publishing into Meshery Catalog. Maintainers notified for review',
        event_type: 'success',
      }),
    );
    expect(notify).toHaveBeenCalledTimes(1);
  });
});
