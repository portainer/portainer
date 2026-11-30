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
  healthy: { label: 'Conectado', type: 'success' },
  degraded: { label: 'Instável', type: 'warn' },
  down: { label: 'Desconectado', type: 'danger' },
  inactive: { label: 'Aguardando conector', type: 'muted' },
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
    <FormSection title="Conector do túnel" titleSize="sm" className="mb-4">
      <div className="space-y-3">
        <div className="flex items-center gap-2 text-sm">
          <span>
            Túnel <b>{status?.Name ?? '...'}</b>:
          </span>
          {statusInfo && (
            <Badge type={statusInfo.type} data-cy="cloudflare-tunnel-status">
              {statusInfo.label}
            </Badge>
          )}
          {!!status?.Connections && (
            <span className="text-muted text-xs">
              {status.Connections} conexões ativas
            </span>
          )}
        </div>

        {!isHealthy && (
          <TextTip color="blue">
            O túnel precisa de um conector rodando para funcionar. Escolha o
            ambiente e clique em <b>Iniciar conector</b>: o Portainer baixa a
            imagem e cria o container <code>{containerName}</code> sozinho, sem
            precisar de terminal.
          </TextTip>
        )}

        <FormControl
          label="Ambiente Docker"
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
            <TextTip>Nenhum ambiente Docker encontrado.</TextTip>
          )}
        </FormControl>

        <LoadingButton
          type="button"
          color={isHealthy ? 'default' : 'primary'}
          icon={isHealthy ? RefreshCw : Play}
          isLoading={startMutation.isLoading}
          loadingText="Baixando imagem e iniciando..."
          disabled={!environmentId}
          onClick={() => environmentId && handleStart(environmentId, false)}
          data-cy="cloudflare-connector-start-button"
        >
          {isHealthy ? 'Recriar conector' : 'Iniciar conector'}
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
              'Conector iniciado',
              `Container ${result.ContainerName} na rede ${result.Network}. O status muda para Conectado em alguns segundos.`
            );
            return;
          }

          const confirmed = await confirm({
            title: 'Container já existe',
            message: `Já existe um container chamado "${containerName}" neste ambiente. Deseja removê-lo e criar um novo conector para este túnel?`,
            confirmButton: buildConfirmButton('Substituir', 'danger'),
          });
          if (confirmed) {
            handleStart(endpointId, true);
          }
        },
      }
    );
  }
}
