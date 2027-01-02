import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import MesheryAdapterPlayComponent from './MesheryAdapterPlayComponent';

const { triggerAdapterOp, notify, getModelByName } = vi.hoisted(() => ({
  triggerAdapterOp: vi.fn(),
  notify: vi.fn(),
  getModelByName: vi.fn(),
}));

vi.mock('react-redux', () => ({
  useSelector: (selector: any) => selector({ ui: { k8sConfig: [], selectedK8sContexts: ['all'] } }),
}));

vi.mock('next/router', () => ({
  useRouter: () => ({ push: vi.fn(), query: {}, events: { on: vi.fn(), off: vi.fn() } }),
}));

vi.mock('@sistent/sistent', async () => {
  const actual: any = await vi.importActual('@sistent/sistent');
  return { ...actual, NoSsr: ({ children }: any) => <>{children}</> };
});

const noSubscription = () => ({ subscribe: () => ({ unsubscribe: vi.fn() }) });
vi.mock('@/graphql/queries/AddonsStatusQuery', () => ({ default: () => noSubscription() }));
vi.mock('@/graphql/queries/NamespaceQuery', () => ({ default: () => noSubscription() }));

vi.mock('../rtk-query/system', () => ({
  useAdapterOperationMutation: () => [triggerAdapterOp],
  useLazyPingAdapterQuery: () => [vi.fn()],
  useLazyGetSmiResultsQuery: () => [vi.fn()],
}));

vi.mock('../api/meshmodel', () => ({ getModelByName }));
vi.mock('../utils/hooks/useNotification', () => ({ useNotification: () => ({ notify }) }));
vi.mock('@/store/slices/mesheryUi', () => ({ updateProgress: vi.fn() }));

vi.mock('./adapter-play-styled', () => {
  const Box = ({ children }: any) => <div>{children}</div>;
  return {
    AdapterChip: Box,
    AdapterSmWrapper: Box,
    ChipNamespaceContainer: Box,
    InputWrapper: Box,
    PaneSection: Box,
  };
});

vi.mock('./general/ReactSelectWrapper', () => ({
  default: ({ label, value, error, onChange }: any) => (
    <div>
      <span data-testid={label}>{`${value?.value ?? ''}|${error}`}</span>
      <button onClick={() => onChange(null)}>{`clear ${label}`}</button>
    </div>
  ),
}));
vi.mock('@/components/designs/lifecycle/DeployConfirmationModal', () => ({
  default: ({ open, title, submit }: any) =>
    open ? (
      <div role="dialog" aria-label={title}>
        <button onClick={submit.deploy}>Deploy</button>
      </div>
    ) : null,
}));
vi.mock('./adapter-play-category-card', () => ({
  default: ({ cat, onMenuItemClick, renderYamlDialog }: any) =>
    cat === 4 ? (
      renderYamlDialog(cat, false)
    ) : (
      <button onClick={onMenuItemClick(cat, 'istio', false)}>install istio</button>
    ),
}));
vi.mock('./adapter-play-yaml-dialog', () => ({
  default: ({ onApply }: any) => <button onClick={onApply}>apply custom</button>,
}));
vi.mock('./adapter-play-addon-switches', () => ({
  default: ({ selectedAdapterOps, addonSwitchGroup, onSwitchChange }: any) => (
    <button onClick={() => onSwitchChange('grafana-addon', true, selectedAdapterOps[0])}>
      {addonSwitchGroup['grafana-addon'] ? 'grafana on' : 'grafana'}
    </button>
  ),
}));
vi.mock('./MesheryResultDialog', () => ({ default: () => null }));
vi.mock('./adapter-play-smi-results', () => ({ default: () => null }));

const adapter = {
  name: 'ISTIO',
  adapterLocation: 'meshery-istio:10000',
  ops: [
    { key: 'istio', value: 'Istio Service Mesh' },
    { key: 'custom', value: 'Custom YAML', category: 4 },
    { key: 'grafana-addon', value: 'Add-on: Grafana', category: 2 },
  ],
};

const renderPage = async (versions: string[] = []) => {
  getModelByName.mockResolvedValue({ models: versions.map((version) => ({ version })) });
  render(<MesheryAdapterPlayComponent adapter={adapter} />);
  await act(async () => {});
};

const click = (name: string) =>
  act(async () => {
    fireEvent.click(screen.getAllByRole('button', { name })[0]);
  });

const sentOperation = () => {
  expect(triggerAdapterOp).toHaveBeenCalledTimes(1);
  return Object.fromEntries(new URLSearchParams(triggerAdapterOp.mock.calls[0][0].body));
};

describe('MesheryAdapterPlayComponent operations', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    triggerAdapterOp.mockReturnValue({ unwrap: () => Promise.resolve({}) });
  });

  it('sends the selected operation when the registry has no versions', async () => {
    await renderPage();

    await click('install istio');
    expect(screen.getByRole('dialog', { name: 'Istio' })).toBeTruthy();
    await click('Deploy');

    expect(sentOperation()).toMatchObject({ query: 'istio', version: '' });
  });

  it('sends the selected version', async () => {
    await renderPage(['1.0.0']);

    await click('install istio');
    await click('Deploy');

    expect(sentOperation()).toMatchObject({ query: 'istio', version: '1.0.0' });
  });

  it.each([
    ['Version', 'Select a version'],
    ['Namespace', 'Select a namespace'],
  ])('asks for a cleared %s instead of opening the dialog', async (label, message) => {
    await renderPage(['1.0.0']);

    await click(`clear ${label}`);
    await click('install istio');

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByTestId(label).textContent).toBe('|true');
    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ message }));
  });

  it('asks for valid YAML instead of opening the dialog', async () => {
    await renderPage();

    await click('apply custom');

    expect(screen.queryByRole('dialog')).toBeNull();
    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ message: 'Enter valid YAML' }));
  });

  it('asks for a cleared Namespace instead of switching an add-on', async () => {
    await renderPage();

    await click('clear Namespace');
    await click('grafana');

    expect(triggerAdapterOp).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: 'grafana' })).toBeTruthy();
    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ message: 'Select a namespace' }));
  });

  it.each([
    [
      'the reason from the API error',
      { status: 500, data: { error: 'no valid kubeconfig' } },
      'Operation submission failed: no valid kubeconfig',
    ],
    ['no reason when the error has none', { status: 500, data: {} }, 'Operation submission failed'],
  ])('shows %s when an operation is rejected', async (_name, error, message) => {
    triggerAdapterOp.mockReturnValue({ unwrap: () => Promise.reject(error) });
    await renderPage();

    await click('install istio');
    await click('Deploy');

    expect(notify).toHaveBeenCalledWith(expect.objectContaining({ message }));
  });

  it('sends an add-on operation when the version is cleared', async () => {
    await renderPage(['1.0.0']);

    await click('clear Version');
    await click('grafana');

    expect(sentOperation()).toMatchObject({ query: 'grafana-addon', version: '' });
  });
});
