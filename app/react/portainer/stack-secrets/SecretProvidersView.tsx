import { useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound, Pencil, Plus, Plug, ShieldCheck } from 'lucide-react';
import { useMemo, useState } from 'react';

import axios from '@/portainer/services/axios/axios';
import { isAxiosError } from '@/portainer/services/axios/utils/isAxiosError';
import { useCurrentUser } from '@/react/hooks/useUser';

import { PageHeader } from '@@/PageHeader';
import { Datatable } from '@@/datatables';
import { useTableStateWithoutStorage } from '@@/datatables/useTableState';
import { Button } from '@@/buttons';
import { DeleteButton } from '@@/buttons/DeleteButton';

import { ownershipColumn } from './Ownership';
import { Grant, ProviderAccessForm } from './ProviderAccessForm';
import { Provider, ProviderForm, providerTypes } from './ProviderForm';
import { SecretEditor } from './SecretEditor';
import { SecretTableRow, singleSelection } from './SecretTableRow';
import styles from './SecretTables.module.css';

interface Inventory {
  enabled: boolean;
  revision: number;
  configured: Provider[];
  providers: Provider[];
  grants: Grant[];
  fileGrants: Grant[];
}

type Editor =
  | { kind: 'add' }
  | { kind: 'edit' | 'test' | 'grant'; provider: Provider };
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
  const { user, isPureAdmin } = useCurrentUser();
  const client = useQueryClient();
  const { data, isLoading, isError, refetch } = useQuery(
    ['stack-secrets', 'providers', user.Id],
    async () => (await axios.get<Inventory>(`${base}/providers`)).data
  );
  const [editor, setEditor] = useState<Editor & { revision: number }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [message, setMessage] = useState('');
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
  const grants = useMemo(
    () => [
      ...(data?.fileGrants ?? []).map((grant) => ({ grant, managed: false })),
      ...(data?.grants ?? []).map((grant) => ({ grant, managed: true })),
    ],
    [data]
  );

  return (
    <>
      <PageHeader
        id="secrets-header"
        title="Providers"
        breadcrumbs="Providers"
        reload
      />
      {isError && (
        <p className="text-danger mx-4" role="alert">
          Unable to load secret providers.
        </p>
      )}
      {error && (
        <p className="text-danger mx-4" role="alert">
          {error}
        </p>
      )}
      {message && (
        <p className="text-success mx-4" role="status">
          {message}
        </p>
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
                const source = String(
                  new FormData(event.currentTarget).get('source')
                ).trim();
                request('test', 'post', { source });
              }}
            >
              <div className="form-group">
                <label htmlFor="test-source">Secret reference to test</label>
                <input
                  id="test-source"
                  className="form-control"
                  name="source"
                  defaultValue={`secret://${editor.provider.name}/`}
                  required
                  data-cy="providers-test-source"
                />
                <p className="text-muted mt-1 text-xs">
                  Portainer will try to read this secret. Only the result is
                  shown.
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
                <Button
                  icon={Plug}
                  color="secondary"
                  disabled={busy || !provider}
                  onClick={() => edit({ kind: 'test', provider })}
                  data-cy="providers-test"
                >
                  Test
                </Button>
                {data?.enabled && (
                  <Button
                    icon={ShieldCheck}
                    color="secondary"
                    disabled={busy || !provider}
                    onClick={() => edit({ kind: 'grant', provider })}
                    data-cy="providers-grant"
                  >
                    Grant access
                  </Button>
                )}
                {isPureAdmin && data?.enabled && (
                  <>
                    <Button
                      icon={Pencil}
                      color="secondary"
                      disabled={busy || !provider?.managed}
                      onClick={() => edit({ kind: 'edit', provider })}
                      data-cy="providers-edit"
                    >
                      Edit
                    </Button>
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
                  </>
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
              extendTableOptions={singleSelection}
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
              renderTableActions={([item]) =>
                data.enabled && (
                  <DeleteButton
                    disabled={busy || !item?.managed}
                    text="Revoke"
                    confirmMessage={
                      item &&
                      `Revoke future reads of ${item.grant.source} by ${item.grant.service} in stack ${item.grant.stackId}?`
                    }
                    onConfirmed={() =>
                      request('grants', 'delete', { grant: item.grant })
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
                    <code className="block min-w-[9rem] [overflow-wrap:anywhere]">
                      {row.original.grant.source}
                    </code>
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

  function edit(next?: Editor) {
    setEditor(next && data ? { ...next, revision: data.revision } : undefined);
    setError('');
    setMessage('');
  }

  async function request(
    resource: 'providers' | 'test' | 'grants',
    method: 'post' | 'put' | 'delete',
    payload: {
      provider?: Partial<Provider>;
      credential?: string;
      grant?: Grant;
      source?: string;
    }
  ) {
    if (!data || busy) return;
    const source = payload.source ?? payload.grant?.source;
    if (
      source &&
      editor &&
      editor.kind !== 'add' &&
      !source.startsWith(`secret://${editor.provider.name}/`)
    ) {
      setError('Use a reference from the selected provider.');
      return;
    }
    setError('');
    setMessage('');
    setBusy(true);
    try {
      const body =
        resource === 'test'
          ? payload
          : { ...payload, revision: editor?.revision ?? data.revision };
      await axios.request({ method, url: `${base}/${resource}`, data: body });
      edit();
      if (resource === 'test') {
        setMessage('Connection successful. The secret is readable.');
      } else {
        await client.invalidateQueries(['stack-secrets']);
      }
    } catch (err) {
      const status = isAxiosError(err) ? err.response?.status : undefined;
      if (status === 409) {
        edit();
        await refetch();
      }
      setError(
        (status && errors[status]) ||
          'Unable to complete this request. Refresh the list and retry.'
      );
    } finally {
      setBusy(false);
    }
  }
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
