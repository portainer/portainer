import { notifyError } from '@/portainer/services/notifications';

import { reportNamespaceFollowUpFailures } from './useCreateNamespaceMutation';

vi.mock('@/portainer/services/notifications', () => ({
  notifyError: vi.fn(),
}));

const fulfilled: PromiseFulfilledResult<unknown> = {
  status: 'fulfilled',
  value: undefined,
};

describe('reportNamespaceFollowUpFailures', () => {
  beforeEach(() => {
    vi.mocked(notifyError).mockClear();
  });

  it('reports nothing when every update succeeded', () => {
    reportNamespaceFollowUpFailures(fulfilled, [fulfilled, fulfilled]);

    expect(notifyError).not.toHaveBeenCalled();
  });

  it('reports a registry that could not be granted', () => {
    const reason = new Error('Serviceaccounts "default" not found');

    reportNamespaceFollowUpFailures(fulfilled, [
      fulfilled,
      { status: 'rejected', reason },
    ]);

    expect(notifyError).toHaveBeenCalledExactlyOnceWith(
      'Namespace created, but registry access could not be granted',
      reason
    );
  });

  it('reports ingress controllers that could not be updated', () => {
    const reason = new Error('boom');

    reportNamespaceFollowUpFailures({ status: 'rejected', reason }, []);

    expect(notifyError).toHaveBeenCalledWith(
      'Namespace created, but its ingress controllers could not be updated',
      reason
    );
  });
});
