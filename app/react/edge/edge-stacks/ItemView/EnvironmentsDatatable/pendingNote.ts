import { formatDistanceToNow } from 'date-fns';

import { Environment } from '@/react/portainer/environments/types';

/** Says who a Pending environment is waiting on: its agent */
export function getPendingNote(
  environment: Pick<Environment, 'LastCheckInDate' | 'Heartbeat'>
) {
  const waiting = 'Waiting for the agent to pick this up';

  if (!environment.LastCheckInDate) {
    return `${waiting}. The agent has never checked in.`;
  }

  const lastCheckIn = formatDistanceToNow(environment.LastCheckInDate * 1000, {
    addSuffix: true,
  });
  const note = `${waiting} (last check-in ${lastCheckIn}).`;

  return environment.Heartbeat
    ? note
    : `${note} The environment is down, so this waits until the agent checks in again.`;
}
