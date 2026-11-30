import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import {
  cloudflareConnectorStart,
  cloudflareRouteCreate,
  cloudflareRouteDelete,
  cloudflareRouteList,
  cloudflareRouteUpdate,
  cloudflareSettingsInspect,
  cloudflareSettingsUpdate,
  cloudflareTunnelStatus,
} from '@api/sdk.gen';
import type {
  CloudflareRoute as ApiRoute,
  CloudflareSettingsResponse,
} from '@api/types.gen';

import { parseAxiosError } from '@/portainer/services/axios/axios';
import { isAxiosError } from '@/portainer/services/axios/utils/isAxiosError';
import {
  mutationOptions,
  withError,
  withInvalidate,
} from '@/react-tools/react-query';

import {
  ConnectorStartPayload,
  ConnectorStartResult,
  TunnelStatus,
  TunnelStatusValue,
  CloudflareRoute,
  CloudflareRoutePayload,
  CloudflareRouteUpdatePayload,
  CloudflareSettings,
  CloudflareSettingsPayload,
} from './types';

export const cloudflareQueryKeys = {
  base: () => ['cloudflare'] as const,
  settings: () => [...cloudflareQueryKeys.base(), 'settings'] as const,
  routes: () => [...cloudflareQueryKeys.base(), 'routes'] as const,
  tunnel: () => [...cloudflareQueryKeys.base(), 'tunnel'] as const,
};

const TUNNEL_STATUSES: TunnelStatusValue[] = [
  'inactive',
  'healthy',
  'degraded',
  'down',
];

const STATUS_POLL_INTERVAL = 5000;

function toSettings(data: CloudflareSettingsResponse): CloudflareSettings {
  return {
    AccountID: data.AccountID ?? '',
    TunnelID: data.TunnelID ?? '',
    ZoneID: data.ZoneID ?? '',
    ZoneName: data.ZoneName ?? '',
    CloudflaredContainer: data.CloudflaredContainer ?? '',
    HasToken: !!data.HasToken,
    Configured: !!data.Configured,
    TunnelName: data.TunnelName,
  };
}

function toRoute(data: ApiRoute): CloudflareRoute {
  return {
    Hostname: data.Hostname ?? '',
    Service: data.Service ?? '',
    NoTLSVerify: !!data.NoTLSVerify,
  };
}

export function useCloudflareSettings({ enabled = true } = {}) {
  return useQuery({
    queryKey: cloudflareQueryKeys.settings(),
    queryFn: getSettings,
    enabled,
    ...withError('Unable to retrieve Cloudflare settings'),
  });
}

async function getSettings() {
  try {
    const { data } = await cloudflareSettingsInspect();
    return toSettings(data);
  } catch (error) {
    throw parseAxiosError(error, 'Unable to retrieve Cloudflare settings');
  }
}

export function useUpdateCloudflareSettingsMutation() {
  const queryClient = useQueryClient();

  return useMutation(
    updateSettings,
    mutationOptions(
      withError('Unable to update Cloudflare settings'),
      withInvalidate(queryClient, [cloudflareQueryKeys.base()])
    )
  );
}

async function updateSettings(payload: CloudflareSettingsPayload) {
  try {
    const { data } = await cloudflareSettingsUpdate({ body: payload });
    return toSettings(data);
  } catch (error) {
    throw parseAxiosError(error, 'Unable to update Cloudflare settings');
  }
}

export function useCloudflareRoutes({ enabled = true } = {}) {
  return useQuery({
    queryKey: cloudflareQueryKeys.routes(),
    queryFn: getRoutes,
    enabled,
    ...withError('Unable to retrieve Cloudflare routes'),
  });
}

async function getRoutes() {
  try {
    const { data } = await cloudflareRouteList();
    return (data ?? []).map(toRoute);
  } catch (error) {
    throw parseAxiosError(error, 'Unable to retrieve Cloudflare routes');
  }
}

export function useCreateCloudflareRouteMutation() {
  const queryClient = useQueryClient();

  return useMutation(
    createRoute,
    mutationOptions(
      withError('Unable to publish the container on Cloudflare'),
      withInvalidate(queryClient, [cloudflareQueryKeys.routes()])
    )
  );
}

async function createRoute(payload: CloudflareRoutePayload) {
  try {
    const { data } = await cloudflareRouteCreate({ body: payload });
    return toRoute(data);
  } catch (error) {
    throw parseAxiosError(error, 'Unable to create the Cloudflare route');
  }
}

export function useUpdateCloudflareRouteMutation() {
  const queryClient = useQueryClient();

  return useMutation(
    updateRoute,
    mutationOptions(
      withError('Unable to update the Cloudflare route'),
      withInvalidate(queryClient, [cloudflareQueryKeys.routes()])
    )
  );
}

async function updateRoute(payload: CloudflareRouteUpdatePayload) {
  try {
    const { data } = await cloudflareRouteUpdate({ body: payload });
    return toRoute(data);
  } catch (error) {
    throw parseAxiosError(error, 'Unable to update the Cloudflare route');
  }
}

export function useDeleteCloudflareRouteMutation() {
  const queryClient = useQueryClient();

  return useMutation(
    deleteRoute,
    mutationOptions(
      withError('Unable to remove the Cloudflare route'),
      withInvalidate(queryClient, [cloudflareQueryKeys.routes()])
    )
  );
}

async function deleteRoute(hostname: string) {
  try {
    await cloudflareRouteDelete({ query: { hostname } });
  } catch (error) {
    throw parseAxiosError(error, 'Unable to remove the Cloudflare route');
  }
}

/**
 * Polls the tunnel status until it becomes healthy
 */
export function useTunnelStatus({ enabled = true } = {}) {
  return useQuery({
    queryKey: cloudflareQueryKeys.tunnel(),
    queryFn: getTunnelStatus,
    enabled,
    refetchInterval: (data?: TunnelStatus) =>
      data?.Status === 'healthy' ? false : STATUS_POLL_INTERVAL,
    ...withError('Unable to retrieve the tunnel status'),
  });
}

async function getTunnelStatus(): Promise<TunnelStatus> {
  try {
    const { data } = await cloudflareTunnelStatus();
    const status = TUNNEL_STATUSES.find((s) => s === data.Status);
    return {
      ID: data.ID ?? '',
      Name: data.Name ?? '',
      Status: status ?? 'inactive',
      Connections: data.Connections ?? 0,
    };
  } catch (error) {
    throw parseAxiosError(error, 'Unable to retrieve the tunnel status');
  }
}

export function useStartConnectorMutation() {
  const queryClient = useQueryClient();

  return useMutation(
    startConnector,
    mutationOptions(
      withError('Unable to start the cloudflared connector'),
      withInvalidate(queryClient, [cloudflareQueryKeys.tunnel()])
    )
  );
}

async function startConnector(
  payload: ConnectorStartPayload
): Promise<ConnectorStartResult> {
  try {
    const { data } = await cloudflareConnectorStart({ body: payload });
    return {
      status: 'started',
      ContainerName: data.ContainerName ?? '',
      Network: data.Network ?? '',
    };
  } catch (error) {
    // a container with the same name already exists: let the UI ask before replacing it
    if (isAxiosError(error) && error.response?.status === 409) {
      return { status: 'exists' };
    }
    throw parseAxiosError(error, 'Unable to start the cloudflared connector');
  }
}
