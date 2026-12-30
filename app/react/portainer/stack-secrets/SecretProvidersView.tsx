import { useQueryClient } from '@tanstack/react-query';
import { KeyRound, Pencil, Plus, Plug, ShieldCheck } from 'lucide-react';
import { useMemo, useState } from 'react';

import axios from '@/portainer/services/axios/axios';
import { isAxiosError } from '@/portainer/services/axios/utils/isAxiosError';
import { notifyError, notifySuccess } from '@/portainer/services/notifications';
import { useCurrentUser } from '@/react/hooks/useUser';

import { Alert } from '@@/Alert';
import { PageHeader } from '@@/PageHeader';
import { Datatable } from '@@/datatables';
import { useTableStateWithoutStorage } from '@@/datatables/useTableState';
import { Button } from '@@/buttons';
import { DeleteButton } from '@@/buttons/DeleteButton';
import { InputGroup } from '@@/form-components/InputGroup';

import { ownershipColumn } from './Ownership';
import { ProviderAccessForm } from './ProviderAccessForm';
import { Provider, ProviderForm, providerTypes } from './ProviderForm';
import { SecretEditor } from './SecretEditor';
import { SecretReference } from './SecretReference';
import {
  Grant,
  serviceGrants,
  useProviderInventory,
} from './useProviderInventory';
import { SecretTableRow, singleSelection } from './SecretTableRow';
import styles from './SecretTables.module.css';

const providerActions = {
  edit: { label: 'Edit', icon: Pencil },
  test: { label: 'Test', icon: Plug },
  grant: { label: 'Grant access', icon: ShieldCheck },
};

type ProviderAction = keyof typeof providerActions;
type Editor = { kind: 'add' } | { kind: ProviderAction; provider: Provider };
const base = '/stack-secrets';
const errors: Record<number, string> = {
  400: 'Check the provider name, HTTPS settings, credentials and secret reference.',
  403: 'Access denied. Check provider and secret ownership, credentials and stack access.',
  404: 'Secret not found. Check the path, key and version.',
  409: 'Configuration changed or already exists. Review the refreshed list and try again.',
  422: 'Remove this provider’s grants and stored secrets first.',
  502: 'Unable to read from the provider. Check the server URL, TLS certificate and credentials.',
};

export function SecretProvidersView() {
  const { isPureAdmin } = useCurrentUser();
  const client = useQueryClient();
  const { data, isLoading, isError, refetch } = useProviderInventory();
  const [editor, setEditor] = useState<Editor & { revision: number }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const providerTable = useTableStateWithoutStorage();
  const accessTable = useTableStateWithoutStorage();
  const providers = useMemo(
    () => [
      ...(data?.configured ?? []).map((provider) => ({
        ...provider,
        managed: false,
      })),
      ...(data?.providers ?? []).map((provider) => ({
        ...provider,
        managed: true,
      })),
    ],
    [data]
  );
  const grants = useMemo(() => serviceGrants(data), [data]);

  return (
    <>
      <PageHeader
        id="secrets-header"
        title="Providers"
        breadcrumbs="Providers"
        reload
      />
      {isError && (
        <Alert color="error" className="mb-4">
          Unable to load secret providers.
        </Alert>
      )}
      {error && (
        <Alert color="error" className="mb-4">
          {error}
        </Alert>
      )}
      {editor ? (
        <SecretEditor
          title={editorTitle(editor)}
          icon={editor.kind === 'grant' ? ShieldCheck : KeyRound}
        >
          {(editor.kind === 'add' || editor.kind === 'edit') && (
            <ProviderForm
              initial={editor.kind === 'edit' ? editor.provider : undefined}
              busy={busy}
              onCancel={() => edit()}
              onSave={(provider, credential) =>
                request('providers', editor.kind === 'add' ? 'post' : 'put', {
                  provider,
                  credential,
                })
              }
            />
          )}
          {editor.kind === 'test' && (
            <form
              onSubmit={(event) => {
                event.preventDefault();
                const path = String(
                  new FormData(event.currentTarget).get('path')
                )
                  .trim()
                  .replace(/^\/+/, '');
                if (!path || path.includes('://')) {
                  notifyError(
                    'Provider test failed',
                    undefined,
                    'Enter only the relative path and secret name.'
                  );
                  return;
                }
                // Vault and Infisical prepend the configured base path on read.
                request('test', 'post', {
                  source: `secret://${editor.provider.name}/${path}`,
                });
              }}
            >
              <div className="form-group">
                <label htmlFor="test-source">Secret reference to test</label>
                <InputGroup>
                  <InputGroup.Addon id="test-prefix">
                    <span className="inline-block w-max max-w-[min(40vw,24rem)] whitespace-normal text-left [overflow-wrap:anywhere]">
                      {testPrefix(editor.provider)}
                    </span>
                  </InputGroup.Addon>
                  <InputGroup.Input
                    id="test-source"
                    name="path"
                    placeholder="apps/DB_PASSWORD"
                    aria-describedby="test-prefix test-path-hint"
                    autoComplete="off"
                    spellCheck={false}
                    disabled={busy}
                    required
                    data-cy="providers-test-source"
                  />
                </InputGroup>
                <p id="test-path-hint" className="text-muted mt-1 text-xs">
                  Enter only the relative path and secret name. The test checks
                  read access without displaying the value.
                </p>
              </div>
              <div className="mt-4 flex flex-wrap items-center gap-2">
                <Button
                  type="submit"
                  disabled={busy}
                  data-cy="providers-test-run"
                >
                  Test connection
                </Button>
                <Button
                  type="button"
                  color="secondary"
                  disabled={busy}
                  onClick={() => edit()}
                  data-cy="providers-test-cancel"
                >
                  Cancel
                </Button>
              </div>
            </form>
          )}
          {editor.kind === 'grant' && (
            <ProviderAccessForm
              name={editor.provider.name}
              allowSecretPattern={
                isPureAdmin || editor.provider.type !== 'portainer'
              }
              busy={busy}
              onCancel={() => edit()}
              onGrant={(grant) => request('grants', 'post', { grant })}
            />
          )}
        </SecretEditor>
      ) : (
        <div className={styles.tables}>
          <Datatable
            settingsManager={providerTable}
            extendTableOptions={singleSelection}
            renderRow={(row) => <SecretTableRow row={row} />}
            dataset={providers}
            getRowId={(p) => p.name}
            isLoading={isLoading}
            title="Secret providers"
            titleIcon={KeyRound}
            emptyContentLabel={
              providerTable.search
                ? 'No matching providers.'
                : 'No providers available.'
            }
            data-cy="providers-table"
            description={
              data &&
              isPureAdmin &&
              !data.enabled && (
                <span className="small text-muted">
                  To manage providers here, configure a Portainer provider named{' '}
                  <code>local</code> with a separate 32-byte encryption key in{' '}
                  <code>--secret-providers</code>.
                </span>
              )
            }
            renderTableActions={([provider]) => (
              <div className="flex flex-wrap items-center gap-2">
                {isPureAdmin && data?.enabled && (
                  <Button
                    icon={Plus}
                    disabled={busy}
                    onClick={() => edit({ kind: 'add' })}
                    data-cy="providers-add"
                  >
                    Add provider
                  </Button>
                )}
                {providerAction('test', provider)}
                {providerAction('grant', provider)}
                {providerAction('edit', provider)}
                {isPureAdmin && data?.enabled && (
                  <DeleteButton
                    disabled={busy || !provider?.managed}
                    confirmMessage={`Remove provider ${provider?.name} from Portainer?`}
                    onConfirmed={() =>
                      request('providers', 'delete', {
                        provider: { name: provider.name },
                      })
                    }
                    data-cy="providers-delete"
                  />
                )}
              </div>
            )}
            columns={[
              {
                header: 'Name',
                accessorKey: 'name',
                cell: ({ row: { original: p } }) => (
                  <div className="min-w-[10rem]">
                    <strong>{p.name}</strong>
                    {p.url && <div className="text-muted text-xs">{p.url}</div>}
                  </div>
                ),
              },
              {
                header: 'Type',
                id: 'type',
                accessorFn: (p) => providerTypes[p.type],
              },
              {
                header: 'Base path',
                accessorKey: 'basePath',
                cell: ({ row }) => <div>{row.original.basePath || '—'}</div>,
              },
              {
                header: 'Quick Actions',
                id: 'actions',
                cell: ({ row: { original: provider } }) => (
                  <div className="inline-flex items-center gap-1">
                    {providerAction('edit', provider, true)}
                    {providerAction('test', provider, true)}
                    {providerAction('grant', provider, true)}
                  </div>
                ),
              },
              ownershipColumn<Provider>(),
              {
                header: 'Managed by',
                id: 'origin',
                accessorFn: (p) =>
                  p.managed ? 'Portainer' : 'Server configuration',
              },
            ]}
          />
          {data && (
            <Datatable
              settingsManager={accessTable}
              renderRow={(row) => <SecretTableRow row={row} />}
              isRowSelectable={(row) => row.original.managed}
              title="Service access"
              titleIcon={ShieldCheck}
              dataset={grants}
              getRowId={(item) => JSON.stringify(item)}
              data-cy="grants-table"
              emptyContentLabel={
                accessTable.search
                  ? 'No matching grants.'
                  : 'No service has access yet. Select a provider and choose Grant access to get started.'
              }
              renderTableActions={(items) =>
                data.enabled && (
                  <DeleteButton
                    disabled={
                      busy ||
                      !items.length ||
                      items.some((item) => !item.managed)
                    }
                    text={
                      items.length > 1 ? `Revoke (${items.length})` : 'Revoke'
                    }
                    confirmMessage={
                      items.length === 1
                        ? `Revoke access to ${items[0].grant.source} for ${items[0].grant.service} in stack ${items[0].grant.stackId}?`
                        : `Revoke all ${items.length} selected service grants? Running processes keep secrets already received.`
                    }
                    onConfirmed={() =>
                      request(
                        'grants',
                        'delete',
                        items.length === 1
                          ? { grant: items[0].grant }
                          : { grants: items.map((item) => item.grant) }
                      )
                    }
                    data-cy="providers-revoke"
                  />
                )
              }
              columns={[
                {
                  header: 'Reference',
                  id: 'source',
                  accessorFn: (item) => item.grant.source,
                  cell: ({ row }) => (
                    <SecretReference reference={row.original.grant.source} />
                  ),
                },
                {
                  header: 'Environment ID',
                  id: 'endpointId',
                  accessorFn: (item) => item.grant.endpointId,
                },
                {
                  header: 'Stack ID',
                  id: 'stackId',
                  accessorFn: (item) => item.grant.stackId,
                },
                {
                  header: 'Service',
                  id: 'service',
                  accessorFn: (item) => item.grant.service,
                },
                {
                  header: 'Managed by',
                  id: 'origin',
                  accessorFn: (item) =>
                    item.managed ? 'Portainer' : 'Server configuration',
                },
              ]}
            />
          )}
        </div>
      )}
    </>
  );

  function providerAction(
    kind: ProviderAction,
    provider: (Provider & { managed: boolean }) | undefined,
    quick = false
  ) {
    if (kind !== 'test' && !data?.enabled) return null;
    if (kind === 'edit' && !isPureAdmin) return null;
    const available = provider && (kind !== 'edit' || provider.managed);
    if (quick && !available) return null;

    const { label, icon } = providerActions[kind];
    return (
      <Button
        icon={icon}
        color={quick ? 'link' : 'secondary'}
        className={quick ? '!ml-0 !p-1' : undefined}
        title={quick ? label : undefined}
        aria-label={quick ? `${label} – ${provider?.name}` : undefined}
        disabled={busy || !available}
        onClick={() => provider && edit({ kind, provider })}
        data-cy={
          quick ? `providers-${kind}-${provider?.name}` : `providers-${kind}`
        }
      >
        {!quick && label}
      </Button>
    );
  }

  function edit(next?: Editor) {
    setEditor(next && data ? { ...next, revision: data.revision } : undefined);
    setError('');
  }

  async function request(
    resource: 'providers' | 'test' | 'grants',
    method: 'post' | 'put' | 'delete',
    payload: {
      provider?: Partial<Provider>;
      credential?: string;
      grant?: Grant;
      grants?: Grant[];
      source?: string;
    }
  ) {
    if (!data || busy) return;
    function reportError(message: string) {
      if (resource === 'test') {
        // Keep the request and raw provider response out of notification history.
        notifyError('Provider test failed', undefined, message);
      } else {
        setError(message);
      }
    }

    const source = payload.grant?.source;
    if (
      source &&
      editor &&
      editor.kind !== 'add' &&
      !source.startsWith(`secret://${editor.provider.name}/`)
    ) {
      reportError('Use a reference from the selected provider.');
      return;
    }
    setError('');
    setBusy(true);
    try {
      const body =
        resource === 'test'
          ? payload
          : { ...payload, revision: editor?.revision ?? data.revision };
      await axios.request({ method, url: `${base}/${resource}`, data: body });
      edit();
      if (resource === 'test') {
        notifySuccess('Provider test successful', 'The secret is readable.');
      } else {
        await client.invalidateQueries(['stack-secrets']);
      }
    } catch (err) {
      const status = isAxiosError(err) ? err.response?.status : undefined;
      if (resource !== 'test' && status === 409) {
        edit();
        await refetch();
      }
      reportError(
        (status && errors[status]) ||
          'Unable to complete this request. Refresh the list and retry.'
      );
    } finally {
      setBusy(false);
    }
  }
}

function testPrefix(provider: Provider) {
  const segments = provider.basePath?.split('/').filter(Boolean) ?? [];
  return `secret://${[provider.name, ...segments].join('/')}/`;
}

function editorTitle(editor: Editor) {
  switch (editor.kind) {
    case 'add':
      return 'Add provider';
    case 'edit':
      return 'Edit provider';
    case 'test':
      return `Test connection to ${editor.provider.name}`;
    case 'grant':
      return `Grant access to a secret from ${editor.provider.name}`;
  }
}
