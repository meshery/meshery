import React from 'react';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { configureStore } from '@reduxjs/toolkit';
import { Provider } from 'react-redux';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  AddWidgetsToLayoutPanel,
  LayoutActionButton,
  LayoutWidget,
  StyledCard,
} from './components';

const useMediaQueryMock = vi.hoisted(() => vi.fn(() => false));

vi.mock('@sistent/sistent', () => ({
  Box: ({ children }: any) => <div data-testid="box">{children}</div>,
  useTheme: () => ({
    palette: {
      background: {
        card: '#fff',
        neutral: { default: '#000' },
        default: '#eee',
        elevatedComponents: '#ddd',
      },
    },
    breakpoints: { down: () => '' },
  }),
  useMediaQuery: useMediaQueryMock,
  Typography: ({ children, variant }: any) => <span data-variant={variant}>{children}</span>,
  Stack: ({ children }: any) => <div>{children}</div>,
  AddIcon: (props: any) => <svg data-testid="add-icon" data-fill={props.fill} />,
  IconButton: ({ children, onClick, 'aria-label': ariaLabel }: any) => (
    <button type="button" onClick={onClick} aria-label={ariaLabel}>
      {children}
    </button>
  ),
  Card: ({ children }: any) => <div data-testid="card">{children}</div>,
  CardContent: ({ children }: any) => <div data-testid="card-content">{children}</div>,
  CustomTooltip: ({ children, title }: any) => (
    <div data-testid="tooltip" data-title={String(title)}>
      {children}
    </div>
  ),
  Button: ({ children, onClick, endIcon, 'aria-label': ariaLabel }: any) => (
    <button type="button" onClick={onClick} aria-label={ariaLabel}>
      {children}
      {endIcon}
    </button>
  ),
  DeleteIcon: (props: any) => <svg data-testid="delete-icon" data-fill={props.fill} />,
  DragIcon: (props: any) => <svg data-testid="drag-icon" data-fill={props.fill} />,
  styled: (Component: any) => () => (props: any) => {
    if (typeof Component === 'string') {
      const Tag = Component as any;
      return <Tag {...props} />;
    }
    return <Component {...props} />;
  },
  Paper: ({ children }: any) => <div>{children}</div>,
  Tab: ({ children }: any) => <div>{children}</div>,
  Tabs: ({ children }: any) => <div>{children}</div>,
  gray: {},
  charcoal: {},
}));

vi.mock('css/icons.styles', () => ({
  iconMedium: {},
}));

describe('AddWidgetsToLayoutPanel', () => {
  it('returns null when not in edit mode', () => {
    const { container } = render(
      <AddWidgetsToLayoutPanel widgetsToAdd={[]} editMode={false} onAddWidget={vi.fn()} />,
    );
    expect(container.firstChild).toBeNull();
  });

  it('shows the empty state when in edit mode but with no widgets to add', () => {
    render(<AddWidgetsToLayoutPanel widgetsToAdd={[]} editMode={true} onAddWidget={vi.fn()} />);
    expect(screen.getByText(/All widgets added to the layout/i)).toBeInTheDocument();
  });

  it('renders widget cards and invokes onAddWidget on click', async () => {
    const user = userEvent.setup();
    const onAddWidget = vi.fn();
    render(
      <AddWidgetsToLayoutPanel
        widgetsToAdd={[{ key: 'OVERVIEW', title: 'Overview', thumbnail: '/a.png' }]}
        editMode={true}
        onAddWidget={onAddWidget}
      />,
    );

    expect(screen.getByText('Overview')).toBeInTheDocument();
    const img = screen.getByRole('img', { name: /overview/i });
    expect(img).toHaveAttribute('src', '/a.png');

    const addButton = screen.getByRole('button', { name: 'Add Overview' });
    expect(addButton).toBeInTheDocument();

    await user.click(addButton);
    expect(onAddWidget).toHaveBeenCalledTimes(1);
    expect(onAddWidget).toHaveBeenCalledWith(
      { title: 'Overview', thumbnail: '/a.png' },
      'OVERVIEW',
    );
  });
});

describe('LayoutActionButton', () => {
  const FakeIcon = (props: any) => <svg data-testid="fake-icon" {...props} />;

  const createTestStore = (isDrawerCollapsed = false) =>
    configureStore({
      reducer: {
        ui: (state = { isDrawerCollapsed }) => state,
      },
    });

  const setMediaQueries = (isSmallTablet: boolean, isMobile: boolean) => {
    useMediaQueryMock.mockReturnValueOnce(isSmallTablet).mockReturnValueOnce(isMobile);
  };

  afterEach(() => {
    useMediaQueryMock.mockReturnValue(false);
  });

  it('renders nothing when isShown is false', () => {
    const { container } = render(
      <Provider store={createTestStore()}>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Edit"
          action={vi.fn()}
          description="Edit layout"
          isShown={false}
        />
      </Provider>,
    );
    expect(container.firstChild).toBeNull();
  });

  it('renders label, tooltip, and triggers action on click', async () => {
    const user = userEvent.setup();
    const action = vi.fn();
    render(
      <Provider store={createTestStore()}>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Edit"
          action={action}
          description="Edit layout"
          isShown={true}
        />
      </Provider>,
    );
    expect(screen.getByText('Edit')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip')).toHaveAttribute('data-title', 'Edit layout');
    await user.click(screen.getByRole('button'));
    expect(action).toHaveBeenCalledTimes(1);
  });

  it('renders only the icon below md with an expanded drawer', () => {
    setMediaQueries(true, false);
    render(
      <Provider store={createTestStore()}>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Share"
          action={vi.fn()}
          description="Share layout"
          isShown={true}
        />
      </Provider>,
    );

    expect(screen.queryByText('Share')).not.toBeInTheDocument();
    expect(screen.getByTestId('fake-icon')).toBeInTheDocument();
    expect(screen.getByTestId('tooltip')).toHaveAttribute('data-title', 'Share layout');
    expect(screen.getByRole('button', { name: 'Share' })).toBeInTheDocument();
  });

  it('keeps the label visible below md when alwaysShowLabel is set', () => {
    setMediaQueries(true, false);
    render(
      <Provider store={createTestStore()}>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Modifier"
          action={vi.fn()}
          description="Configure dashboard layout"
          isShown={true}
          alwaysShowLabel
        />
      </Provider>,
    );

    expect(screen.getByText('Modifier')).toBeInTheDocument();
  });

  it('keeps the label visible below md with a collapsed drawer', () => {
    setMediaQueries(true, false);
    render(
      <Provider store={createTestStore(true)}>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Share"
          action={vi.fn()}
          description="Share layout"
          isShown={true}
        />
      </Provider>,
    );

    expect(screen.getByText('Share')).toBeInTheDocument();
  });

  it('renders only the icon below sm with a collapsed drawer', () => {
    setMediaQueries(true, true);
    render(
      <Provider store={createTestStore(true)}>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Share"
          action={vi.fn()}
          description="Share layout"
          isShown={true}
        />
      </Provider>,
    );

    expect(screen.queryByText('Share')).not.toBeInTheDocument();
    expect(screen.getByTestId('fake-icon')).toBeInTheDocument();
  });

  it('keeps the label visible when neither breakpoint matches', () => {
    setMediaQueries(false, false);
    render(
      <Provider store={createTestStore()}>
        <LayoutActionButton
          Icon={FakeIcon}
          label="Share"
          action={vi.fn()}
          description="Share layout"
          isShown={true}
        />
      </Provider>,
    );

    expect(screen.getByText('Share')).toBeInTheDocument();
  });
});

describe('LayoutWidget', () => {
  const widget = { key: 'KEY', title: 'My Widget', component: <div>widget-body</div> };

  it('renders only the widget component when not in edit mode', () => {
    render(<LayoutWidget widget={widget} removeWidget={vi.fn()} isEditMode={false} />);
    expect(screen.getByText('widget-body')).toBeInTheDocument();
    expect(screen.queryByTestId('delete-icon')).not.toBeInTheDocument();
  });

  it('renders delete + drag controls in edit mode and removes by key', async () => {
    const user = userEvent.setup();
    const removeWidget = vi.fn();
    render(<LayoutWidget widget={widget} removeWidget={removeWidget} isEditMode={true} />);

    expect(screen.getByTestId('delete-icon')).toBeInTheDocument();
    expect(screen.getByTestId('drag-icon')).toBeInTheDocument();

    const removeButton = screen.getByRole('button', { name: 'Remove widget' });
    const dragButton = screen.getByRole('button', { name: 'Drag widget' });

    expect(removeButton).toBeInTheDocument();
    expect(dragButton).toBeInTheDocument();

    await user.click(removeButton);
    expect(removeWidget).toHaveBeenCalledWith('KEY');
  });
});

describe('StyledCard', () => {
  it('renders title, icon, button, and children', () => {
    render(
      <StyledCard
        title="Widget Title"
        icon={<span>icon-x</span>}
        button={<button type="button">Action</button>}
      >
        <div>card-body</div>
      </StyledCard>,
    );

    expect(screen.getByText('Widget Title')).toBeInTheDocument();
    expect(screen.getByText('icon-x')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Action' })).toBeInTheDocument();
    expect(screen.getByText('card-body')).toBeInTheDocument();
  });
});
