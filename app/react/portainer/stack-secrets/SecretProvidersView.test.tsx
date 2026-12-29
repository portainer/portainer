import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';

import { server } from '@/setup-tests/server';
import { withUserProvider } from '@/react/test-utils/withUserProvider';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';

import { SecretProvidersView } from './SecretProvidersView';

vi.mock('@/react/portainer/access-control/EditDetails/useLoadState', () => ({
  useLoadState: () => ({ users: [], teams: [], isLoading: false }),
}));
vi.mock('@@/PageHeader', () => ({ PageHeader: () => null }));
vi.mock('@@/modals/confirm', () => ({ confirmDelete: async () => true }));

const url = '/api/stack-secrets';
const inventory = {
  enabled: true,
  revision: 0,
  configured: [{ name: 'local', type: 'portainer' }],
  providers: [],
  fileGrants: [],
  grants: [],
};

function renderView() {
  const Wrapped = withTestQueryProvider(withUserProvider(SecretProvidersView));
  render(<Wrapped />);
  return userEvent.setup();
}

test('creates a Vault provider, clears the credential and keeps server providers read-only', async () => {
  const provider = {
    name: 'prod',
    accessControl: { ownership: 'administrators' },
    type: 'vault',
    url: 'https://vault.test',
    mount: 'kv',
    basePath: '',
    ca: '',
  };
  let saved: unknown;
  server.use(
    http.get(`${url}/providers`, () =>
      HttpResponse.json(
        saved ? { ...inventory, providers: [provider], revision: 1 } : inventory
      )
    ),
    http.post(`${url}/providers`, async ({ request }) => {
      saved = await request.json();
      return new HttpResponse(null, { status: 204 });
    })
  );
  const user = renderView();
  expect(await screen.findByText('local')).toBeVisible();
  expect(screen.getByText('Test')).toBeDisabled();
  await user.click(screen.getByRole('checkbox', { name: 'Select row' }));
  expect(screen.getByText('Remove')).toBeDisabled();
  expect(screen.getByText('Edit')).toBeDisabled();
  expect(screen.getByText('Test')).toBeEnabled();
  await user.click(screen.getByText('Add provider'));
  expect(screen.queryByRole('table')).toBeNull();
  await user.type(screen.getByLabelText('Provider name'), 'prod');
  await user.selectOptions(screen.getByLabelText('Type'), 'infisical');
  expect(screen.getByLabelText('Client secret')).toHaveAttribute(
    'type',
    'password'
  );
  await user.selectOptions(screen.getByLabelText('Type'), 'vault');
  await user.type(screen.getByLabelText('Server URL'), provider.url);
  await user.type(screen.getByLabelText('KV mount'), 'kv');
  await user.type(screen.getByLabelText('Vault token'), 'private');
  await user.click(screen.getByText('Save provider'));
  expect(await screen.findByText('prod')).toBeVisible();
  expect(
    screen.getByRole('table', { name: 'Secret providers table' })
  ).toBeVisible();
  expect(saved).toEqual({ revision: 0, provider, credential: 'private' });
  expect(screen.queryByDisplayValue('private')).toBeNull();
  const [local, prod] = screen.getAllByRole('checkbox');
  await user.click(local);
  await user.click(prod);
  expect(local).not.toBeChecked();
  expect(prod).toBeChecked();
  expect(screen.getByText('Remove')).toBeEnabled();
  await user.click(screen.getByText('Edit'));
  expect(screen.getByLabelText('Vault token')).toHaveValue('');
});

test('tests a reference and grants access to the selected stack and service', async () => {
  const source = 'secret://local/apps/key';
  let testRequest: unknown;
  let grantRequest: unknown;
  let revokeRequest: unknown;
  const grant = { endpointId: 3, stackId: 8, service: 'backend', source };
  server.use(
    http.get(`${url}/providers`, () =>
      HttpResponse.json(
        grantRequest && !revokeRequest
          ? {
              ...inventory,
              grants: [grant],
              fileGrants: [{ ...grant, stackId: 9 }],
              revision: 1,
            }
          : inventory
      )
    ),
    http.get('/api/stacks', () =>
      HttpResponse.json([{ Id: 8, Name: 'example', Type: 2, EndpointId: 3 }])
    ),
    http.post(`${url}/test`, async ({ request }) => {
      testRequest = await request.json();
      return new HttpResponse(null, { status: 204 });
    }),
    http.delete(`${url}/grants`, async ({ request }) => {
      revokeRequest = await request.json();
      return new HttpResponse(null, { status: 204 });
    }),
    http.post(`${url}/grants`, async ({ request }) => {
      grantRequest = await request.json();
      return new HttpResponse(null, { status: 204 });
    })
  );
  const user = renderView();
  await user.click(await screen.findByRole('checkbox', { name: 'Select row' }));
  await user.click(screen.getByText('Test'));
  await user.type(
    screen.getByLabelText('Secret reference to test'),
    'apps/key'
  );
  await user.click(screen.getByText('Test connection'));
  expect(await screen.findByRole('status')).toHaveTextContent(
    'Connection successful'
  );
  expect(testRequest).toEqual({ source });
  await user.click(screen.getByRole('checkbox', { name: 'Select row' }));
  await user.click(screen.getByRole('button', { name: 'Grant access' }));
  await user.selectOptions(
    screen.getByLabelText('Compose stack'),
    await screen.findByText(/example \(environment/)
  );
  await user.type(screen.getByLabelText('Service name'), 'backend');
  await user.type(screen.getByLabelText('Secret reference'), 'apps/key');
  await user.click(screen.getByRole('button', { name: 'Grant access' }));
  await screen.findByText('9');
  expect(grantRequest).toEqual({ revision: 0, grant });
  const [, fileGrant, managedGrant] = screen.getAllByRole('checkbox');
  expect(fileGrant).toBeDisabled();
  const revoke = screen.getByRole('button', { name: 'Revoke' });
  expect(revoke).toBeDisabled();
  await user.click(managedGrant);
  expect(revoke).toBeEnabled();
  expect(revoke.closest('table')).toBeNull();
  await user.click(revoke);
  await screen.findByText(/No service has access/);
  expect(revokeRequest).toEqual({ revision: 1, grant });
});

test('shared providers allow usage without allowing connection changes', async () => {
  server.use(
    http.get(`${url}/providers`, () =>
      HttpResponse.json({
        ...inventory,
        providers: [
          {
            name: 'team',
            type: 'portainer',
            accessControl: { ownership: 'restricted', authorizedTeams: [7] },
          },
        ],
      })
    )
  );
  const Wrapped = withTestQueryProvider(
    withUserProvider(SecretProvidersView, {
      Id: 3,
      Role: 2,
      Username: 'alice',
      EndpointAuthorizations: [],
      UseCache: false,
      ThemeSettings: { color: 'auto' },
    })
  );
  render(<Wrapped />);
  expect(await screen.findByText('restricted')).toBeVisible();
  expect(screen.queryByText('Add provider')).toBeNull();
  expect(screen.queryByText('Edit')).toBeNull();
  expect(screen.queryByText('Remove')).toBeNull();
  await userEvent.click(screen.getAllByRole('checkbox')[1]);
  expect(screen.getByText('Grant access')).toBeEnabled();
  expect(screen.getByText('Test')).toBeEnabled();
});
