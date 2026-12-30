import { useQuery } from '@tanstack/react-query';

import axios from '@/portainer/services/axios/axios';
import { useCurrentUser } from '@/react/hooks/useUser';

import { Provider } from './ProviderForm';

export interface Grant {
  endpointId: number;
  stackId: number;
  service: string;
  source: string;
}

interface Inventory {
  enabled: boolean;
  revision: number;
  configured: Provider[];
  providers: Provider[];
  grants: Grant[];
  fileGrants: Grant[];
}

export function useProviderInventory() {
  const { user } = useCurrentUser();
  return useQuery(
    ['stack-secrets', 'providers', user.Id],
    async () => (await axios.get<Inventory>('/stack-secrets/providers')).data
  );
}

export function serviceGrants(data?: Inventory) {
  return [
    ...(data?.fileGrants ?? []).map((grant) => ({ grant, managed: false })),
    ...(data?.grants ?? []).map((grant) => ({ grant, managed: true })),
  ];
}
