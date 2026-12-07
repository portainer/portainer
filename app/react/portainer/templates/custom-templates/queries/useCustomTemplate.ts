import { useQuery } from '@tanstack/react-query';

import { withError } from '@/react-tools/react-query';
import axios, { parseAxiosError } from '@/portainer/services/axios/axios';

import { CustomTemplate } from '../types';

import { queryKeys } from './query-keys';
import { buildUrl } from './build-url';

export type CustomTemplateResponse = Omit<CustomTemplate, 'Variables'> & {
  Variables: CustomTemplate['Variables'] | null;
};

export async function getCustomTemplate(id: CustomTemplate['Id']) {
  try {
    const { data } = await axios.get<CustomTemplateResponse>(buildUrl({ id }));
    return parseCustomTemplate(data);
  } catch (e) {
    throw parseAxiosError(e, 'Unable to get custom template');
  }
}

export function parseCustomTemplate(
  template: CustomTemplateResponse
): CustomTemplate {
  return { ...template, Variables: template.Variables ?? [] };
}

export function useCustomTemplate(
  id?: CustomTemplate['Id'],
  { enabled }: { enabled?: boolean } = {}
) {
  return useQuery(queryKeys.item(id!), () => getCustomTemplate(id!), {
    ...withError('Unable to retrieve custom template'),
    enabled: !!id && enabled,
  });
}
