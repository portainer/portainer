import { useState } from 'react';
import clsx from 'clsx';
import {
  ArrowRight,
  Box,
  Cloud,
  ExternalLink,
  Globe,
  Link2,
  Pencil,
} from 'lucide-react';

import { ContainerListViewModel } from '@/react/docker/containers/types';

import { CloudflareRoute, TunnelStatus } from '../types';

import { resolveTarget, targetHealth, TargetHealth } from './utils';
import { RouteEditForm } from './RouteEditForm';

const HEALTH_DOT: Record<TargetHealth, string> = {
  up: 'bg-success-7',
  down: 'bg-error-7',
  unknown: 'bg-gray-6',
};

const HEALTH_LABEL: Record<TargetHealth, string> = {
  up: 'Container rodando',
  down: 'Container parado',
  unknown: 'Serviço personalizado ou fora deste ambiente',
};

const TUNNEL_LABELS: Record<TunnelStatus['Status'], string> = {
  healthy: 'Conectado',
  degraded: 'Instável',
  down: 'Desconectado',
  inactive: 'Aguardando conector',
};

interface Props {
  routes: CloudflareRoute[];
  containers: ContainerListViewModel[];
  tunnel?: TunnelStatus;
}

/**
 * Compact flow of every published hostname: hostname → tunnel → destination.
 * Clicking a row opens an inline editor.
 */
export function RoutesDiagram({ routes, containers, tunnel }: Props) {
  const [editing, setEditing] = useState<string>();

  if (routes.length === 0) {
    return (
      <p className="text-muted !mb-0 text-sm">
        Nenhum endereço publicado ainda. Crie uma rota abaixo para ver o fluxo
        aqui.
      </p>
    );
  }

  const tunnelHealthy = tunnel?.Status === 'healthy';

  return (
    <div className="space-y-3">
      <div className="text-muted flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
        <span className="inline-flex items-center gap-1.5">
          <Cloud className="h-3.5 w-3.5" />
          Túnel{' '}
          <b className="text-[color:var(--text-body-color)]">
            {tunnel?.Name ?? '...'}
          </b>
        </span>
        <span className="inline-flex items-center gap-1.5">
          <span
            className={clsx(
              'inline-block h-1.5 w-1.5 rounded-full',
              tunnelHealthy ? 'bg-success-7' : 'bg-error-7'
            )}
          />
          {tunnel ? TUNNEL_LABELS[tunnel.Status] : 'carregando...'}
        </span>
        <span>
          {routes.length} {routes.length === 1 ? 'rota' : 'rotas'}
        </span>
        <span className="opacity-70">Clique numa rota para editar</span>
      </div>

      <ul className="!m-0 list-none space-y-1.5 !p-0">
        {routes.map((route) => (
          <FlowRow
            key={route.Hostname}
            route={route}
            containers={containers}
            isEditing={editing === route.Hostname}
            onToggle={() =>
              setEditing((current) =>
                current === route.Hostname ? undefined : route.Hostname
              )
            }
            onDone={() => setEditing(undefined)}
          />
        ))}
      </ul>

      <div className="text-muted flex flex-wrap gap-x-4 gap-y-1 text-xs">
        {(Object.keys(HEALTH_DOT) as TargetHealth[]).map((health) => (
          <span key={health} className="inline-flex items-center gap-1.5">
            <span
              className={clsx(
                'inline-block h-1.5 w-1.5 rounded-full',
                HEALTH_DOT[health]
              )}
            />
            {HEALTH_LABEL[health]}
          </span>
        ))}
      </div>
    </div>
  );
}

function FlowRow({
  route,
  containers,
  isEditing,
  onToggle,
  onDone,
}: {
  route: CloudflareRoute;
  containers: ContainerListViewModel[];
  isEditing: boolean;
  onToggle(): void;
  onDone(): void;
}) {
  const target = resolveTarget(route, containers);
  const health = targetHealth(target);
  const TargetIcon = target.kind === 'container' ? Box : Link2;

  return (
    <li
      className={clsx(
        'group rounded-lg border border-solid transition-colors',
        isEditing
          ? 'border-blue-8'
          : 'border-[color:var(--border-widget-color)] hover:border-blue-8'
      )}
    >
      <div className="flex items-center">
        <button
          type="button"
          onClick={onToggle}
          aria-expanded={isEditing}
          title={`${route.Hostname} → ${route.Service}`}
          className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-3 border-0 bg-transparent px-3 py-2 text-left"
          data-cy={`cloudflare-flow-row-${route.Hostname}`}
        >
          <span className="flex min-w-0 items-center gap-2">
            <Globe className="h-4 w-4 flex-none opacity-60" />
            <span className="truncate text-sm font-medium">
              {route.Hostname}
            </span>
          </span>

          <span className="flex items-center text-blue-8" aria-hidden="true">
            <span className="h-px w-4 bg-current opacity-50 sm:w-10" />
            <Cloud className="mx-1 h-3.5 w-3.5" />
            <span className="h-px w-4 bg-current opacity-50 sm:w-10" />
            <ArrowRight className="-ml-1 h-3.5 w-3.5" />
          </span>

          <span className="flex min-w-0 items-center gap-2">
            <span
              className={clsx(
                'inline-block h-2 w-2 flex-none rounded-full',
                HEALTH_DOT[health]
              )}
              title={HEALTH_LABEL[health]}
            />
            <TargetIcon className="h-4 w-4 flex-none opacity-60" />
            <span className="min-w-0">
              <span className="block truncate text-sm">
                {target.kind === 'container' ? target.name : 'Personalizado'}
              </span>
              <span className="text-muted block truncate text-xs">
                {route.Service}
              </span>
            </span>
          </span>
        </button>

        <span className="flex flex-none items-center gap-1 pr-2">
          <Pencil
            className={clsx(
              'h-3.5 w-3.5 transition-opacity',
              isEditing ? 'opacity-80' : 'opacity-0 group-hover:opacity-60'
            )}
            aria-hidden="true"
          />
          <a
            href={`https://${route.Hostname}`}
            target="_blank"
            rel="noopener noreferrer"
            className="rounded p-1 opacity-60 hover:opacity-100"
            title={`Abrir https://${route.Hostname}`}
            aria-label={`Abrir ${route.Hostname}`}
          >
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        </span>
      </div>

      {isEditing && (
        <div className="border-0 border-t border-solid border-[color:var(--border-widget-color)] px-3 py-3">
          <RouteEditForm route={route} onDone={onDone} />
        </div>
      )}
    </li>
  );
}
