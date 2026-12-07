import { StatusType } from '../../types';

import { getNoteRefetchInterval } from './noteRefetchInterval';

describe('getNoteRefetchInterval', () => {
  it.each([
    ['Pending', [], 10000],
    ['deployed', [StatusType.Acknowledged, StatusType.Running], 0],
  ])('polls check-ins when an environment is %s', (_name, types, expected) => {
    const stack = {
      Status: {
        1: {
          EndpointID: 1,
          Status: types.map((Type) => ({ Type, Error: '', Time: 0 })),
        },
      },
    };

    expect(getNoteRefetchInterval(stack, [{ Id: 1 }])).toBe(expected);
  });
});
