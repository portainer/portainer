import {
  ContainerListViewModel,
  ContainerStatus,
} from '@/react/docker/containers/types';
import { getServiceHost } from '@/react/docker/containers/ItemView/CloudflareSection/utils';

import { CloudflareRoute } from '../types';

export type RouteTarget =
  | { kind: 'container'; container: ContainerListViewModel; name: string }
  | { kind: 'external' };

export type TargetHealth = 'up' | 'down' | 'unknown';

/**
 * Finds the container a route points to, by matching the service host with
 * the container names of the selected environment.
 */
export function resolveTarget(
  route: CloudflareRoute,
  containers: ContainerListViewModel[]
): RouteTarget {
  const host = getServiceHost(route.Service);
  if (!host) {
    return { kind: 'external' };
  }

  const container = containers.find((c) =>
    c.Names.some((name) => name.toLowerCase() === host)
  );

  return container
    ? { kind: 'container', container, name: host }
    : { kind: 'external' };
}

export function targetHealth(target: RouteTarget): TargetHealth {
  if (target.kind !== 'container') {
    return 'unknown';
  }

  return [
    ContainerStatus.Running,
    ContainerStatus.Healthy,
    ContainerStatus.Starting,
  ].includes(target.container.Status)
    ? 'up'
    : 'down';
}

export function isHttpsService(service: string) {
  return service.trim().toLowerCase().startsWith('https://');
}
