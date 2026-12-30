import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';

import { server } from '@/setup-tests/server';
import { notifyError, notifySuccess } from '@/portainer/services/notifications';
import { mockClipboard } from '@/react/test-utils/clipboard';
import { withUserProvider } from '@/react/test-utils/withUserProvider';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';

import { SecretProvidersView } from './SecretProvidersView';

vi.mock('@/react/portainer/access-control/EditDetails/useLoadState', () => ({
  useLoadState: () => ({ users: [], teams: [], isLoading: false }),
}));
vi.mock('@@/PageHeader', () => ({ PageHeader: () => null }));
vi.mock('@/portainer/services/notifications', () => ({
  notifyError: vi.fn(),
  notifySuccess: vi.fn(),
}));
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

test('opens quick actions for the provider in the clicked row regardless of selection', async () => {
  const provider = {
    name: 'prod',
    type: 'vault',
    url: 'https://vault.test',
    mount: 'kv',
    basePath: '/apps',
  };
  server.use(
    http.get(`${url}/providers`, () =>
      HttpResponse.json({ ...inventory, providers: [provider] })
    ),
    http.get('/api/stacks', () => HttpResponse.json([]))
  );
  const user = renderView();
  expect(await screen.findByText('/apps')).toBeVisible();
  const local = within(screen.getByRole('row', { name: /local/ }));
  expect(local.getByText('—')).toBeVisible();
  expect(local.queryByTitle('Edit')).toBeNull();
  await user.click(local.getByRole('checkbox'));
  await user.click(screen.getByRole('button', { name: 'Edit – prod' }));
  expect(screen.getByLabelText('Provider name')).toHaveValue('prod');
  expect(screen.getByLabelText('Base path (optional)')).toHaveValue('/apps');
  await user.click(screen.getByText('Cancel'));
  await user.click(screen.getByRole('button', { name: 'Test – prod' }));
  expect(screen.getByText('secret://prod/apps/')).toBeVisible();
  await user.click(screen.getByText('Cancel'));
  await user.click(screen.getByRole('button', { name: 'Grant access – prod' }));
  expect(screen.getByLabelText('Secret reference')).toHaveValue(
    'secret://prod/'
  );
});

test('only offers testing when provider management is disabled', async () => {
  server.use(
    http.get(`${url}/providers`, () =>
      HttpResponse.json({ ...inventory, enabled: false })
    )
  );
  renderView();
  const row = within(await screen.findByRole('row', { name: /local/ }));
  expect(row.getByTitle('Test')).toBeEnabled();
  expect(row.queryByTitle('Edit')).toBeNull();
  expect(row.queryByTitle('Grant access')).toBeNull();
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
  const path = screen.getByLabelText('Secret reference to test');
  expect(path).toHaveValue('');
  expect(screen.getByText('secret://local/')).toBeVisible();
  await user.type(path, 'apps/key');
  await user.click(screen.getByText('Test connection'));
  await waitFor(() =>
    expect(notifySuccess).toHaveBeenCalledWith(
      'Provider test successful',
      'The secret is readable.'
    )
  );
  expect(screen.queryByRole('status')).toBeNull();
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
  const [, fileGrant, managedGrant] = screen.getAllByRole('checkbox', {
    name: 'Select row',
  });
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

test('copies a pattern and revokes only managed grants in one revision', async () => {
  const source = 'secret://local/apps/*';
  const first = { endpointId: 7, stackId: 42, service: 'web-*', source };
  const grants = [first, { ...first, service: 'worker' }];
  let body: unknown;
  server.use(
    http.get(`${url}/providers`, () =>
      HttpResponse.json({
        ...inventory,
        grants: body ? [] : grants,
        fileGrants: [{ ...first, service: 'server' }],
      })
    ),
    http.delete(`${url}/grants`, async ({ request }) => {
      body = await request.json();
      return new HttpResponse(null, { status: 204 });
    })
  );
  const user = renderView();
  const table = within(
    await screen.findByRole('table', { name: 'Service access table' })
  );
  const { writeText } = mockClipboard();
  await user.click(
    table.getAllByRole('button', { name: `Copy reference ${source}` })[0]
  );
  expect(writeText).toHaveBeenCalledWith(source);
  await user.click(table.getByLabelText('Select all rows'));
  expect(table.getAllByLabelText('Select row')[0]).toBeDisabled();
  await user.click(screen.getByRole('button', { name: 'Revoke (2)' }));
  await screen.findByRole('button', { name: 'Revoke' });
  expect(body).toEqual({ revision: 0, grants });
  expect(table.getByText('server')).toBeVisible();
  expect(table.queryByText('web-*')).toBeNull();
});

test.each([
  ['configured', 'infisical', '/applications/'],
  ['providers', 'vault', 'applications'],
])(
  'locks the prefix and sends a relative path for %s %s',
  async (origin, type, basePath) => {
    let body: unknown;
    server.use(
      http.get(`${url}/providers`, () =>
        HttpResponse.json({
          ...inventory,
          configured: [],
          [origin]: [{ name: type, type, basePath }],
        })
      ),
      http.post(`${url}/test`, async ({ request }) => {
        body = await request.json();
        return new HttpResponse(null, { status: 204 });
      })
    );
    const user = renderView();
    expect(await screen.findByText(basePath)).toBeVisible();
    await user.click(
      await screen.findByRole('checkbox', { name: 'Select row' })
    );
    await user.click(screen.getByText('Test'));
    const input = screen.getByLabelText('Secret reference to test');
    const prefix = `secret://${type}/applications/`;
    expect(input).toHaveValue('');
    expect(input).toBeRequired();
    expect(input).toHaveAccessibleDescription(expect.stringContaining(prefix));
    await user.type(input, '/backend/API_TOKEN?version=3');
    expect(screen.getByText(prefix)).toBeVisible();
    await user.click(screen.getByText('Test connection'));
    await waitFor(() =>
      expect(body).toEqual({
        source: `secret://${type}/backend/API_TOKEN?version=3`,
      })
    );
  }
);

test('shows provider test errors as toasts and keeps the path for retry', async () => {
  server.use(
    http.get(`${url}/providers`, () => HttpResponse.json(inventory)),
    http.post(`${url}/test`, () => new HttpResponse(null, { status: 404 }))
  );
  const user = renderView();
  await user.click(await screen.findByRole('checkbox', { name: 'Select row' }));
  await user.click(screen.getByText('Test'));
  const input = screen.getByLabelText('Secret reference to test');
  await user.type(input, 'secret://other/apps/key');
  await user.click(screen.getByText('Test connection'));
  expect(notifyError).toHaveBeenCalledWith(
    'Provider test failed',
    undefined,
    'Enter only the relative path and secret name.'
  );
  await user.clear(input);
  await user.type(input, 'apps/missing');
  await user.click(screen.getByText('Test connection'));
  await waitFor(() =>
    expect(notifyError).toHaveBeenCalledWith(
      'Provider test failed',
      undefined,
      'Secret not found. Check the path, key and version.'
    )
  );
  expect(screen.queryByRole('alert')).toBeNull();
  expect(input).toHaveValue('apps/missing');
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
  const team = within(screen.getByRole('row', { name: /team/ }));
  expect(team.queryByTitle('Edit')).toBeNull();
  expect(team.getByTitle('Test')).toBeEnabled();
  expect(team.getByTitle('Grant access')).toBeEnabled();
  await userEvent.click(screen.getAllByRole('checkbox')[1]);
  expect(screen.getByText('Grant access')).toBeEnabled();
  expect(screen.getByText('Test')).toBeEnabled();
});
