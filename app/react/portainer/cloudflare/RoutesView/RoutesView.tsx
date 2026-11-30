import { useState } from 'react';
import { Cloud, Plus } from 'lucide-react';

import { useContainers } from '@/react/docker/containers/queries/useContainers';
import { useEnvironmentList } from '@/react/portainer/environments/queries';
import { EnvironmentType } from '@/react/portainer/environments/types';

import { PageHeader } from '@@/PageHeader';
import { Widget } from '@@/Widget';
import { TextTip } from '@@/Tip/TextTip';
import { Link } from '@@/Link';
import { Select } from '@@/form-components/Input';
import { Button } from '@@/buttons';

import {
  useCloudflareRoutes,
  useCloudflareSettings,
  useTunnelStatus,
} from '../queries';
import { CloudflareSettings } from '../types';

import { RoutesDiagram } from './RoutesDiagram';
import { CreateRouteForm } from './CreateRouteForm';

const DOCKER_ENVIRONMENT_TYPES = [
  EnvironmentType.Docker,
  EnvironmentType.AgentOnDocker,
  EnvironmentType.EdgeAgentOnDocker,
];

export function RoutesView() {
  const settingsQuery = useCloudflareSettings();

  return (
    <>
      <PageHeader
        title="Cloudflare Tunnel"
        breadcrumbs="Cloudflare Tunnel"
        reload
      />

      <div className="mx-4">
        {settingsQuery.data &&
          (settingsQuery.data.Configured ? (
            <RoutesWidget settings={settingsQuery.data} />
          ) : (
            <Widget>
              <Widget.Body>
                <TextTip color="blue">
                  Configure a integração com a Cloudflare em{' '}
                  <Link
                    to="portainer.settings"
                    params={{ '#': 'cloudflare' }}
                    data-cy="cloudflare-routes-settings-link"
                  >
                    Settings
                  </Link>{' '}
                  para gerenciar as rotas aqui.
                </TextTip>
              </Widget.Body>
            </Widget>
          ))}
      </div>
    </>
  );
}

function RoutesWidget({ settings }: { settings: CloudflareSettings }) {
  const routesQuery = useCloudflareRoutes();
  const tunnelQuery = useTunnelStatus();
  const { environments } = useEnvironmentList({
    types: DOCKER_ENVIRONMENT_TYPES,
  });
  const [selectedEnvironment, setSelectedEnvironment] = useState<number>();
  const environmentId = selectedEnvironment ?? environments[0]?.Id;
  const containersQuery = useContainers(environmentId, {
    all: true,
    enabled: !!environmentId,
  });

  const routes = routesQuery.data ?? [];
  const containers = containersQuery.data ?? [];

  const [isCreating, setIsCreating] = useState(false);
  // with no route yet, the form is the only useful thing on the page
  const showForm = isCreating || (routesQuery.isSuccess && routes.length === 0);

  return (
    <Widget>
      <Widget.Title icon={Cloud} title={`Rotas · ${settings.ZoneName}`}>
        <div className="flex items-center gap-2">
          {environments.length > 1 && (
            <Select
              className="!w-48"
              value={environmentId}
              onChange={(e) => setSelectedEnvironment(Number(e.target.value))}
              options={environments.map((env) => ({
                value: env.Id,
                label: env.Name,
              }))}
              aria-label="Ambiente usado para encontrar os containers"
              data-cy="cloudflare-routes-env-select"
            />
          )}
          {!showForm && (
            <Button
              icon={Plus}
              onClick={() => setIsCreating(true)}
              data-cy="cloudflare-routes-new-button"
            >
              Nova rota
            </Button>
          )}
        </div>
      </Widget.Title>

      <Widget.Body loading={routesQuery.isLoading}>
        {showForm && (
          <div className="mb-4 rounded-lg border border-solid border-[color:var(--border-widget-color)] p-4">
            <h4 className="!mt-0 mb-3 text-sm font-semibold">Nova rota</h4>
            <CreateRouteForm
              settings={settings}
              environmentId={environmentId}
              containers={containers}
              onCreated={() => setIsCreating(false)}
              onCancel={
                routes.length > 0 ? () => setIsCreating(false) : undefined
              }
            />
          </div>
        )}

        {routes.length > 0 && (
          <RoutesDiagram
            routes={routes}
            containers={containers}
            tunnel={tunnelQuery.data}
          />
        )}
      </Widget.Body>
    </Widget>
  );
}
