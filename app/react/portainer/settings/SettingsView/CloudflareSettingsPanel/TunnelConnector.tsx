import { useState } from 'react';
import { Play, RefreshCw } from 'lucide-react';

import { notifySuccess } from '@/portainer/services/notifications';
import {
  useStartConnectorMutation,
  useTunnelStatus,
} from '@/react/portainer/cloudflare/queries';
import {
  CloudflareSettings,
  TunnelStatusValue,
} from '@/react/portainer/cloudflare/types';
import { useEnvironmentList } from '@/react/portainer/environments/queries';
import { EnvironmentType } from '@/react/portainer/environments/types';

import { Badge, BadgeType } from '@@/Badge';
import { FormSection } from '@@/form-components/FormSection';
import { FormControl } from '@@/form-components/FormControl';
import { Select } from '@@/form-components/Input';
import { LoadingButton } from '@@/buttons';
import { TextTip } from '@@/Tip/TextTip';
import { confirm } from '@@/modals/confirm';
import { buildConfirmButton } from '@@/modals/utils';

const DOCKER_ENVIRONMENT_TYPES = [
  EnvironmentType.Docker,
  EnvironmentType.AgentOnDocker,
  EnvironmentType.EdgeAgentOnDocker,
];

const STATUS_LABELS: Record<
  TunnelStatusValue,
  { label: string; type: BadgeType }
> = {
  healthy: { label: 'Connected', type: 'success' },
  degraded: { label: 'Degraded', type: 'warn' },
  down: { label: 'Down', type: 'danger' },
  inactive: { label: 'Waiting for connector', type: 'muted' },
};

export function TunnelConnector({
  settings,
}: {
  settings: CloudflareSettings;
}) {
  const statusQuery = useTunnelStatus();
  const startMutation = useStartConnectorMutation();
  const { environments, isLoading } = useEnvironmentList({
    types: DOCKER_ENVIRONMENT_TYPES,
  });
  const [selected, setSelected] = useState<number>();

  const environmentId = selected ?? environments[0]?.Id;
  const status = statusQuery.data;
  const statusInfo = status ? STATUS_LABELS[status.Status] : undefined;
  const isHealthy = status?.Status === 'healthy';
  const containerName = settings.CloudflaredContainer;

  return (
    <FormSection title="Tunnel connector" titleSize="sm" className="mb-4">
      <div className="space-y-3">
        <div className="flex items-center gap-2 text-sm">
          <span>
            Tunnel <b>{status?.Name ?? '...'}</b>:
          </span>
          {statusInfo && (
            <Badge type={statusInfo.type} data-cy="cloudflare-tunnel-status">
              {statusInfo.label}
            </Badge>
          )}
          {!!status?.Connections && (
            <span className="text-muted text-xs">
              {status.Connections} active connections
            </span>
          )}
        </div>

        {!isHealthy && (
          <TextTip color="blue">
            The tunnel needs a running connector. Pick the environment and click{' '}
            <b>Start connector</b>: Portainer pulls the image and creates the{' '}
            <code>{containerName}</code> container for you.
          </TextTip>
        )}

        <FormControl
          label="Docker environment"
          inputId="cloudflare_connector_env"
          isLoading={isLoading}
        >
          {environments.length > 0 ? (
            <Select
              id="cloudflare_connector_env"
              value={environmentId}
              onChange={(e) => setSelected(Number(e.target.value))}
              options={environments.map((env) => ({
                value: env.Id,
                label: env.Name,
              }))}
              data-cy="cloudflare-connector-env-select"
            />
          ) : (
            <TextTip>No Docker environment found.</TextTip>
          )}
        </FormControl>

        <LoadingButton
          type="button"
          color={isHealthy ? 'default' : 'primary'}
          icon={isHealthy ? RefreshCw : Play}
          isLoading={startMutation.isLoading}
          loadingText="Pulling image and starting..."
          disabled={!environmentId}
          onClick={() => environmentId && handleStart(environmentId, false)}
          data-cy="cloudflare-connector-start-button"
        >
          {isHealthy ? 'Recreate connector' : 'Start connector'}
        </LoadingButton>
      </div>
    </FormSection>
  );

  function handleStart(endpointId: number, replace: boolean) {
    startMutation.mutate(
      { EndpointID: endpointId, Replace: replace },
      {
        async onSuccess(result) {
          if (result.status === 'started') {
            notifySuccess(
              'Connector started',
              `Container ${result.ContainerName} on network ${result.Network}. The status switches to Connected in a few seconds.`
            );
            return;
          }

          const confirmed = await confirm({
            title: 'Container already exists',
            message: `A container named "${containerName}" already exists on this environment. Remove it and create a new connector for this tunnel?`,
            confirmButton: buildConfirmButton('Replace', 'danger'),
          });
          if (confirmed) {
            handleStart(endpointId, true);
          }
        },
      }
    );
  }
}
