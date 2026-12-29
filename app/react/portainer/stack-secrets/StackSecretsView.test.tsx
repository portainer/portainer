import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';

import { server } from '@/setup-tests/server';
import { mockClipboard } from '@/react/test-utils/clipboard';
import { withUserProvider } from '@/react/test-utils/withUserProvider';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';

import { StackSecretsView } from './StackSecretsView';

vi.mock('@/react/portainer/access-control/EditDetails/useLoadState', () => ({
  useLoadState: () => ({ users: [], teams: [], isLoading: false }),
}));
vi.mock('@@/PageHeader', () => ({ PageHeader: () => null }));
vi.mock('@@/modals/confirm', () => ({ confirmDelete: async () => true }));

const url = '/api/stack-secrets';
const reference = 'secret://local/apps/password';

function renderView() {
  const Wrapped = withTestQueryProvider(withUserProvider(StackSecretsView));
  render(<Wrapped />);
  return userEvent.setup();
}

test('explains how to enable a local provider', async () => {
  server.use(
    http.get(url, () => HttpResponse.json({ providers: [], secrets: [] }))
  );
  renderView();
  expect(await screen.findByText('--secret-providers')).toBeVisible();
  expect(screen.queryByText('Add secret')).toBeNull();
});

test('creates, rotates and removes secrets without displaying stored values', async () => {
  const writes: unknown[] = [];
  let version = 0;
  server.use(
    http.get(url, () =>
      HttpResponse.json({
        providers: ['local'],
        secrets: version ? [{ reference, version, updatedAt: 123 }] : [],
      })
    ),
    http.post(url, async ({ request }) => {
      writes.push(await request.json());
      version = 1;
      return HttpResponse.json({ reference, version });
    }),
    http.put(url, async ({ request }) => {
      writes.push(await request.json());
      version = 2;
      return HttpResponse.json({ reference, version });
    }),
    http.delete(url, async ({ request }) => {
      writes.push(await request.json());
      version = 0;
      return new HttpResponse(null, { status: 204 });
    })
  );
  const user = renderView();
  await user.click(await screen.findByText('Add secret'));
  expect(screen.queryByRole('table')).toBeNull();
  await user.type(screen.getByLabelText('Path and key'), 'apps/password');
  const input = screen.getByLabelText('Secret value');
  expect(input).toHaveAttribute('type', 'password');
  await user.type(input, 'private');
  await user.click(screen.getByText('Create secret'));
  expect(await screen.findByText(reference)).toBeVisible();
  expect(
    screen.getByRole('table', { name: 'Portainer secrets table' })
  ).toBeVisible();
  expect(screen.queryByDisplayValue('private')).toBeNull();
  const { writeText } = mockClipboard();
  const copy = screen.getByText('Copy reference');
  expect(copy).toBeDisabled();
  expect(screen.getByText('Rotate')).toBeDisabled();
  expect(screen.getByText('Remove')).toBeDisabled();
  expect(screen.getByRole('table').querySelector('tbody button')).toBeNull();
  await user.click(screen.getByRole('checkbox', { name: 'Select row' }));
  await user.click(copy);
  expect(writeText).toHaveBeenCalledWith(reference);
  await user.click(screen.getByText('Rotate'));
  const next = screen.getByLabelText('Secret value');
  expect(next).toHaveValue('');
  await user.type(next, 'changed');
  await user.click(screen.getByText('Save new version'));
  expect(await screen.findByText('2')).toBeVisible();
  await user.click(screen.getByRole('checkbox', { name: 'Select row' }));
  await user.click(screen.getByText('Remove'));
  expect(await screen.findByText('No secrets stored yet.')).toBeVisible();
  expect(writes).toEqual([
    {
      reference,
      value: 'private',
      accessControl: { ownership: 'administrators' },
    },
    { reference, version: 1, value: 'changed' },
    { reference, version: 2 },
  ]);
});

test('clears the editor and refreshes stale metadata on a version conflict', async () => {
  let version = 1;
  server.use(
    http.get(url, () =>
      HttpResponse.json({
        providers: ['local'],
        secrets: [{ reference, version, updatedAt: 123 }],
      })
    ),
    http.put(url, () => {
      version = 2;
      return HttpResponse.json(
        { message: 'private error details' },
        { status: 409 }
      );
    })
  );
  const user = renderView();
  await user.click(await screen.findByRole('checkbox', { name: 'Select row' }));
  await user.click(screen.getByText('Rotate'));
  await user.type(screen.getByLabelText('Secret value'), 'private');
  await user.click(screen.getByText('Save new version'));
  expect(await screen.findByRole('alert')).toHaveTextContent('version changed');
  await waitFor(() => expect(screen.getByText('2')).toBeVisible());
  expect(screen.queryByLabelText('Secret value')).toBeNull();
  expect(screen.queryByText(/private/)).toBeNull();
});

test('saves ownership separately from the secret value and version', async () => {
  let saved: unknown;
  server.use(
    http.get(url, () =>
      HttpResponse.json({
        providers: ['local'],
        secrets: [{ reference, version: 4, updatedAt: 123 }],
      })
    ),
    http.put(url, async ({ request }) => {
      saved = await request.json();
      return HttpResponse.json({ reference, version: 4 });
    })
  );
  const user = renderView();
  await user.click(await screen.findByRole('checkbox', { name: 'Select row' }));
  await user.click(screen.getByText('Change ownership'));
  expect(screen.queryByLabelText('Secret value')).toBeNull();
  await user.click(await screen.findByText('Public'));
  await user.click(screen.getByText('Save ownership'));
  await screen.findByText(reference);
  expect(saved).toEqual({
    reference,
    version: 4,
    accessControl: { ownership: 'public' },
  });
});

test('standard users create private secrets without administrative controls', async () => {
  let saved: unknown;
  server.use(
    http.get(url, () =>
      HttpResponse.json({ providers: ['local'], secrets: [] })
    ),
    http.post(url, async ({ request }) => {
      saved = await request.json();
      return HttpResponse.json({ reference, version: 1 });
    })
  );
  const Wrapped = withTestQueryProvider(
    withUserProvider(StackSecretsView, {
      Id: 3,
      Role: 2,
      Username: 'alice',
      EndpointAuthorizations: [],
      UseCache: false,
      ThemeSettings: { color: 'auto' },
    })
  );
  render(<Wrapped />);
  const user = userEvent.setup();
  await user.click(await screen.findByText('Add secret'));
  expect(await screen.findByText('Private')).toBeVisible();
  expect(screen.queryByText('Public')).toBeNull();
  await user.type(screen.getByLabelText('Path and key'), 'apps/password');
  await user.type(screen.getByLabelText('Secret value'), 'test');
  await user.click(screen.getByText('Create secret'));
  await screen.findByText('Add secret');
  expect(saved).toEqual({
    reference,
    value: 'test',
    accessControl: { ownership: 'private' },
  });
  expect(screen.queryByText('Change ownership')).toBeNull();
});
