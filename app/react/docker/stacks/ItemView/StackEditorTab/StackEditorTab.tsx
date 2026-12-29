import { Formik } from 'formik';
import { useRouter } from '@uirouter/react';
import _ from 'lodash';
import { useState } from 'react';
import uuidv4 from 'uuid/v4';

import { Stack, StackStatus, StackType } from '@/react/common/stacks/types';
import { useDockerComposeSchema } from '@/react/hooks/useDockerComposeSchema/useDockerComposeSchema';
import { useCurrentEnvironment } from '@/react/hooks/useCurrentEnvironment';
import { confirmStackUpdate } from '@/react/common/stacks/common/confirm-stack-update';
import { notifyError, notifySuccess } from '@/portainer/services/notifications';

import { useStartStackMutation } from '../StackInfoTab/useStartStackMutation';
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
  onSubmitSuccess,
  stack,
}: StackEditorTabProps) {
  const versions = _.compact([
    stack.StackFileVersion,
    stack.PreviousDeploymentInfo?.FileVersion,
  ]);
  const router = useRouter();
  const isInstalled = stack.Status === StackStatus.Installed;
  const mutation = useUpdateStackMutation();
  const start = useStartStackMutation();
  const [deployAfterSave, setDeployAfterSave] = useState(false);
  const envQuery = useCurrentEnvironment();
  const schemaQuery = useDockerComposeSchema();
  const [webhookId] = useState(() => stack.Webhook || uuidv4());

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
        const response = isInstalled
          ? { repullImageAndRedeploy: false }
          : await confirmStackUpdate(
              'Do you want to force an update of the stack?',
              stack.Type === StackType.DockerSwarm
            );

        if (!response) {
          return;
        }

        mutation.mutate(
          {
            stackId: stack.Id,
            environmentId: envQuery.data.Id,
            skipDeployment: isInstalled || undefined,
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
            async onSuccess() {
              if (isInstalled && deployAfterSave) {
                try {
                  await start.mutateAsync({
                    id: stack.Id,
                    environmentId: envQuery.data.Id,
                  });
                } catch (error) {
                  notifyError(
                    'Failure',
                    error as Error,
                    'Changes saved, but deployment could not start'
                  );
                  return;
                }
              }
              notifySuccess(
                'Success',
                isInstalled && !deployAfterSave
                  ? 'Changes saved without deployment'
                  : 'Stack deployment started'
              );
              router.stateService.reload();
              onSubmitSuccess?.();
            },
            onError(err) {
              notifyError('Failure', err as Error, 'Unable to update stack');
            },
          }
        );
      }}
      validateOnMount
      enableReinitialize
    >
      <StackEditorTabInner
        stackId={stack.Id}
        isInstalled={isInstalled}
        deployAfterSave={deployAfterSave}
        onAction={setDeployAfterSave}
        stackType={stack.Type}
        composeSyntaxMaxVersion={composeSyntaxMaxVersion}
        isOrphaned={isOrphaned}
        envType={envType}
        schema={schemaQuery.data}
        versions={versions}
        isSubmitting={mutation.isLoading || start.isLoading}
        isSaved={mutation.isSuccess}
        webhookId={webhookId}
        environmentId={envQuery.data.Id}
      />
    </Formik>
  );
}
