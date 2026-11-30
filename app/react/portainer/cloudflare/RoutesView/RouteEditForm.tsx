import { useState } from 'react';
import { Check, Trash2 } from 'lucide-react';

import { notifySuccess } from '@/portainer/services/notifications';

import { Button, LoadingButton } from '@@/buttons';
import { Input } from '@@/form-components/Input';
import { Checkbox } from '@@/form-components/Checkbox';
import { confirmDelete } from '@@/modals/confirm';

import {
  useDeleteCloudflareRouteMutation,
  useUpdateCloudflareRouteMutation,
} from '../queries';
import { CloudflareRoute } from '../types';

import { isHttpsService } from './utils';

interface Props {
  route: CloudflareRoute;
  onDone(): void;
}

/**
 * Inline editor of a route: change its destination or remove it
 */
export function RouteEditForm({ route, onDone }: Props) {
  const updateMutation = useUpdateCloudflareRouteMutation();
  const deleteMutation = useDeleteCloudflareRouteMutation();
  const [service, setService] = useState(route.Service);
  const [noTLSVerify, setNoTLSVerify] = useState(!!route.NoTLSVerify);
  const changed =
    service.trim() !== route.Service || noTLSVerify !== !!route.NoTLSVerify;

  return (
    <form
      className="space-y-2"
      onSubmit={(e) => {
        e.preventDefault();
        handleSave();
      }}
    >
      <label
        htmlFor={`cf-edit-${route.Hostname}`}
        className="!mb-0 block text-xs font-medium opacity-70"
      >
        Destination
      </label>
      <Input
        id={`cf-edit-${route.Hostname}`}
        value={service}
        onChange={(e) => setService(e.target.value)}
        placeholder="http://container:8080"
        data-cy="cloudflare-flow-edit-service"
      />
      {isHttpsService(service) && (
        <Checkbox
          id={`cf-edit-notls-${route.Hostname}`}
          label="Ignore the destination certificate (self-signed)"
          checked={noTLSVerify}
          onChange={(e) => setNoTLSVerify(e.target.checked)}
          bold={false}
          data-cy="cloudflare-flow-edit-notls"
        />
      )}
      <div className="flex flex-wrap items-center gap-2">
        <LoadingButton
          size="small"
          icon={Check}
          disabled={!changed || !service.trim()}
          isLoading={updateMutation.isLoading}
          loadingText="Saving..."
          data-cy="cloudflare-flow-edit-save"
        >
          Save
        </LoadingButton>
        <Button
          color="default"
          size="small"
          onClick={onDone}
          data-cy="cloudflare-flow-edit-cancel"
        >
          Cancel
        </Button>
        <LoadingButton
          type="button"
          color="dangerlight"
          size="small"
          icon={Trash2}
          className="!ml-auto"
          isLoading={deleteMutation.isLoading}
          loadingText="Removing..."
          onClick={handleDelete}
          data-cy="cloudflare-flow-edit-delete"
        >
          Remove
        </LoadingButton>
      </div>
    </form>
  );

  function handleSave() {
    if (!changed || !service.trim()) {
      return;
    }

    updateMutation.mutate(
      {
        Hostname: route.Hostname,
        Service: service.trim(),
        NoTLSVerify: isHttpsService(service) && noTLSVerify,
      },
      {
        onSuccess() {
          notifySuccess('Route updated', route.Hostname);
          onDone();
        },
      }
    );
  }

  async function handleDelete() {
    const confirmed = await confirmDelete(
      `Remove ${route.Hostname} from the tunnel and delete its DNS record?`
    );
    if (!confirmed) {
      return;
    }

    deleteMutation.mutate(route.Hostname, {
      onSuccess() {
        notifySuccess('Route removed', route.Hostname);
        onDone();
      },
    });
  }
}
