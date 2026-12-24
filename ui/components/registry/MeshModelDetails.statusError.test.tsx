import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// A failed status update used to vanish: the mutation resolves with an
// `error` result instead of throwing, and the status selector never looked at it.

const { notify, updateEntityStatus, formatApiError } = vi.hoisted(() => ({
  notify: vi.fn(),
  updateEntityStatus: vi.fn(),
  formatApiError: vi.fn(),
}));

vi.mock('@/utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('lib/event-types', () => ({ EVENT_TYPES: { ERROR: 'error' } }));
vi.mock('@/utils/helpers/meshkitError', () => ({ formatApiError }));

vi.mock('@/assets/styles/general/tool.styles', () => ({
  DetailsContainer: ({ children }: any) => <div>{children}</div>,
  Segment: ({ children }: any) => <div>{children}</div>,
  FullWidth: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('../../constants/navigator', () => ({
  MODELS: 'Models',
  COMPONENTS: 'Components',
  RELATIONSHIPS: 'Relationships',
  REGISTRANTS: 'Registrants',
}));
vi.mock('@/components/data-formatter', () => ({
  FormatStructuredData: () => <div />,
  reorderObjectProperties: (o: any) => o,
}));
vi.mock('@sistent/sistent', () => ({
  FormControl: ({ children }: any) => <div>{children}</div>,
  Select: ({ children, onChange, value }: any) => (
    <select aria-label="Model status" value={value} onChange={onChange}>
      {children}
    </select>
  ),
  MenuItem: ({ children, value }: any) => <option value={value}>{children}</option>,
  CircularProgress: () => <div />,
  useTheme: () => ({ palette: { text: { default: 'black' } } }),
  Button: ({ children }: any) => <button>{children}</button>,
  DownloadIcon: () => <svg />,
  ExpandMoreIcon: () => <svg />,
  Accordion: ({ children }: any) => <div>{children}</div>,
  AccordionSummary: ({ children }: any) => <div>{children}</div>,
  AccordionDetails: ({ children }: any) => <div>{children}</div>,
  styled: (Component: any) => () => {
    const StyledComponent = ({ children, ...props }: any) =>
      React.createElement(Component, props, children);
    return StyledComponent;
  },
}));
vi.mock('@/utils/Enum', () => ({
  REGISTRY_ITEM_STATES: { IGNORED: 'ignored', ENABLED: 'enabled' },
}));
vi.mock('@/utils/fallback', () => ({ normalizeStaticImagePath: (p: string) => p }));
vi.mock('@/theme', () => ({ useTheme: () => ({ palette: { text: { default: 'black' } } }) }));
vi.mock('@/rtk-query/meshModel', () => ({
  useUpdateEntityStatusMutation: () => [updateEntityStatus, { isLoading: false }],
  useGetComponentsByModelAndKindQuery: () => ({ data: { components: [] }, isSuccess: true }),
  useGetMeshModelsQuery: () => ({
    data: { models: [{ id: 'm1', status: 'enabled' }] },
    isSuccess: true,
  }),
}));
vi.mock('./MeshModel.style', () => ({
  JustifyAndAlignCenter: ({ children }: any) => <div>{children}</div>,
  StyledKeyValueFormattedValue: ({ children }: any) => <div>{children}</div>,
  StyledKeyValuePropertyDiv: ({ children }: any) => <div>{children}</div>,
  StyledKeyValueProperty: ({ children }: any) => <div>{children}</div>,
}));
vi.mock('./helper', () => ({ reactJsonTheme: () => ({}) }));
vi.mock('css/icons.styles', () => ({ iconSmall: {} }));
vi.mock('next/dynamic', () => ({ default: () => () => <div /> }));

import MeshModelDetails from './MeshModelDetails';

const modelData = {
  id: 'm1',
  displayName: 'Kubernetes',
  model: { version: 'v1.0.0', name: 'kubernetes' },
  components_count: 1,
  relationships_count: 1,
};

const changeStatus = () => {
  render(<MeshModelDetails view="Models" showDetailsData={{ type: 'Models', data: modelData }} />);
  fireEvent.change(screen.getByLabelText('Model status'), { target: { value: 'ignored' } });
};

describe('model status selector', () => {
  beforeEach(() => {
    notify.mockReset();
    updateEntityStatus.mockReset();
  });

  it('reports a failed status update to the user', async () => {
    updateEntityStatus.mockResolvedValue({ error: { status: 500, data: 'boom' } });
    formatApiError.mockReturnValue({ message: 'Error: boom' });
    changeStatus();
    await waitFor(() => expect(notify).toHaveBeenCalledTimes(1));
    expect(notify).toHaveBeenCalledWith({
      event_type: 'error',
      message: 'Error: boom',
    });
  });

  it('stays quiet when the status update succeeds', async () => {
    updateEntityStatus.mockResolvedValue({ data: {} });
    changeStatus();
    await waitFor(() => expect(updateEntityStatus).toHaveBeenCalledTimes(1));
    expect(notify).not.toHaveBeenCalled();
  });
});
