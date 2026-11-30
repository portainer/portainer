import { ContainerDetailsViewModel } from '@/docker/models/containerDetails';
import { EnvironmentId } from '@/react/portainer/environments/types';
import { connectContainer } from '@/react/docker/networks/queries/useConnectContainerMutation';
import { isAxiosError } from '@/portainer/services/axios/utils/isAxiosError';

import { getContainer } from '../../queries/useContainer';
import { getContainers } from '../../queries/useContainers';

// networks on which containers cannot resolve each other by name
const DEFAULT_NETWORKS = ['bridge', 'host', 'none'];

const CLOUDFLARED_IMAGE = 'cloudflare/cloudflared';

/**
 * Extracts the host of a tunnel ingress service, e.g. "app" for "http://app:8080"
 */
export function getServiceHost(service: string) {
  try {
    return new URL(service).hostname.toLowerCase();
  } catch {
    return '';
  }
}

/**
 * Makes sure the cloudflared container shares a user-defined network with the
 * target container. Joins cloudflared to one of the target networks, or, when
 * the target is only on the default bridge network, joins the target to the
 * connector network.
 *
 * @returns the joined network (undefined if nothing changed), the cloudflared
 * container name and the name of the container that joined the network
 */
export async function ensureCloudflaredConnected({
  environmentId,
  nodeName,
  container,
  cloudflaredContainer,
}: {
  environmentId: EnvironmentId;
  nodeName?: string;
  container: ContainerDetailsViewModel;
  cloudflaredContainer: string;
}) {
  if (container.HostConfig?.NetworkMode === 'host') {
    throw new Error(
      'This container uses host networking, cloudflared cannot reach it by name'
    );
  }

  const targetNetworks = Object.keys(
    container.NetworkSettings?.Networks ?? {}
  ).filter((name) => !DEFAULT_NETWORKS.includes(name));

  const cloudflared = await findCloudflared(
    environmentId,
    cloudflaredContainer,
    nodeName
  );
  const cloudflaredNetworks = Object.keys(
    cloudflared.NetworkSettings?.Networks ?? {}
  ).filter((name) => !DEFAULT_NETWORKS.includes(name));
  const cloudflaredName = cloudflared.Name?.replace(/^\//, '') || '';

  if (targetNetworks.some((name) => cloudflaredNetworks.includes(name))) {
    return { network: undefined, cloudflaredName };
  }

  // The container is only on the default bridge network, where names do not
  // resolve: join the container itself to the connector network instead
  if (targetNetworks.length === 0) {
    const [connectorNetwork] = cloudflaredNetworks;
    if (!connectorNetwork) {
      throw new Error(
        `Neither this container nor ${cloudflaredName} is on a user-defined network. Recreate the connector from Settings > Cloudflare Tunnel.`
      );
    }

    await connectContainer({
      environmentId,
      nodeName,
      networkId: connectorNetwork,
      containerId: container.Id || '',
    });

    return {
      network: connectorNetwork,
      cloudflaredName,
      joinedContainer: trimName(container.Name),
    };
  }

  const [network] = targetNetworks;
  await connectContainer({
    environmentId,
    nodeName,
    networkId: network,
    containerId: cloudflared.Id || cloudflaredName,
  });

  return { network, cloudflaredName, joinedContainer: cloudflaredName };
}

function trimName(name?: string) {
  return name?.replace(/^\//, '') || '';
}

/**
 * Finds the cloudflared container by its configured name. When no container
 * has that name, falls back to the only running cloudflared container, so a
 * connector started with a different name still works.
 */
async function findCloudflared(
  environmentId: EnvironmentId,
  name: string,
  nodeName?: string
) {
  try {
    return await getContainer(environmentId, name, { nodeName });
  } catch (error) {
    if (!isNotFound(error)) {
      throw error;
    }
  }

  const candidates = await getContainers(environmentId, {
    all: false,
    filters: { ancestor: [CLOUDFLARED_IMAGE] },
    nodeName,
  });

  if (candidates.length === 1) {
    return getContainer(environmentId, candidates[0].Id, { nodeName });
  }

  const found = candidates.flatMap((c) => c.Names).join(', ');
  throw new Error(
    candidates.length === 0
      ? `No cloudflared container found (looked for "${name}"). Start the connector in Settings > Cloudflare Tunnel first.`
      : `No container named "${name}". Several cloudflared containers are running (${found}): set the right name in Settings > Cloudflare Tunnel.`
  );
}

function isNotFound(error: unknown) {
  if (isAxiosError(error)) {
    return error.response?.status === 404;
  }
  // getContainer wraps axios errors, keeping the Docker message
  return error instanceof Error && /no such container/i.test(error.message);
}
