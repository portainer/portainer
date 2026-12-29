import { capitalize } from 'lodash';
import { GitMerge } from 'lucide-react';
import { useRouter } from '@uirouter/react';

import { Stack, StackStatus, StackType } from '@/react/common/stacks/types';
import { Authorized } from '@/react/hooks/useUser';
import { useUpdateGitStack } from '@/react/portainer/gitops/queries/useUpdateGitStack';
import { notifyError, notifySuccess } from '@/portainer/services/notifications';
import { confirmStackUpdate } from '@/react/common/stacks/common/confirm-stack-update';

import { Button } from '@@/buttons';
import { confirm } from '@@/modals/confirm';
import { Icon } from '@@/Icon';

export function GitPullButton({ stack }: { stack: Stack }) {
  const router = useRouter();
  const isInstalled = stack.Status === StackStatus.Installed;
  const mutation = useUpdateGitStack(stack.Id, stack.EndpointId);

  return (
    <Authorized authorizations="PortainerStackUpdate">
      {isInstalled && (
        <Button
          color="light"
          disabled={mutation.isLoading}
          onClick={handlePull}
          data-cy="git-pull-only-button"
        >
          Pull changes
        </Button>
      )}
      <Button
        type="button"
        size="small"
        color="light"
        className="!ml-0"
        disabled={mutation.isLoading}
        onClick={handleClick}
        data-cy="git-pull-button"
      >
        <Icon icon={GitMerge} className="mr-1" />
        {isInstalled ? 'Pull and deploy' : 'Pull and redeploy'}
      </Button>
    </Authorized>
  );

  async function handlePull() {
    const confirmed = await confirm({
      title: 'Pull changes',
      message:
        'Replace the saved files with the latest version from Git without deploying?',
    });
    if (!confirmed) return;

    mutation.mutate(
      { SkipDeployment: true },
      {
        onSuccess: () => {
          notifySuccess('Success', 'Changes pulled without deployment');
          router.stateService.reload();
        },
        onError: (err) => notifyError('Failure', err, 'Unable to pull changes'),
      }
    );
  }

  async function handleClick() {
    const stackLabel =
      stack.Type === StackType.Kubernetes ? 'application' : 'stack';
    const result = await confirmStackUpdate(
      isInstalled
        ? 'Pull the latest files from Git and deploy this stack?'
        : `Pulling from git will override any local changes to this ${stackLabel} and may cause a service interruption. Do you wish to continue?`,
      false
    );
    if (!result) {
      return;
    }

    mutation.mutate(
      {
        RepullImageAndRedeploy: result.repullImageAndRedeploy,
        Env: stack.Env || [],
        Prune: stack.Option?.Prune,
      },
      {
        onSuccess: () => {
          notifySuccess(
            'Success',
            isInstalled
              ? 'Stack deployment started'
              : `${capitalize(stackLabel)} successfully pulled and redeployed`
          );
          router.stateService.reload();
        },
        onError: (err) => {
          notifyError('Failure', err, 'Unable to pull and redeploy');
        },
      }
    );
  }
}
