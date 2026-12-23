import { Formik } from 'formik';
import { useRouter } from '@uirouter/react';
import { useQueryClient } from '@tanstack/react-query';
import _ from 'lodash';
import { useEffect, useRef, useState } from 'react';
import uuidv4 from 'uuid/v4';

import { Stack, StackStatus, StackType } from '@/react/common/stacks/types';
import { queryKeys } from '@/react/common/stacks/queries/query-keys';
import { useDockerComposeSchema } from '@/react/hooks/useDockerComposeSchema/useDockerComposeSchema';
import { useCurrentEnvironment } from '@/react/hooks/useCurrentEnvironment';
import { confirmStackUpdate } from '@/react/common/stacks/common/confirm-stack-update';
import { notifyError, notifySuccess } from '@/portainer/services/notifications';

import { useUpdateStackMutation } from '../../useUpdateStack';

import { StackEditorFormValues } from './StackEditorTab.types';
import { getValidationSchema } from './StackEditorTab.validation';
import { StackEditorTabInner } from './StackEditorTabInner';

interface StackEditorTabProps {
  isOrphaned: boolean;
  containerNames?: string[];
  originalContainerNames?: string[];
  stack: Stack;
  originalFileContent: string;

  onSubmitSuccess?(): void;
}

export function StackEditorTab({
  isOrphaned,

  containerNames = [],
  originalContainerNames = [],
  originalFileContent,
  onSubmitSuccess = () => {},
  stack,
}: StackEditorTabProps) {
  const versions = _.compact([
    stack.StackFileVersion,
    stack.PreviousDeploymentInfo?.FileVersion,
  ]);
  const router = useRouter();
  const queryClient = useQueryClient();
  const mutation = useUpdateStackMutation();
  const envQuery = useCurrentEnvironment();
  const schemaQuery = useDockerComposeSchema();
  const [webhookId] = useState(() => stack.Webhook || uuidv4());
  const [stackBeforeUpdate, setStackBeforeUpdate] = useState<Stack>();
  const completionHandledRef = useRef(false);

  const isAsyncUpdate =
    stack.Type === StackType.DockerSwarm ||
    stack.Type === StackType.DockerCompose;
  const deploymentResult = getAsyncDeploymentResult(stack, stackBeforeUpdate);

  useEffect(() => {
    if (
      deploymentResult.state !== 'succeeded' ||
      completionHandledRef.current
    ) {
      return;
    }

    completionHandledRef.current = true;
    notifySuccess('Success', 'Stack successfully deployed');
    queryClient.invalidateQueries(queryKeys.stack(stack.Id));
    router.stateService.reload();
    onSubmitSuccess();
  }, [
    deploymentResult.state,
    stack.Id,
    queryClient,
    router.stateService,
    onSubmitSuccess,
  ]);

  if (!envQuery.data || !schemaQuery.data) {
    return null;
  }

  const envType = envQuery.data?.Type;
  const composeSyntaxMaxVersion = parseFloat(
    envQuery.data?.ComposeSyntaxMaxVersion
  );

  const initialValues: StackEditorFormValues = {
    environmentVariables: stack.Env || [],
    prune: !!(stack.Option && stack.Option.Prune),
    stackFileContent: originalFileContent,
    enabledWebhook: !!stack.Webhook,
  };

  return (
    <Formik
      initialValues={initialValues}
      validationSchema={getValidationSchema(
        containerNames,
        originalContainerNames
      )}
      onSubmit={async (values) => {
        const response = await confirmStackUpdate(
          'Do you want to force an update of the stack?',
          stack.Type === StackType.DockerSwarm
        );

        if (!response) {
          return;
        }

        completionHandledRef.current = false;
        setStackBeforeUpdate(undefined);
        mutation.mutate(
          {
            stackId: stack.Id,
            environmentId: envQuery.data.Id,
            payload: {
              stackFileContent: values.stackFileContent,
              env: values.environmentVariables,
              prune: values.prune,
              webhook: values.enabledWebhook ? webhookId : undefined,
              repullImageAndRedeploy: response.repullImageAndRedeploy,
              rollbackTo: values.rollbackTo,
            },
          },
          {
            onSuccess(updatedStack) {
              if (!isAsyncUpdate) {
                notifySuccess('Success', 'Stack successfully deployed');
                queryClient.invalidateQueries(queryKeys.stack(stack.Id));
                router.stateService.reload();
                onSubmitSuccess();
                return;
              }

              setStackBeforeUpdate(stack);
              queryClient.setQueryData(queryKeys.stack(stack.Id), updatedStack);
              queryClient.invalidateQueries({
                queryKey: queryKeys.stack(stack.Id),
                exact: true,
              });
            },
            onError(err) {
              notifyError('Failure', err as Error, 'Unable to update stack');
            },
          }
        );
      }}
      validateOnMount
    >
      <StackEditorTabInner
        stackId={stack.Id}
        stackType={stack.Type}
        composeSyntaxMaxVersion={composeSyntaxMaxVersion}
        isOrphaned={isOrphaned}
        envType={envType}
        schema={schemaQuery.data}
        versions={versions}
        isSubmitting={
          mutation.isLoading || deploymentResult.state === 'pending'
        }
        isSaved={
          isAsyncUpdate
            ? deploymentResult.state === 'succeeded'
            : mutation.isSuccess
        }
        deploymentError={
          deploymentResult.state === 'failed'
            ? deploymentResult.error
            : undefined
        }
        webhookId={webhookId}
        environmentId={envQuery.data.Id}
      />
    </Formik>
  );
}

type AsyncDeploymentResult =
  | { state: 'idle' | 'pending' | 'succeeded' }
  | { state: 'failed'; error: string };

function getAsyncDeploymentResult(
  stack: Stack,
  stackBeforeUpdate?: Stack
): AsyncDeploymentResult {
  if (!stackBeforeUpdate) {
    return { state: 'idle' };
  }

  if (stack === stackBeforeUpdate || stack.Status === StackStatus.Deploying) {
    return { state: 'pending' };
  }

  const deploymentError = getLastDeploymentError(stack);
  if (deploymentError || stack.Status === StackStatus.Error) {
    return {
      state: 'failed',
      error: deploymentError || 'Deployment failed.',
    };
  }

  if (stack.Status === StackStatus.Active) {
    return { state: 'succeeded' };
  }

  return { state: 'pending' };
}

function getLastDeploymentError(stack: Stack) {
  const deploymentStatus = stack.DeploymentStatus;
  if (!deploymentStatus?.length) {
    return undefined;
  }

  const lastError = deploymentStatus
    .slice()
    .reverse()
    .find((status) => status.Status === StackStatus.Error);
  return lastError?.Message;
}
