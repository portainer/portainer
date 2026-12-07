import _ from 'lodash';

import { Environment } from '@/react/portainer/environments/types';

import { EdgeStack, StatusType } from '../../types';

const NOTE_REFETCH_INTERVAL = 10000;

/** Refreshes check-ins only while the page shows a Pending note, since only that note uses them */
export function getNoteRefetchInterval(
  stack: Pick<EdgeStack, 'Status'> | null | undefined,
  environments: Array<Pick<Environment, 'Id'>> = []
) {
  if (!stack) {
    return 0;
  }

  const hasNote = environments.some((env) => {
    const latest = _.last(stack.Status[env.Id]?.Status);
    return !latest || latest.Type === StatusType.Pending;
  });
  return hasNote ? NOTE_REFETCH_INTERVAL : 0;
}
