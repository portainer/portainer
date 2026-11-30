import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';

import axios, { parseAxiosError } from '@/portainer/services/axios/axios';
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
    const { data } = await axios.get<CloudflareSettings>(
      '/cloudflare/settings'
    );
    return data;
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
    const { data } = await axios.put<CloudflareSettings>(
      '/cloudflare/settings',
      payload
    );
    return data;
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
    const { data } = await axios.get<CloudflareRoute[]>('/cloudflare/routes');
    return data;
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
    const { data } = await axios.post<CloudflareRoute>(
      '/cloudflare/routes',
      payload
    );
    return data;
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
    const { data } = await axios.put<CloudflareRoute>(
      '/cloudflare/routes',
      payload
    );
    return data;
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
    await axios.delete('/cloudflare/routes', { params: { hostname } });
  } catch (error) {
    throw parseAxiosError(error, 'Unable to remove the Cloudflare route');
  }
}

const STATUS_POLL_INTERVAL = 5000;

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

async function getTunnelStatus() {
  try {
    const { data } = await axios.get<TunnelStatus>('/cloudflare/tunnel');
    return data;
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
    const { data } = await axios.post<{
      ContainerName: string;
      Network: string;
    }>('/cloudflare/connector', payload);
    return { status: 'started', ...data };
  } catch (error) {
    // a container with the same name already exists: let the UI ask before replacing it
    if (isAxiosError(error) && error.response?.status === 409) {
      return { status: 'exists' };
    }
    throw parseAxiosError(error, 'Unable to start the cloudflared connector');
  }
}
