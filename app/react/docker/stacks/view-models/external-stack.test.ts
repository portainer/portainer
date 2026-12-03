import { describe, it, expect } from 'vitest';

import { StackType } from '@/react/common/stacks/types';

import { ExternalStackViewModel } from './external-stack';

describe('ExternalStackViewModel', () => {
  it('builds the Id from the stack type and name', () => {
    const stack = new ExternalStackViewModel('web', StackType.DockerCompose, 0);

    expect(stack.Id).toBe('external-stack_2_web');
  });

  it('keeps the same Id when the list is built again', () => {
    const first = new ExternalStackViewModel('web', StackType.DockerCompose, 0);
    const second = new ExternalStackViewModel(
      'web',
      StackType.DockerCompose,
      0
    );

    expect(second.Id).toBe(first.Id);
  });

  it('gives compose and swarm stacks with the same name different Ids', () => {
    const compose = new ExternalStackViewModel(
      'web',
      StackType.DockerCompose,
      0
    );
    const swarm = new ExternalStackViewModel('web', StackType.DockerSwarm, 0);

    expect(compose.Id).not.toBe(swarm.Id);
  });
});
