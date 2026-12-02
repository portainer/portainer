import { useMutation, useQueryClient } from '@tanstack/react-query';

import axios, { parseAxiosError } from '@/portainer/services/axios/axios';
import { withError, withInvalidate } from '@/react-tools/react-query';
import { notifyError } from '@/portainer/services/notifications';
import { updateEnvironmentRegistryAccess } from '@/react/portainer/environments/environment.service/registries';
import { EnvironmentId } from '@/react/portainer/environments/types';

import { IngressControllerClassMap } from '../../cluster/ingressClass/types';
import { updateIngressControllerClassMap } from '../../cluster/ingressClass/useIngressControllerClassMap';
import { Namespaces, NamespacePayload, UpdateRegistryPayload } from '../types';

import { queryKeys } from './queryKeys';

export function useCreateNamespaceMutation(environmentId: EnvironmentId) {
  const queryClient = useQueryClient();
  return useMutation(
    async ({
      createNamespacePayload,
      updateRegistriesPayload,
      namespaceIngressControllerPayload,
    }: {
      createNamespacePayload: NamespacePayload;
      updateRegistriesPayload: UpdateRegistryPayload[];
      namespaceIngressControllerPayload: IngressControllerClassMap[];
    }) => {
      // create the namespace first, so that it exists before referencing it in the registry access request
      await createNamespace(environmentId, createNamespacePayload);

      // collect promises
      const updateRegistriesPromises = updateRegistriesPayload.map(
        ({ Id, Namespaces }) =>
          updateEnvironmentRegistryAccess(environmentId, Id, {
            Namespaces,
          })
      );
      const updateIngressControllerPromise =
        namespaceIngressControllerPayload.length > 0
          ? updateIngressControllerClassMap(
              environmentId,
              namespaceIngressControllerPayload,
              createNamespacePayload.Name
            )
          : Promise.resolve();

      const [ingressControllerResult, ...registryResults] =
        await Promise.allSettled([
          updateIngressControllerPromise,
          ...updateRegistriesPromises,
        ]);

      // The namespace exists at this point, so report a failed follow-up update instead of failing the whole create
      reportNamespaceFollowUpFailures(ingressControllerResult, registryResults);
    },
    {
      ...withError('Unable to create namespace'),
      ...withInvalidate(queryClient, [queryKeys.list(environmentId)]),
    }
  );
}

/**
 * Shows an error for each update that failed after the namespace was created, so a registry that couldn't be
 * granted doesn't go unnoticed behind the "created" message
 */
export function reportNamespaceFollowUpFailures(
  ingressControllerResult: PromiseSettledResult<unknown>,
  registryResults: Array<PromiseSettledResult<unknown>>
) {
  if (ingressControllerResult.status === 'rejected') {
    notifyError(
      'Namespace created, but its ingress controllers could not be updated',
      ingressControllerResult.reason
    );
  }

  registryResults.forEach((result) => {
    if (result.status === 'rejected') {
      notifyError(
        'Namespace created, but registry access could not be granted',
        result.reason
      );
    }
  });
}

// createNamespace is used to create a namespace using the Portainer backend
async function createNamespace(
  environmentId: EnvironmentId,
  payload: NamespacePayload
) {
  try {
    const { data: ns } = await axios.post<Namespaces>(
      buildUrl(environmentId),
      payload
    );
    return ns;
  } catch (e) {
    throw parseAxiosError(e as Error, 'Unable to create namespace');
  }
}

function buildUrl(environmentId: EnvironmentId, namespace?: string) {
  let url = `kubernetes/${environmentId}/namespaces`;

  if (namespace) {
    url += `/${namespace}`;
  }

  return url;
}
