import { createOrReplace } from './useCreateMutation';

const mocks = vi.hoisted(() => ({
  axiosPost: vi.fn(),
  removeContainer: vi.fn(),
  renameContainer: vi.fn(),
  startContainer: vi.fn(),
  stopContainer: vi.fn(),
  inspectContainer: vi.fn(),
  applyResourceControl: vi.fn(),
  connectContainer: vi.fn(),
  pullImage: vi.fn(),
  createWebhook: vi.fn(),
}));

vi.mock('@tanstack/react-query', () => ({
  useMutation: vi.fn(),
  useQueryClient: vi.fn(),
}));

vi.mock('@/portainer/services/axios/axios', () => ({
  default: { post: mocks.axiosPost },
  parseAxiosError: (error: unknown) => error,
}));

vi.mock('@/react/portainer/environments/types', () => ({
  EnvironmentType: { EdgeAgentOnDocker: 4 },
}));

vi.mock('@/react/portainer/registries/types/registry', () => ({}));

vi.mock('@/react/portainer/webhooks/useCreateWebhook', () => ({
  createWebhook: mocks.createWebhook,
}));

vi.mock('@/react/portainer/webhooks/types', () => ({
  WebhookType: { DockerContainer: 1 },
}));

vi.mock('@/react/portainer/access-control/types', () => ({}));

vi.mock('@/react/portainer/access-control/access-control.service', () => ({
  applyResourceControl: mocks.applyResourceControl,
}));

vi.mock('@/portainer/error', () => ({
  default: class PortainerError extends Error {},
}));

vi.mock('@/react-tools/react-query', () => ({
  mutationOptions: (...args: Array<unknown>) => args,
  withError: vi.fn(),
  withInvalidate: vi.fn(),
}));

vi.mock('@/react/hooks/useEnvironmentId', () => ({
  useEnvironmentId: vi.fn(),
}));

vi.mock('../../images/queries/usePullImageMutation', () => ({
  pullImage: mocks.pullImage,
}));

vi.mock('../containers.service', () => ({
  removeContainer: mocks.removeContainer,
  renameContainer: mocks.renameContainer,
  startContainer: mocks.startContainer,
  stopContainer: mocks.stopContainer,
}));

vi.mock('../../types', () => ({}));

vi.mock('../../networks/queries/useConnectContainerMutation', () => ({
  connectContainer: mocks.connectContainer,
}));

vi.mock('../types', () => ({}));

vi.mock('../queries/query-keys', () => ({
  queryKeys: { list: vi.fn() },
}));

vi.mock('../queries/useContainerInspect', () => ({
  inspectContainer: mocks.inspectContainer,
}));

vi.mock('../../proxy/queries/utils', () => ({
  withAgentTargetHeader: () => ({}),
}));

vi.mock('../../proxy/queries/buildDockerProxyUrl', () => ({
  buildDockerProxyUrl: (...parts: Array<unknown>) => parts.join('/'),
}));

vi.mock('./types', () => ({}));

vi.mock('./useInitialValues', () => ({}));

function replaceOptions() {
  return {
    config: {},
    values: {
      name: 'rb',
      imageName: 'example/image',
      accessControl: {},
      alwaysPull: false,
      enableWebhook: false,
    },
    environment: { Id: 1, Type: 1 },
    oldContainer: {
      Id: 'old-id',
      Names: ['/rb'],
      State: 'running',
    },
    extraNetworks: [],
  } as never;
}

describe('createOrReplace replace flow', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.axiosPost.mockResolvedValue({
      data: {
        Id: 'new-id',
        Portainer: { ResourceControl: { Id: 2 } },
      },
    });
    mocks.stopContainer.mockResolvedValue(undefined);
    mocks.renameContainer.mockResolvedValue(undefined);
    mocks.startContainer.mockResolvedValue(undefined);
    mocks.applyResourceControl.mockResolvedValue(undefined);
    mocks.removeContainer.mockResolvedValue(undefined);
  });

  it('removes the old container when the replacement is running', async () => {
    mocks.inspectContainer.mockResolvedValue({
      State: { Status: 'running', Running: true, ExitCode: 0 },
    });

    await createOrReplace(replaceOptions());

    expect(mocks.inspectContainer).toHaveBeenCalledWith(1, 'new-id', {
      nodeName: undefined,
    });
    expect(mocks.removeContainer).toHaveBeenCalledTimes(1);
    expect(mocks.removeContainer).toHaveBeenCalledWith(1, 'old-id', {
      nodeName: undefined,
    });
  });

  // Synthetic Docker runtime states: only a positively running
  // replacement may delete the old container. Every other inspected
  // state keeps it (renamed with the -old suffix) and errors.
  it.each([
    ['exited with code 1', { Status: 'exited', Running: false, ExitCode: 1 }],
    // A successful one-shot job also keeps the old container for now;
    // that is the safe default pending maintainer direction.
    ['exited with code 0', { Status: 'exited', Running: false, ExitCode: 0 }],
    ['dead with code 0', { Status: 'dead', Running: false, ExitCode: 0 }],
    ['dead with code 1', { Status: 'dead', Running: false, ExitCode: 1 }],
    [
      'restarting with code 137',
      { Status: 'restarting', Running: false, ExitCode: 137 },
    ],
    ['created', { Status: 'created', Running: false, ExitCode: 0 }],
    [
      'paused',
      { Status: 'paused', Running: true, Paused: true, ExitCode: 0 },
    ],
    ['removing', { Status: 'removing', Running: false, ExitCode: 0 }],
    [
      'running status but not running',
      { Status: 'running', Running: false, ExitCode: 0 },
    ],
    ['unknown status', { Status: 'mystery', Running: false, ExitCode: 0 }],
    ['empty status', { Status: '', Running: false, ExitCode: 0 }],
  ])(
    'keeps the old container when the replacement is %s',
    async (_label, state) => {
      mocks.inspectContainer.mockResolvedValue({ State: state });

      await expect(createOrReplace(replaceOptions())).rejects.toThrow(
        /kept as \/rb-old/
      );

      expect(mocks.renameContainer).toHaveBeenCalledWith(
        1,
        'old-id',
        '/rb-old',
        { nodeName: undefined }
      );
      expect(mocks.removeContainer).not.toHaveBeenCalled();
    }
  );

  it('keeps the old container when the inspected state is missing', async () => {
    mocks.inspectContainer.mockResolvedValue({});

    await expect(createOrReplace(replaceOptions())).rejects.toThrow(
      /could not be inspected.*kept as \/rb-old/
    );

    expect(mocks.removeContainer).not.toHaveBeenCalled();
  });

  it('keeps the old container when inspecting the replacement fails', async () => {
    mocks.inspectContainer.mockRejectedValue(
      new Error('Failed inspecting container')
    );

    await expect(createOrReplace(replaceOptions())).rejects.toThrow(
      'Failed inspecting container'
    );

    expect(mocks.removeContainer).not.toHaveBeenCalled();
  });
});
