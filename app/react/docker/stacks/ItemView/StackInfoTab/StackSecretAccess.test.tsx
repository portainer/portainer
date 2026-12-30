import { render, screen } from '@testing-library/react';
import { http, HttpResponse } from 'msw';

import { server } from '@/setup-tests/server';
import { withUserProvider } from '@/react/test-utils/withUserProvider';
import { withTestQueryProvider } from '@/react/test-utils/withTestQuery';

import { StackSecretAccess } from './StackSecretAccess';

test('shows only visible grants for this environment and stack without editing actions', async () => {
  const grant = {
    endpointId: 7,
    stackId: 42,
    service: 'web-*',
    source: 'secret://inf/apps/*',
  };
  server.use(
    http.get('/api/stack-secrets/providers', () =>
      HttpResponse.json({
        configured: [{ name: 'inf', type: 'infisical' }],
        providers: [],
        grants: [grant, { ...grant, stackId: 57, service: 'other-stack' }],
        fileGrants: [
          { ...grant, service: 'worker' },
          { ...grant, endpointId: 9, service: 'other-environment' },
        ],
      })
    )
  );
  const Wrapped = withTestQueryProvider(withUserProvider(StackSecretAccess));
  render(<Wrapped environmentId={7} stackId={42} />);
  expect(await screen.findByText('web-*')).toBeVisible();
  expect(screen.getByText('worker')).toBeVisible();
  expect(screen.getByText('Server configuration')).toBeVisible();
  expect(screen.getAllByText(grant.source)).toHaveLength(2);
  expect(screen.queryByText(/other-/)).toBeNull();
  expect(screen.queryByRole('checkbox')).toBeNull();
  expect(screen.queryByText('Revoke')).toBeNull();
});
