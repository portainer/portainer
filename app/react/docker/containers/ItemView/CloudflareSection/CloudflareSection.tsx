import { Form, Formik } from 'formik';
import { Cloud, ExternalLink, Trash2 } from 'lucide-react';
import { useMutation } from '@tanstack/react-query';
import { number, object, string } from 'yup';

import { ContainerDetailsViewModel } from '@/docker/models/containerDetails';
import { trimContainerName } from '@/docker/filters/utils';
import { EnvironmentId } from '@/react/portainer/environments/types';
import { useIsPureAdmin } from '@/react/hooks/useUser';
import { notifySuccess } from '@/portainer/services/notifications';
import {
  useCloudflareRoutes,
  useCloudflareSettings,
  useCreateCloudflareRouteMutation,
  useDeleteCloudflareRouteMutation,
} from '@/react/portainer/cloudflare/queries';
import {
  CloudflareRoute,
  CloudflareSettings,
} from '@/react/portainer/cloudflare/types';
import { withError } from '@/react-tools/react-query';

import { confirmDelete } from '@@/modals/confirm';
import { Widget } from '@@/Widget';
import { TextTip } from '@@/Tip/TextTip';
import { Link } from '@@/Link';
import { Button, LoadingButton } from '@@/buttons';
import { FormControl } from '@@/form-components/FormControl';
import { Input, Select } from '@@/form-components/Input';
import { SwitchField } from '@@/form-components/SwitchField';

import { invalidateContainer } from '../../queries/useContainer';

import { ensureCloudflaredConnected, getServiceHost } from './utils';

interface Props {
  environmentId: EnvironmentId;
  container: ContainerDetailsViewModel;
  nodeName?: string;
}

type Scheme = 'http' | 'https';

interface FormValues {
  subdomain: string;
  scheme: Scheme;
  port: number;
  joinNetwork: boolean;
}

export function CloudflareSection({
  environmentId,
  container,
  nodeName,
}: Props) {
  const isPureAdmin = useIsPureAdmin();
  const settingsQuery = useCloudflareSettings({ enabled: isPureAdmin });

  if (!isPureAdmin || !settingsQuery.data) {
    return null;
  }

  return (
    <Widget>
      <Widget.Title icon={Cloud} title="Cloudflare Tunnel" />
      <Widget.Body>
        {settingsQuery.data.Configured ? (
          <CloudflareSectionInner
            environmentId={environmentId}
            container={container}
            nodeName={nodeName}
            settings={settingsQuery.data}
          />
        ) : (
          <TextTip color="blue">
            Publish this container on a subdomain through Cloudflare Zero Trust.
            Configure the integration in{' '}
            <Link
              to="portainer.settings"
              params={{ '#': 'cloudflare' }}
              data-cy="cloudflare-settings-link"
            >
              Settings
            </Link>{' '}
            first.
          </TextTip>
        )}
      </Widget.Body>
    </Widget>
  );
}

function CloudflareSectionInner({
  environmentId,
  container,
  nodeName,
  settings,
}: Props & { settings: CloudflareSettings }) {
  const routesQuery = useCloudflareRoutes();
  const createMutation = useCreateCloudflareRouteMutation();
  const deleteMutation = useDeleteCloudflareRouteMutation();
  const connectMutation = useMutation(
    ensureCloudflaredConnected,
    withError('Unable to connect cloudflared to the container network')
  );

  const containerName = trimContainerName(container.Name);
  const hosts = containerHosts(container);
  const routes = (routesQuery.data ?? []).filter((route) =>
    hosts.includes(getServiceHost(route.Service))
  );

  const exposedPorts = Object.keys(container.Config?.ExposedPorts ?? {})
    .filter((p) => p.endsWith('/tcp'))
    .map((p) => parseInt(p, 10))
    .filter((p) => !Number.isNaN(p));

  const initialValues: FormValues = {
    subdomain: '',
    scheme: exposedPorts[0] === 443 ? 'https' : 'http',
    port: exposedPorts[0] ?? 80,
    joinNetwork: true,
  };

  return (
    <div className="space-y-4">
      {routes.length > 0 && (
        <table className="table">
          <thead>
            <tr>
              <th>Public hostname</th>
              <th>Service</th>
              <th className="w-0" />
            </tr>
          </thead>
          <tbody>
            {routes.map((route) => (
              <RouteRow
                key={route.Hostname}
                route={route}
                isDeleting={
                  deleteMutation.isLoading &&
                  deleteMutation.variables === route.Hostname
                }
                onDelete={handleDelete}
              />
            ))}
          </tbody>
        </table>
      )}

      <Formik<FormValues>
        initialValues={initialValues}
        validationSchema={validation}
        onSubmit={handleSubmit}
        validateOnMount
      >
        {({ values, errors, handleChange, setFieldValue, isValid }) => (
          <Form className="form-horizontal">
            <FormControl
              label="Subdomain"
              inputId="cloudflare_subdomain"
              errors={errors.subdomain}
              required
            >
              <div className="input-group">
                <Input
                  id="cloudflare_subdomain"
                  name="subdomain"
                  placeholder={containerName.replace(/[^a-z0-9-]/gi, '-')}
                  value={values.subdomain}
                  onChange={handleChange}
                  data-cy="cloudflare-subdomain-input"
                />
                <span className="input-group-addon">.{settings.ZoneName}</span>
              </div>
            </FormControl>

            <FormControl
              label="Container port"
              inputId="cloudflare_port"
              errors={errors.port}
              tooltip={
                exposedPorts.length > 0
                  ? `Exposed ports: ${exposedPorts.join(', ')}`
                  : 'The port the application listens on inside the container'
              }
              required
            >
              <div className="flex gap-2">
                <Select<Scheme>
                  className="!w-32"
                  name="scheme"
                  value={values.scheme}
                  onChange={handleChange}
                  options={[
                    { value: 'http', label: 'http' },
                    { value: 'https', label: 'https' },
                  ]}
                  data-cy="cloudflare-scheme-select"
                />
                <Input
                  id="cloudflare_port"
                  name="port"
                  type="number"
                  min={1}
                  max={65535}
                  className="!w-32"
                  value={values.port}
                  onChange={(e) =>
                    setFieldValue('port', e.target.valueAsNumber)
                  }
                  list="cloudflare_exposed_ports"
                  data-cy="cloudflare-port-input"
                />
                <datalist id="cloudflare_exposed_ports">
                  {exposedPorts.map((p) => (
                    <option key={p} value={p} aria-label={String(p)} />
                  ))}
                </datalist>
              </div>
            </FormControl>

            {
              <div className="form-group">
                <div className="col-sm-12">
                  <SwitchField
                    label={`Join "${settings.CloudflaredContainer}" to this container's network`}
                    labelClass="col-sm-3 col-lg-2"
                    checked={values.joinNetwork}
                    onChange={(checked) =>
                      setFieldValue('joinNetwork', checked)
                    }
                    tooltip="cloudflared must share a user-defined network with the container to reach it by name. If this container is only on the default bridge network, it joins the connector network instead."
                    data-cy="cloudflare-join-network-switch"
                  />
                </div>
              </div>
            }

            <TextTip color="blue">
              Traffic to{' '}
              <b>
                {values.subdomain || '<subdomain>'}.{settings.ZoneName}
              </b>{' '}
              will be sent to{' '}
              <code>
                {values.scheme}://{containerName}:{values.port || '?'}
              </code>
            </TextTip>

            <div className="mt-3">
              <LoadingButton
                isLoading={
                  connectMutation.isLoading || createMutation.isLoading
                }
                loadingText="Publishing..."
                disabled={!isValid}
                icon={Cloud}
                data-cy="cloudflare-publish-button"
              >
                Publish on Cloudflare
              </LoadingButton>
            </div>
          </Form>
        )}
      </Formik>
    </div>
  );

  async function handleSubmit(
    values: FormValues,
    { resetForm }: { resetForm(): void }
  ) {
    if (values.joinNetwork) {
      try {
        const { network, joinedContainer } = await connectMutation.mutateAsync({
          environmentId,
          nodeName,
          container,
          cloudflaredContainer: settings.CloudflaredContainer,
        });
        if (network) {
          notifySuccess(
            'Network joined',
            `${joinedContainer} connected to ${network}`
          );
          invalidateContainer(environmentId, container.Id);
        }
      } catch {
        // the error notification is shown by the mutation error handler
        return;
      }
    }

    createMutation.mutate(
      {
        Subdomain: values.subdomain,
        Service: `${values.scheme}://${containerName}:${values.port}`,
      },
      {
        onSuccess(route) {
          notifySuccess('Published', `https://${route.Hostname}`);
          resetForm();
        },
      }
    );
  }

  async function handleDelete(hostname: string) {
    const confirmed = await confirmDelete(
      `Remove ${hostname} from the Cloudflare Tunnel and delete its DNS record?`
    );
    if (!confirmed) {
      return;
    }

    deleteMutation.mutate(hostname, {
      onSuccess() {
        notifySuccess('Removed', hostname);
      },
    });
  }
}

function RouteRow({
  route,
  isDeleting,
  onDelete,
}: {
  route: CloudflareRoute;
  isDeleting: boolean;
  onDelete(hostname: string): void;
}) {
  return (
    <tr>
      <td>
        <a
          href={`https://${route.Hostname}`}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex items-center gap-1"
        >
          {route.Hostname}
          <ExternalLink className="h-3 w-3" />
        </a>
      </td>
      <td>
        <code>{route.Service}</code>
      </td>
      <td>
        <Button
          color="dangerlight"
          size="xsmall"
          icon={Trash2}
          disabled={isDeleting}
          onClick={() => onDelete(route.Hostname)}
          data-cy={`cloudflare-delete-${route.Hostname}`}
        >
          Remove
        </Button>
      </td>
    </tr>
  );
}

/**
 * Names under which the container can be reached on its networks
 */
function containerHosts(container: ContainerDetailsViewModel) {
  const hosts = new Set<string>();
  const name = trimContainerName(container.Name);
  if (name) {
    hosts.add(name);
  }
  if (container.Config?.Hostname) {
    hosts.add(container.Config.Hostname);
  }
  Object.values(container.NetworkSettings?.Networks ?? {}).forEach((n) => {
    n.Aliases?.forEach((alias) => hosts.add(alias));
  });
  return Array.from(hosts).map((h) => h.toLowerCase());
}

function validation() {
  return object({
    subdomain: string()
      .required('Subdomain is required')
      .matches(
        /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/i,
        'Use letters, digits and hyphens only'
      ),
    scheme: string().oneOf(['http', 'https']).required(),
    port: number()
      .typeError('Port is required')
      .required('Port is required')
      .integer()
      .min(1)
      .max(65535),
  });
}
