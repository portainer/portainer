import { FormEvent } from 'react';

import { useStacks } from '@/react/common/stacks/queries/useStacks';
import { StackType } from '@/react/common/stacks/types';

import { Button } from '@@/buttons';

import { Grant } from './useProviderInventory';

interface Props {
  name: string;
  allowSecretPattern: boolean;
  busy: boolean;
  onCancel(): void;
  onGrant(grant: Grant): void;
}

export function ProviderAccessForm({
  name,
  allowSecretPattern,
  busy,
  onCancel,
  onGrant,
}: Props) {
  const { data, isLoading, isError } = useStacks();
  const stacks = data?.filter((s) => s.Type === StackType.DockerCompose) ?? [];
  return (
    <form onSubmit={submit}>
      <fieldset disabled={busy}>
        <div className="grid gap-x-5 md:grid-cols-2">
          <div className="form-group">
            <label htmlFor="access-stack">Compose stack</label>
            <select
              id="access-stack"
              name="stack"
              className="form-control"
              required
              defaultValue=""
              data-cy="provider-stack"
            >
              <option disabled value="">
                {isLoading ? 'Loading stacks…' : 'Select a stack'}
              </option>
              {stacks.map((s) => (
                <option key={s.Id} value={s.Id}>
                  {s.Name} (environment {s.EndpointId}, stack {s.Id})
                </option>
              ))}
            </select>
            {isError && <p role="alert">Unable to load stacks.</p>}
            {!isLoading && !isError && !stacks.length && (
              <p className="text-muted mt-1 text-xs">
                Deploy a Compose stack before granting access.
              </p>
            )}
          </div>
          <div className="form-group">
            <label htmlFor="access-service">Service name</label>
            <input
              id="access-service"
              name="service"
              className="form-control"
              placeholder="backend"
              required
              data-cy="provider-service"
            />
            <p className="text-muted mt-1 text-xs">
              Use the Compose service name, such as web, or a pattern like
              web-*. A single * matches all services in this stack.
            </p>
          </div>
        </div>
        <div className="form-group">
          <label htmlFor="access-reference">Secret reference</label>
          <input
            id="access-reference"
            name="source"
            className="form-control"
            defaultValue={`secret://${name}/`}
            pattern={allowSecretPattern ? undefined : '[^*]+'}
            required
            data-cy="provider-reference"
          />
          <p className="text-muted mt-1 text-xs">
            {allowSecretPattern
              ? `Use * within a path segment. For example, secret://${name}/apps/* grants current and future keys directly under apps.`
              : 'Use an exact reference. Only administrators can grant access to multiple local secrets with *.'}{' '}
            Include any pinned version. Anyone who controls a matching service
            can read the granted secrets.
          </p>
        </div>
        <div className="mt-4 flex flex-wrap items-center gap-2">
          <Button
            type="submit"
            disabled={busy || !stacks.length}
            data-cy="provider-grant-save"
          >
            Grant access
          </Button>
          <Button
            type="button"
            color="secondary"
            disabled={busy}
            onClick={onCancel}
            data-cy="provider-grant-cancel"
          >
            Cancel
          </Button>
        </div>
      </fieldset>
    </form>
  );

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    const stack = stacks.find((s) => s.Id === Number(data.get('stack')));
    if (!stack) return;
    onGrant({
      endpointId: stack.EndpointId,
      stackId: stack.Id,
      service: String(data.get('service')).trim(),
      source: String(data.get('source')).trim(),
    });
  }
}
