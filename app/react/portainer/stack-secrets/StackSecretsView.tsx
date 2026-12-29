import { useQuery } from '@tanstack/react-query';
import { KeyRound, Plus, RefreshCw, Users } from 'lucide-react';
import { FormEvent, useState } from 'react';

import axios from '@/portainer/services/axios/axios';
import { isAxiosError } from '@/portainer/services/axios/utils/isAxiosError';
import { useCurrentUser } from '@/react/hooks/useUser';

import { PageHeader } from '@@/PageHeader';
import { Datatable } from '@@/datatables';
import { useTableStateWithoutStorage } from '@@/datatables/useTableState';
import { Button, CopyButton } from '@@/buttons';
import { DeleteButton } from '@@/buttons/DeleteButton';

import {
  initialPolicy,
  missingOwners,
  Ownership,
  ownershipColumn,
  Policy,
  policyPayload,
} from './Ownership';
import { SecretEditor } from './SecretEditor';
import { SecretTableRow, singleSelection } from './SecretTableRow';
import styles from './SecretTables.module.css';

interface Secret {
  accessControl?: Policy;
  reference: string;
  version: number;
  updatedAt: number;
}

interface Inventory {
  providers: string[];
  secrets: Secret[];
}

const url = '/stack-secrets';

export function StackSecretsView() {
  const { user, isPureAdmin } = useCurrentUser();
  const [policy, setPolicy] = useState(() => initialPolicy(isPureAdmin));
  const [manageOwnership, setManageOwnership] = useState(false);
  const { data, isLoading, isError, refetch } = useQuery(
    ['stack-secrets', 'values', user.Id],
    async () => (await axios.get<Inventory>(url)).data
  );
  const [editor, setEditor] = useState<Secret | 'create'>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const table = useTableStateWithoutStorage();

  const creating = editor === 'create';
  const showPolicy = creating || manageOwnership;
  return (
    <>
      <PageHeader
        id="secrets-header"
        title="Secrets"
        breadcrumbs="Secrets"
        reload
      />
      {isError && (
        <p className="text-danger mx-4" role="alert">
          Unable to load stack secrets. Refresh the page to retry.
        </p>
      )}
      {error && (
        <p className="text-danger mx-4" role="alert">
          {error}
        </p>
      )}
      {editor && data ? (
        <SecretEditor
          title={
            manageOwnership
              ? 'Change secret ownership'
              : creating
                ? 'Add secret'
                : 'Rotate secret'
          }
          icon={KeyRound}
        >
          <form onSubmit={submit}>
            <fieldset disabled={busy}>
              {editor === 'create' ? (
                <div className="grid gap-x-5 md:grid-cols-2">
                  <div className="form-group">
                    <label htmlFor="secret-provider">Provider</label>
                    <select
                      id="secret-provider"
                      className="form-control"
                      name="provider"
                      data-cy="stackSecrets-provider"
                    >
                      {data.providers.map((name) => (
                        <option key={name}>{name}</option>
                      ))}
                    </select>
                  </div>
                  <div className="form-group">
                    <label htmlFor="secret-path">Path and key</label>
                    <input
                      className="form-control"
                      id="secret-path"
                      name="path"
                      placeholder="apps/DB_PASSWORD"
                      required
                      autoComplete="off"
                      data-cy="stackSecrets-path"
                    />
                  </div>
                </div>
              ) : (
                <p className="break-all">
                  <code>{editor.reference}</code> · Version {editor.version}
                </p>
              )}
              {!manageOwnership && (
                <div className="form-group">
                  <label htmlFor="secret-value">Secret value</label>
                  <input
                    className="form-control"
                    id="secret-value"
                    name="value"
                    type="password"
                    autoComplete="new-password"
                    required
                    data-cy="stackSecrets-value"
                  />
                  <p className="text-muted mt-1 text-xs">
                    You cannot view the value after saving. Use the API for
                    multiline values.
                  </p>
                </div>
              )}
              {showPolicy && (
                <Ownership
                  resource="secret"
                  values={policy}
                  onChange={setPolicy}
                />
              )}
              <div className="mt-4 flex flex-wrap items-center gap-2">
                <Button
                  type="submit"
                  disabled={busy || (showPolicy && missingOwners(policy))}
                  data-cy="stackSecrets-save"
                >
                  {manageOwnership
                    ? 'Save ownership'
                    : creating
                      ? 'Create secret'
                      : 'Save new version'}
                </Button>
                <Button
                  type="button"
                  color="secondary"
                  disabled={busy}
                  onClick={() => edit()}
                  data-cy="stackSecrets-cancel"
                >
                  Cancel
                </Button>
              </div>
            </fieldset>
          </form>
        </SecretEditor>
      ) : (
        <div className={styles.tables}>
          <Datatable<Secret>
            data-cy="stackSecrets-table"
            title="Portainer secrets"
            titleIcon={KeyRound}
            settingsManager={table}
            extendTableOptions={singleSelection}
            renderRow={(row) => <SecretTableRow row={row} />}
            getRowId={(secret) => secret.reference}
            dataset={data?.secrets ?? []}
            isLoading={isLoading}
            emptyContentLabel={
              table.search ? 'No matching secrets.' : 'No secrets stored yet.'
            }
            description={
              data?.providers.length === 0 ? (
                <span className="small text-muted">
                  {isPureAdmin ? (
                    <>
                      Configure a local provider with a separate 32-byte key
                      file and restart Portainer with{' '}
                      <code>--secret-providers</code>.
                    </>
                  ) : (
                    'Ask an administrator for access to a Portainer provider.'
                  )}
                </span>
              ) : (
                <span className="small text-muted">
                  Use the reference in <code>x-portainer-secrets</code> and
                  grant service access under Providers.
                </span>
              )
            }
            renderTableActions={([secret]) =>
              !!data?.providers.length && (
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    icon={Plus}
                    disabled={busy}
                    onClick={() => edit('create')}
                    data-cy="stackSecrets-add"
                  >
                    Add secret
                  </Button>
                  <Button
                    icon={RefreshCw}
                    color="secondary"
                    disabled={busy || !secret}
                    onClick={() => edit(secret)}
                    data-cy="stackSecrets-rotate"
                  >
                    Rotate
                  </Button>
                  {isPureAdmin && (
                    <Button
                      icon={Users}
                      color="secondary"
                      disabled={busy || !secret}
                      onClick={() => edit(secret, true)}
                      data-cy="stackSecrets-ownership"
                    >
                      Change ownership
                    </Button>
                  )}
                  <DeleteButton
                    disabled={busy || !secret}
                    confirmMessage={
                      secret &&
                      `Remove all versions of ${secret.reference}? Containers that require this secret may fail to start.`
                    }
                    onConfirmed={() => change('delete', secret)}
                    data-cy="stackSecrets-remove"
                  />
                  <CopyButton
                    copyText={secret?.reference ?? ''}
                    displayText=""
                    color="secondary"
                    data-cy="stackSecrets-copy"
                  >
                    Copy reference
                  </CopyButton>
                </div>
              )
            }
            columns={[
              {
                header: 'Reference',
                accessorKey: 'reference',
                cell: ({ row: { original: secret } }) => (
                  <code className="block min-w-[9rem] [overflow-wrap:anywhere]">
                    {secret.reference}
                  </code>
                ),
              },
              ownershipColumn<Secret>(),
              { header: 'Version', accessorKey: 'version' },
              {
                header: 'Last updated',
                accessorKey: 'updatedAt',
                cell: ({ row }) =>
                  new Date(row.original.updatedAt * 1000).toLocaleString(),
              },
            ]}
          />
        </div>
      )}
    </>
  );

  function edit(next?: Secret | 'create', ownership = false) {
    setManageOwnership(ownership);
    setPolicy(
      initialPolicy(
        isPureAdmin,
        next && next !== 'create' ? next.accessControl : undefined
      )
    );
    setError('');
    setEditor(next);
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!editor || busy) return;
    if (manageOwnership && editor !== 'create') {
      change('put', editor, undefined, policyPayload(policy));
      return;
    }
    const form = new FormData(event.currentTarget);
    const value = String(form.get('value'));
    if (editor === 'create') {
      const reference = `secret://${form.get('provider')}/${form.get('path')}`;
      change('post', { reference }, value, policyPayload(policy));
    } else {
      change('put', editor, value);
    }
  }

  // Keep write payloads and Axios errors containing them out of the query cache.
  async function change(
    method: 'post' | 'put' | 'delete',
    { reference, version }: { reference: string; version?: number },
    value?: string,
    accessControl?: Policy
  ) {
    setBusy(true);
    setError('');
    try {
      await axios.request({
        method,
        url,
        data: { reference, version, value, accessControl },
      });
      edit();
      await refetch();
    } catch (err) {
      const status = isAxiosError(err) && err.response?.status;
      if (status === 409) {
        edit();
        setError(
          'The secret already exists or its version changed. Check the refreshed list and try again.'
        );
        await refetch();
      } else if (status === 403) {
        setError(
          'Access denied. Check provider and secret ownership or existing service grants.'
        );
      } else if (status === 400) {
        setError(
          'Check ownership, path and key. Use letters, numbers, underscores, dots or hyphens in each segment and a value of 1 to 65536 bytes.'
        );
      } else {
        setError(
          'Unable to update the secret. Refresh the list before trying again.'
        );
      }
    } finally {
      setBusy(false);
    }
  }
}
