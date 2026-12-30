import { useCurrentUser } from '@/react/hooks/useUser';
import { EditDetails } from '@/react/portainer/access-control/EditDetails';
import {
  AccessControlFormData,
  ResourceControlOwnership as Mode,
} from '@/react/portainer/access-control/types';
import { ownershipIcon } from '@/react/docker/components/datatable/createOwnershipColumn';

import { Icon } from '@@/Icon';

import styles from './SecretTables.module.css';

export type Policy = Partial<AccessControlFormData> &
  Pick<AccessControlFormData, 'ownership'>;

export function ownershipColumn<T extends { accessControl?: Policy }>() {
  return {
    header: 'Ownership',
    id: 'ownership',
    accessorFn: (row: T) => row.accessControl?.ownership ?? Mode.ADMINISTRATORS,
    cell: ({ row }: { row: { original: T } }) => {
      const mode = row.original.accessControl?.ownership ?? Mode.ADMINISTRATORS;
      return (
        <span className="flex items-center gap-2">
          <Icon icon={ownershipIcon(mode)} />
          {mode}
        </span>
      );
    },
  };
}

export function initialPolicy(
  admin: boolean,
  policy?: Policy
): AccessControlFormData {
  return {
    ownership:
      admin && policy?.ownership === Mode.PRIVATE
        ? Mode.RESTRICTED
        : (policy?.ownership ?? (admin ? Mode.ADMINISTRATORS : Mode.PRIVATE)),
    authorizedUsers: policy?.authorizedUsers ?? [],
    authorizedTeams: policy?.authorizedTeams ?? [],
  };
}

export function missingOwners(values: AccessControlFormData) {
  return (
    values.ownership === Mode.RESTRICTED &&
    !values.authorizedUsers.length &&
    !values.authorizedTeams.length
  );
}

export function policyPayload(values: AccessControlFormData): Policy {
  return values.ownership === Mode.RESTRICTED
    ? values
    : { ownership: values.ownership };
}

export function Ownership({
  values,
  onChange,
  resource,
}: {
  values: AccessControlFormData;
  onChange: (value: AccessControlFormData) => void;
  resource: 'provider' | 'secret' | 'external provider';
}) {
  const { isPureAdmin } = useCurrentUser();
  return (
    <div className={`form-horizontal flow-root ${styles.ownership}`}>
      <h5 className="font-semibold">Ownership</h5>
      <p className="text-muted text-sm">
        {resource === 'secret' &&
          'Users also need access to the provider. They can rotate or remove this secret and grant it to stacks they manage.'}
        {resource === 'provider' &&
          'Users can create secrets in this namespace. Each secret has its own access control. Only administrators can change the provider.'}
        {resource === 'external provider' &&
          'Users can grant any secret readable by this connection to stacks they manage. Only administrators can change the connection.'}
      </p>
      <EditDetails
        values={values}
        onChange={onChange}
        resourceName={resource}
        isPublicVisible={isPureAdmin}
      />
      {missingOwners(values) && (
        <p className="text-danger">Select at least one user or team.</p>
      )}
      {values.ownership === Mode.PUBLIC && (
        <p className="text-warning">
          Public access includes every signed-in user.
        </p>
      )}
    </div>
  );
}
