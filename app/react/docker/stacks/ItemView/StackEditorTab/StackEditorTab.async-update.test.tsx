import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { ComponentProps, useEffect, useState } from 'react';
import { vi } from 'vitest';

import { server } from '@/setup-tests/server';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';
import { withUserProvider } from '@/react/test-utils/withUserProvider';
import {
  createMockEnvironment,
  createMockStack,
  createMockUsers,
} from '@/react-tools/test-mocks';
import { EnvironmentType } from '@/react/portainer/environments/types';
import { Role } from '@/portainer/users/types';
import { StackStatus, StackType } from '@/react/common/stacks/types';
import { notifyError, notifySuccess } from '@/portainer/services/notifications';
import { suppressConsoleLogs } from '@/setup-tests/suppress-console';

import { StackEditorTab } from './StackEditorTab';

const routerMocks = vi.hoisted(() => ({
  go: vi.fn(),
  reload: vi.fn(),
}));

function defaultReloadHandler() {
  return undefined;
}

let reloadHandler: () => void = defaultReloadHandler;

vi.mock('@uirouter/react', async (importOriginal: () => Promise<object>) => ({
  ...(await importOriginal()),
  useRouter: () => ({
    stateService: {
      go: routerMocks.go,
      reload: () => {
        routerMocks.reload();
        reloadHandler();
      },
    },
  }),
  useCurrentStateAndParams: vi.fn(() => ({
    params: { endpointId: 1 },
  })),
}));

vi.mock('@@/CodeEditor', () => ({
  CodeEditor({
    value,
    onChange,
    readonly,
    'data-cy': dataCy,
  }: {
    value: string;
    onChange(value: string): void;
    readonly?: boolean;
    'data-cy'?: string;
  }) {
    return (
      <textarea
        data-cy={dataCy}
        value={value}
        readOnly={readonly}
        onChange={(event) => onChange(event.target.value)}
      />
    );
  },
}));

vi.mock('@@/WebEditorForm', () => ({
  usePreventExit: vi.fn(),
}));

vi.mock('./useVersionedStackFile', () => ({
  useVersionedStackFile: vi.fn(),
}));

vi.mock('@/react/hooks/useCurrentEnvironment', () => ({
  useCurrentEnvironment: () => ({
    data: createMockEnvironment({
      Id: 1,
      Type: EnvironmentType.Docker,
      ComposeSyntaxMaxVersion: '3',
    }),
  }),
}));

vi.mock('@/react/hooks/useDockerComposeSchema/useDockerComposeSchema', () => ({
  useDockerComposeSchema: () => ({
    data: { type: 'object' },
  }),
}));

vi.mock('@/react/common/stacks/common/confirm-stack-update', () => ({
  confirmStackUpdate: vi.fn(() =>
    Promise.resolve({ repullImageAndRedeploy: false })
  ),
}));

vi.mock('@/portainer/services/notifications', () => ({
  notifyError: vi.fn(),
  notifySuccess: vi.fn(),
}));

const originalFileContent = 'version: "3"\nservices:\n  web:\n    image: nginx';
const editedFileContent =
  'version: "3"\nservices:\n  web:\n    image: nginx\n    ports:\n      - "8080:80"';
const deploymentError = 'port 8080 is already in use';

const initialStack = createMockStack({
  Id: 1,
  EndpointId: 1,
  Type: StackType.DockerSwarm,
  Status: StackStatus.Active,
  Webhook: 'webhook-id',
});

const defaultProps = {
  stack: initialStack,
  originalFileContent,
  isOrphaned: false,
  containerNames: [],
  originalContainerNames: [],
};

const adminUser = createMockUsers(1, Role.Admin)[0];
const WrappedStackEditorTab = withTestQueryProvider(
  withUserProvider(StackEditorTab, adminUser)
);

let updateRequested = false;

beforeEach(() => {
  vi.clearAllMocks();
  reloadHandler = defaultReloadHandler;
  updateRequested = false;
});

describe('async stack update deployment', () => {
  it('keeps the edited YAML and shows the deployment error when the async update fails', async () => {
    mockSuccessfulUpdateRequest();

    const view = renderComponent();
    const user = userEvent.setup();

    const editor = await screen.findByTestId('stack-editor');
    fireEvent.change(editor, { target: { value: editedFileContent } });

    await user.click(screen.getByTestId('stack-deploy-button'));

    await waitFor(() => {
      expect(updateRequested).toBe(true);
    });

    view.rerender(
      <TestComponent
        {...defaultProps}
        originalFileContent={editedFileContent}
        stack={createMockStack({
          ...initialStack,
          Status: StackStatus.Deploying,
          DeploymentStatus: [{ Status: StackStatus.Deploying, Time: 1 }],
        })}
      />
    );

    view.rerender(
      <TestComponent
        {...defaultProps}
        stack={createMockStack({
          ...initialStack,
          Status: StackStatus.Error,
          DeploymentStatus: [
            { Status: StackStatus.Deploying, Time: 1 },
            {
              Status: StackStatus.Error,
              Time: 2,
              Message: deploymentError,
            },
          ],
        })}
      />
    );

    await waitFor(() => {
      expect(screen.getByText(deploymentError)).toBeVisible();
    });

    expect(screen.getByTestId('stack-editor')).toHaveValue(editedFileContent);
    expect(notifySuccess).not.toHaveBeenCalled();
  });

  it('waits for the async deployment to succeed before resetting to the saved file', async () => {
    mockSuccessfulUpdateRequest();

    const view = renderComponent();
    const user = userEvent.setup();

    const editor = await screen.findByTestId('stack-editor');
    fireEvent.change(editor, { target: { value: editedFileContent } });

    await user.click(screen.getByTestId('stack-deploy-button'));

    await waitFor(() => {
      expect(updateRequested).toBe(true);
    });

    expect(routerMocks.reload).not.toHaveBeenCalled();
    expect(notifySuccess).not.toHaveBeenCalled();

    const savedFileContent = `${editedFileContent}\n# saved by the server`;
    view.rerender(
      <TestComponent
        {...defaultProps}
        originalFileContent={savedFileContent}
        stack={createMockStack({
          ...initialStack,
          Status: StackStatus.Active,
          DeploymentStatus: [
            { Status: StackStatus.Deploying, Time: 1 },
            { Status: StackStatus.Active, Time: 2 },
          ],
        })}
      />
    );

    await waitFor(() => {
      expect(notifySuccess).toHaveBeenCalledWith(
        'Success',
        'Stack successfully deployed'
      );
    });

    await waitFor(() => {
      expect(screen.getByTestId('stack-editor')).toHaveValue(savedFileContent);
    });
  });

  it('keeps the edited YAML when the update request itself fails', async () => {
    const restoreConsole = suppressConsoleLogs();
    server.use(
      http.put('/api/stacks/:id', () =>
        HttpResponse.json({ message: 'update rejected' }, { status: 500 })
      )
    );

    renderComponent();
    const user = userEvent.setup();

    const editor = await screen.findByTestId('stack-editor');
    fireEvent.change(editor, { target: { value: editedFileContent } });

    await user.click(screen.getByTestId('stack-deploy-button'));

    await waitFor(() => {
      expect(notifyError).toHaveBeenCalled();
    });

    expect(screen.getByTestId('stack-editor')).toHaveValue(editedFileContent);
    restoreConsole();
  });
});

function mockSuccessfulUpdateRequest() {
  server.use(
    http.put('/api/stacks/:id', () => {
      updateRequested = true;

      return HttpResponse.json(
        createMockStack({
          ...initialStack,
          Status: StackStatus.Deploying,
          DeploymentStatus: [{ Status: StackStatus.Deploying, Time: 1 }],
        })
      );
    })
  );
}

function TestComponent(props: ComponentProps<typeof StackEditorTab>) {
  const [remountKey, setRemountKey] = useState(0);

  useEffect(() => {
    function handleReload() {
      setRemountKey((key) => key + 1);
    }

    reloadHandler = handleReload;
  }, []);

  return <WrappedStackEditorTab key={remountKey} {...props} />;
}

function renderComponent(
  props: Partial<ComponentProps<typeof StackEditorTab>> = {}
) {
  return render(<TestComponent {...defaultProps} {...props} />);
}
