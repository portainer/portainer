import { FormEvent, useState } from 'react';

import { Button } from '@@/buttons';

import {
  initialPolicy,
  missingOwners,
  Ownership,
  Policy,
  policyPayload,
} from './Ownership';

export const providerTypes = {
  portainer: 'Portainer',
  vault: 'HashiCorp Vault (KV v2)',
  infisical: 'Infisical',
};

export interface Provider {
  accessControl?: Policy;
  name: string;
  type: keyof typeof providerTypes;
  url?: string;
  basePath?: string;
  ca?: string;
  mount?: string;
  clientId?: string;
  projectId?: string;
  environment?: string;
}

interface Props {
  initial?: Provider;
  busy: boolean;
  onSave(provider: Provider, credential?: string): void;
  onCancel(): void;
}

export function ProviderForm({ initial, busy, onSave, onCancel }: Props) {
  const [type, setType] = useState<Provider['type']>(
    initial?.type ?? 'portainer'
  );
  const [policy, setPolicy] = useState(() =>
    initialPolicy(true, initial?.accessControl)
  );
  const vault = type === 'vault';
  return (
    <form onSubmit={submit}>
      <fieldset disabled={busy}>
        <div className="grid gap-x-5 md:grid-cols-2">
          <div className="form-group">
            <label htmlFor="provider-name">Provider name</label>
            <input
              required
              id="provider-name"
              className="form-control"
              name="name"
              defaultValue={initial?.name}
              readOnly={!!initial}
              placeholder="production"
              autoComplete="off"
              maxLength={128}
              data-cy="provider-name"
            />
            <p className="text-muted mt-1 text-xs">
              Used in <code>secret://name/path/key</code>
            </p>
          </div>
          <div className="form-group">
            <label htmlFor="provider-type">Type</label>
            <select
              className="form-control"
              id="provider-type"
              value={type}
              onChange={(e) => setType(e.target.value as Provider['type'])}
              disabled={!!initial}
              data-cy="provider-type"
            >
              {Object.entries(providerTypes).map(([key, label]) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </select>
          </div>
        </div>
        {type === 'portainer' ? (
          <p className="text-muted text-sm">
            This provider uses the configured Portainer encryption key. You can
            add values under Secrets after saving.
          </p>
        ) : (
          <div key={type}>
            {field(
              'url',
              'Server URL',
              vault
                ? 'https://vault.example.com'
                : 'https://infisical.example.com'
            )}
            <div className="grid gap-x-5 md:grid-cols-2">
              {field('basePath', 'Base path (optional)', '/apps', false)}
              {vault ? (
                field('mount', 'KV mount', 'kv')
              ) : (
                <>
                  {field('environment', 'Environment slug', 'prod')}
                  {field('projectId', 'Project ID')}
                  {field('clientId', 'Client ID')}
                </>
              )}
            </div>
            <div className="form-group">
              <label htmlFor="provider-credential">
                {vault ? 'Vault token' : 'Client secret'}
              </label>
              <input
                id="provider-credential"
                name="credential"
                type="password"
                autoComplete="new-password"
                className="form-control"
                required={!initial}
                data-cy="provider-credential"
              />
              <p className="text-muted mt-1 text-xs">
                {initial
                  ? 'Leave blank to keep the current credential. Enter it again if you change the server URL, CA or client ID.'
                  : 'Credentials are encrypted and cannot be viewed after saving.'}
              </p>
            </div>
            <div className="form-group">
              <label htmlFor="provider-ca">
                CA certificate (optional, PEM)
              </label>
              <textarea
                name="ca"
                className="form-control"
                id="provider-ca"
                rows={3}
                defaultValue={initial?.ca}
                data-cy="provider-ca"
              />
            </div>
          </div>
        )}
        <Ownership
          values={policy}
          onChange={setPolicy}
          resource={type === 'portainer' ? 'provider' : 'external provider'}
        />
        <div className="mt-4 flex flex-wrap items-center gap-2">
          <Button
            type="submit"
            disabled={busy || missingOwners(policy)}
            data-cy="provider-save"
          >
            Save provider
          </Button>
          <Button
            type="button"
            color="secondary"
            onClick={onCancel}
            disabled={busy}
            data-cy="provider-cancel"
          >
            Cancel
          </Button>
        </div>
      </fieldset>
    </form>
  );

  function field(
    name: Exclude<keyof Provider, 'accessControl'>,
    label: string,
    placeholder?: string,
    required = true
  ) {
    return (
      <div className="form-group">
        <label htmlFor={`provider-${name}`}>{label}</label>
        <input
          id={`provider-${name}`}
          name={name}
          type={name === 'url' ? 'url' : 'text'}
          className="form-control"
          required={required}
          placeholder={placeholder}
          defaultValue={initial?.[name]}
          autoComplete="off"
          data-cy={`provider-${name}`}
        />
      </div>
    );
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    function text(key: string) {
      return String(data.get(key) ?? '').trim();
    }
    const provider: Provider = {
      name: text('name'),
      type,
      accessControl: policyPayload(policy),
    };
    if (type !== 'portainer') {
      provider.url = text('url');
      provider.ca = text('ca');
      provider.basePath = text('basePath');
      if (vault) provider.mount = text('mount');
      else {
        provider.environment = text('environment');
        provider.projectId = text('projectId');
        provider.clientId = text('clientId');
      }
    }
    onSave(provider, String(data.get('credential') ?? ''));
  }
}
