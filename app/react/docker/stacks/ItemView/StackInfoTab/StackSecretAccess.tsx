import { SecretReference } from '@/react/portainer/stack-secrets/SecretReference';
import {
  serviceGrants,
  useProviderInventory,
} from '@/react/portainer/stack-secrets/useProviderInventory';

import { Alert } from '@@/Alert';
import { FormSection } from '@@/form-components/FormSection';

export function StackSecretAccess({
  environmentId,
  stackId,
}: {
  environmentId: number;
  stackId: number;
}) {
  const { data, isError } = useProviderInventory();
  if (isError) {
    return (
      <Alert color="error">Unable to load secret access for this stack.</Alert>
    );
  }
  if (!data || (!data.configured.length && !data.providers.length)) {
    return null;
  }
  const grants = serviceGrants(data).filter(
    ({ grant }) =>
      grant.endpointId === environmentId && grant.stackId === stackId
  );
  return (
    <FormSection title="Service access to secrets">
      {grants.length === 0 ? (
        <p className="text-muted">No secret grants visible for this stack.</p>
      ) : (
        <div className="table-responsive">
          <table className="table" aria-label="Service access to secrets">
            <thead>
              <tr>
                <th>Service</th>
                <th>Reference</th>
                <th>Managed by</th>
              </tr>
            </thead>
            <tbody>
              {grants.map(({ grant, managed }) => (
                <tr
                  key={JSON.stringify([grant.service, grant.source, managed])}
                >
                  <td>{grant.service}</td>
                  <td>
                    <SecretReference reference={grant.source} />
                  </td>
                  <td>{managed ? 'Portainer' : 'Server configuration'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </FormSection>
  );
}
