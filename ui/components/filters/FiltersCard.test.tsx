import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';

const can = vi.fn(() => true);
const getUserByIdQuery = vi.fn();
const getProviderCapabilitiesQuery = vi.fn();

vi.mock('@/utils/can', () => ({
  default: (...args: unknown[]) => can(...args),
}));

vi.mock('@/rtk-query/user', () => ({
  useGetUserByIdQuery: (...args: unknown[]) => getUserByIdQuery(...args),
  useGetProviderCapabilitiesQuery: () => getProviderCapabilitiesQuery(),
}));

vi.mock('../../utils/Enum', () => ({
  VISIBILITY: { PUBLISHED: 'published', PUBLIC: 'public', PRIVATE: 'private' },
}));

vi.mock('../../constants/endpoints', () => ({
  MESHERY_CLOUD_PROD: 'https://meshery.io',
}));

vi.mock('../shared/Modal/Information/InfoModal', () => ({
  VIEW_VISIBILITY: { PUBLIC: 'public', PRIVATE: 'private', PUBLISHED: 'published' },
}));

vi.mock('css/icons.styles', () => ({ iconMedium: {} }));

vi.mock('@sistent/sistent', () => {
  const styled = (_Component: any) => (_factory?: any) => {
    const Styled = ({ children }: any) => <div>{children}</div>;
    Styled.displayName = 'StyledMock';
    return Styled;
  };
  return {
    Divider: () => <hr />,
    Grid2: ({ children }: any) => <div>{children}</div>,
    IconButton: ({ children, onClick, disabled, permissionKey, ...props }: any) => {
      const isDisabled =
        disabled || (permissionKey && !can(permissionKey.id, permissionKey.function));
      return (
        <button onClick={onClick} disabled={isDisabled} {...props}>
          {children}
        </button>
      );
    },
    Typography: ({ children }: any) => <span>{children}</span>,
    Tooltip: ({ children, title }: any) => <div data-tip={title}>{children}</div>,
    Link: ({ children }: any) => <a>{children}</a>,
    Avatar: ({ src }: any) => <div data-testid="avatar" data-src={src} />,
    useTheme: () => ({
      palette: {
        icon: { default: 'icon-default' },
        background: { constant: { white: 'white' } },
      },
    }),
    VisibilityChipMenu: ({ value }: any) => <div data-testid="visibility-chip">{value}</div>,
    InfoOutlinedIcon: () => <svg data-testid="info-outlined-icon" />,
    FullScreenIcon: () => <svg data-testid="fullscreen-icon" />,
    FullScreenExitIcon: () => <svg data-testid="fullscreen-exit-icon" />,
    styled,
  };
});

vi.mock('@/assets/icons', () => ({
  Delete: () => <svg data-testid="delete-icon" />,
  Save: () => <svg data-testid="save-icon" />,
  Public: () => <svg data-testid="public-icon" />,
  GetApp: () => <svg data-testid="get-app-icon" />,
  Lock: () => <svg data-testid="lock-icon" />,
}));

vi.mock('react-moment', () => ({
  default: ({ children }: any) => <span data-testid="moment">{String(children)}</span>,
}));

vi.mock('../general/FlipCard', () => ({
  default: ({ children }: any) => (
    <div data-testid="flip-card">
      {/* React's children for the FlipCard are an array of two parts (front, back); render both */}
      {Array.isArray(children)
        ? children.map((c: any, i: number) => <div key={i}>{c}</div>)
        : children}
    </div>
  ),
}));

vi.mock('../general/CodeMirror', () => ({
  UnControlled: ({ value }: any) => <pre data-testid="codemirror">{value}</pre>,
}));

vi.mock('../designs/patterns/Cards.styles', () => ({
  BottomContainer: ({ children }: any) => <div>{children}</div>,
  CardBackGrid: ({ children }: any) => <div>{children}</div>,
  CatalogCardButtons: ({ children }: any) => <div>{children}</div>,
  UpdateDeleteButtons: ({ children }: any) => <div>{children}</div>,
  YamlDialogTitleGrid: ({ children }: any) => <div>{children}</div>,
  GridBtnText: ({ children }: any) => <span>{children}</span>,
  GridCloneBtnText: ({ children }: any) => <span>{children}</span>,
  CardHeaderRight: ({ children }: any) => <div>{children}</div>,
  StyledCodeMirrorWrapper: ({ children }: any) => <div>{children}</div>,
}));

vi.mock('../general/YamlDialog', () => ({
  default: ({ name }: any) => <div data-testid="yaml-dialog">{name}</div>,
}));

vi.mock('../../public/static/img/CloneIcon', () => ({
  default: () => <svg data-testid="clone-icon" />,
}));

vi.mock('../../utils/TooltipButton', () => ({
  default: ({ children, onClick, title, disabled, permissionKey }: any) => {
    const isDisabled =
      disabled || (permissionKey && !can(permissionKey.id, permissionKey.function));
    return (
      <button onClick={onClick} disabled={isDisabled} title={title} data-testid={`btn-${title}`}>
        {children}
      </button>
    );
  },
}));

import FiltersCard from './FiltersCard';

describe('FiltersCard', () => {
  beforeEach(() => {
    can.mockReset();
    can.mockReturnValue(true);
    getUserByIdQuery.mockReset();
    getUserByIdQuery.mockReturnValue({ data: { avatarUrl: 'https://a.io/u.png' } });
    getProviderCapabilitiesQuery.mockReset();
    getProviderCapabilitiesQuery.mockReturnValue({ data: { providerType: 'remote' } });
  });

  const baseProps = {
    name: 'my filter',
    updatedAt: '2026-01-01T00:00:00Z',
    createdAt: '2025-12-01T00:00:00Z',
    filterResource: 'foo: bar',
    handleClone: vi.fn(),
    handleDownload: vi.fn(),
    deleteHandler: vi.fn(),
    setYaml: vi.fn(),
    visibility: 'public',
    handlePublishModal: vi.fn(),
    handleUnpublishModal: vi.fn(),
    updateHandler: vi.fn(),
    canPublishFilter: true,
    handleInfoModal: vi.fn(),
    ownerId: 'u-1',
  };

  it('renders the filter name and "Modified On" timestamp', () => {
    render(<FiltersCard {...baseProps} />);
    // Name renders on both front and back of the flip card
    expect(screen.getAllByText('my filter').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(/Modified On:/)).toBeInTheDocument();
  });

  it('shows Publish button for non-published visibility when canPublishFilter is true', () => {
    const { rerender } = render(<FiltersCard {...baseProps} visibility="public" />);
    expect(screen.getByTestId('btn-Publish')).toBeInTheDocument();
    expect(screen.queryByTestId('btn-Unpublish')).not.toBeInTheDocument();

    rerender(<FiltersCard {...baseProps} visibility="private" />);
    expect(screen.getByTestId('btn-Publish')).toBeInTheDocument();
    expect(screen.queryByTestId('btn-Unpublish')).not.toBeInTheDocument();
  });

  it('shows Unpublish button for published visibility when canPublishFilter is true', () => {
    render(<FiltersCard {...baseProps} visibility="published" />);
    expect(screen.getByTestId('btn-Unpublish')).toBeInTheDocument();
    expect(screen.queryByTestId('btn-Publish')).not.toBeInTheDocument();
  });

  it('does not render Publish or Unpublish buttons when canPublishFilter is false and preserves Download', async () => {
    const user = userEvent.setup();
    const handleDownload = vi.fn();
    getProviderCapabilitiesQuery.mockReturnValue({ data: { providerType: 'local' } });

    const { rerender } = render(
      <FiltersCard
        {...baseProps}
        canPublishFilter={false}
        visibility="private"
        handleDownload={handleDownload}
      />,
    );
    expect(screen.queryByTestId('btn-Publish')).not.toBeInTheDocument();
    expect(screen.queryByTestId('btn-Unpublish')).not.toBeInTheDocument();
    await user.click(screen.getByTestId('btn-Download'));
    expect(handleDownload).toHaveBeenCalledTimes(1);

    rerender(
      <FiltersCard
        {...baseProps}
        canPublishFilter={false}
        visibility="published"
        handleDownload={handleDownload}
      />,
    );
    expect(screen.queryByTestId('btn-Publish')).not.toBeInTheDocument();
    expect(screen.queryByTestId('btn-Unpublish')).not.toBeInTheDocument();
    expect(screen.getByTestId('btn-Download')).toBeInTheDocument();
  });

  it('shows the Clone button only for published filters', () => {
    const { rerender } = render(<FiltersCard {...baseProps} visibility="public" />);
    expect(screen.queryByTestId('btn-Clone')).not.toBeInTheDocument();

    rerender(<FiltersCard {...baseProps} visibility="published" />);
    expect(screen.getByTestId('btn-Clone')).toBeInTheDocument();
  });

  it('invokes handleDownload when Download button is clicked', async () => {
    const user = userEvent.setup();
    const handleDownload = vi.fn();
    render(<FiltersCard {...baseProps} handleDownload={handleDownload} />);

    await user.click(screen.getByTestId('btn-Download'));
    expect(handleDownload).toHaveBeenCalled();
  });

  it('invokes handlePublishModal via genericClickHandler (stopPropagation)', async () => {
    const user = userEvent.setup();
    const handlePublishModal = vi.fn();
    render(<FiltersCard {...baseProps} handlePublishModal={handlePublishModal} />);

    await user.click(screen.getByTestId('btn-Publish'));
    expect(handlePublishModal).toHaveBeenCalled();
  });

  it('invokes handleInfoModal when Info button is clicked', async () => {
    const user = userEvent.setup();
    const handleInfoModal = vi.fn();
    render(<FiltersCard {...baseProps} handleInfoModal={handleInfoModal} />);
    await user.click(screen.getByTestId('btn-Filter Information'));
    expect(handleInfoModal).toHaveBeenCalled();
  });

  it('disables actions when permission CAN returns false', () => {
    can.mockReturnValue(false);
    render(<FiltersCard {...baseProps} visibility="published" />);
    expect(screen.getByTestId('btn-Download')).toBeDisabled();
    expect(screen.getByTestId('btn-Clone')).toBeDisabled();
    expect(screen.getByTestId('btn-Filter Information')).toBeDisabled();
  });

  it('passes ownerId to useGetUserByIdQuery', () => {
    render(<FiltersCard {...baseProps} ownerId="user-42" />);
    expect(getUserByIdQuery).toHaveBeenCalledWith(
      'user-42',
      expect.objectContaining({ skip: false }),
    );
  });

  it('renders the avatar with the fetched owner avatarUrl', () => {
    render(<FiltersCard {...baseProps} />);
    expect(screen.getByTestId('avatar')).toHaveAttribute('data-src', 'https://a.io/u.png');
  });

  it('links the owner avatar on a remote provider', () => {
    render(<FiltersCard {...baseProps} ownerId="user-42" />);
    expect(screen.getByTestId('avatar').closest('a')).not.toBeNull();
  });

  it('does not link the owner avatar on the built-in local provider', () => {
    // The local provider's user has no Meshery Cloud profile page, so the link
    // would 404.
    getProviderCapabilitiesQuery.mockReturnValue({ data: { providerType: 'local' } });

    render(<FiltersCard {...baseProps} ownerId="user-42" />);

    expect(screen.getByTestId('avatar')).toBeInTheDocument();
    expect(screen.getByTestId('avatar').closest('a')).toBeNull();
  });

  it.each([null, undefined, 'plain text', ['item'], 42])(
    'renders fallback YAML editor without crashing when description is %p',
    (invalidDescription) => {
      expect(() =>
        render(<FiltersCard {...baseProps} description={invalidDescription as any} />),
      ).not.toThrow();
      expect(screen.getAllByText(baseProps.name)).toHaveLength(2);
      expect(screen.getByTestId('codemirror')).toBeInTheDocument();
    },
  );

  it('exposes accessible labels on Fullscreen, Save, and Delete IconButtons and triggers their handlers', async () => {
    const user = userEvent.setup();
    const updateHandler = vi.fn();
    const deleteHandler = vi.fn();
    render(
      <FiltersCard {...baseProps} updateHandler={updateHandler} deleteHandler={deleteHandler} />,
    );

    const fullscreenBtn = screen.getByRole('button', { name: 'Enter Fullscreen' });
    await user.click(fullscreenBtn);
    const exitFullscreenBtn = screen.getByRole('button', { name: 'Exit Fullscreen' });
    expect(exitFullscreenBtn).toBeInTheDocument();
    await user.click(exitFullscreenBtn);
    expect(screen.getByRole('button', { name: 'Enter Fullscreen' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Exit Fullscreen' })).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: `Save ${baseProps.name}` }));
    expect(updateHandler).toHaveBeenCalledTimes(1);

    await user.click(screen.getByRole('button', { name: `Delete ${baseProps.name}` }));
    expect(deleteHandler).toHaveBeenCalledTimes(1);
  });
});
