import { getPendingNote } from './pendingNote';

const NOW = new Date(2026, 11, 4, 10, 0);

beforeEach(() => vi.useFakeTimers({ now: NOW }));
afterEach(() => vi.useRealTimers());

describe('getPendingNote', () => {
  it.each([
    [
      10,
      true,
      'Waiting for the agent to pick this up (last check-in less than a minute ago).',
    ],
    [
      12 * 60,
      false,
      'Waiting for the agent to pick this up (last check-in 12 minutes ago). The environment is down, so this waits until the agent checks in again.',
    ],
    [
      undefined,
      false,
      'Waiting for the agent to pick this up. The agent has never checked in.',
    ],
  ])(
    'checked in %s seconds ago, heartbeat %s',
    (secondsAgo, Heartbeat, expected) => {
      const LastCheckInDate = secondsAgo
        ? NOW.getTime() / 1000 - secondsAgo
        : 0;
      expect(getPendingNote({ LastCheckInDate, Heartbeat })).toBe(expected);
    }
  );
});
