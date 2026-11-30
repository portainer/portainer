import { Form, Formik, useFormikContext } from 'formik';
import { Box, Cloud, Link2 } from 'lucide-react';
import { useMutation } from '@tanstack/react-query';
import { boolean, mixed, number, object, string } from 'yup';

import { notifySuccess } from '@/portainer/services/notifications';
import { withError } from '@/react-tools/react-query';
import { ContainerDetailsViewModel } from '@/docker/models/containerDetails';
import { trimContainerName } from '@/docker/filters/utils';
import { ContainerListViewModel } from '@/react/docker/containers/types';
import { EnvironmentId } from '@/react/portainer/environments/types';
import {
  getContainer,
  useContainer,
} from '@/react/docker/containers/queries/useContainer';
import { ensureCloudflaredConnected } from '@/react/docker/containers/ItemView/CloudflareSection/utils';

import { FormControl } from '@@/form-components/FormControl';
import { Input, Select } from '@@/form-components/Input';
import { ButtonSelector } from '@@/form-components/ButtonSelector/ButtonSelector';
import { SwitchField } from '@@/form-components/SwitchField';
import { Checkbox } from '@@/form-components/Checkbox';
import { Button, LoadingButton } from '@@/buttons';
import { TextTip } from '@@/Tip/TextTip';

import { useCreateCloudflareRouteMutation } from '../queries';
import { CloudflareSettings } from '../types';

import { isHttpsService } from './utils';

type Mode = 'container' | 'custom';
type Scheme = 'http' | 'https';

interface FormValues {
  subdomain: string;
  mode: Mode;
  containerId: string;
  scheme: Scheme;
  port: number;
  joinNetwork: boolean;
  service: string;
  noTLSVerify: boolean;
}

interface Props {
  settings: CloudflareSettings;
  environmentId?: EnvironmentId;
  containers: ContainerListViewModel[];
  onCreated?(): void;
  onCancel?(): void;
}

const SUBDOMAIN_REGEX =
  /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$/i;

export function CreateRouteForm({
  settings,
  environmentId,
  containers,
  onCreated,
  onCancel,
}: Props) {
  const createMutation = useCreateCloudflareRouteMutation();
  const connectMutation = useMutation(
    ensureCloudflaredConnected,
    withError('Unable to connect cloudflared to the container network')
  );

  const initialValues: FormValues = {
    subdomain: '',
    mode: containers.length > 0 ? 'container' : 'custom',
    containerId: '',
    scheme: 'http',
    port: 80,
    joinNetwork: true,
    service: '',
    noTLSVerify: false,
  };

  return (
    <Formik<FormValues>
      initialValues={initialValues}
      validationSchema={validation}
      onSubmit={handleSubmit}
      validateOnMount
      enableReinitialize
    >
      <InnerForm
        settings={settings}
        environmentId={environmentId}
        containers={containers}
        onCancel={onCancel}
        isLoading={createMutation.isLoading || connectMutation.isLoading}
      />
    </Formik>
  );

  async function handleSubmit(
    values: FormValues,
    { resetForm }: { resetForm(): void }
  ) {
    let service = values.service.trim();
    let noTLSVerify = isHttpsService(service) && values.noTLSVerify;

    if (values.mode === 'container') {
      if (!environmentId) {
        return;
      }

      const details = new ContainerDetailsViewModel(
        await getContainer(environmentId, values.containerId)
      );
      const name = trimContainerName(details.Name);
      service = `${values.scheme}://${name}:${values.port}`;
      noTLSVerify = values.scheme === 'https' && values.noTLSVerify;

      if (values.joinNetwork) {
        try {
          const { network, joinedContainer } =
            await connectMutation.mutateAsync({
              environmentId,
              container: details,
              cloudflaredContainer: settings.CloudflaredContainer,
            });
          if (network) {
            notifySuccess(
              'Network joined',
              `${joinedContainer} connected to ${network}`
            );
          }
        } catch {
          // the error notification is shown by the mutation error handler
          return;
        }
      }
    }

    createMutation.mutate(
      {
        Subdomain: values.subdomain,
        Service: service,
        NoTLSVerify: noTLSVerify,
      },
      {
        onSuccess(route) {
          notifySuccess('Published', `https://${route.Hostname}`);
          resetForm();
          onCreated?.();
        },
      }
    );
  }
}

function InnerForm({
  settings,
  environmentId,
  containers,
  onCancel,
  isLoading,
}: Omit<Props, 'onCreated'> & { isLoading: boolean }) {
  const { values, errors, handleChange, setFieldValue, isValid } =
    useFormikContext<FormValues>();

  const detailsQuery = useContainer(
    { environmentId: environmentId ?? 0, containerId: values.containerId },
    {
      enabled: values.mode === 'container' && !!environmentId,
      select: (c) => new ContainerDetailsViewModel(c),
    }
  );

  const exposedPorts = Object.keys(
    detailsQuery.data?.Config?.ExposedPorts ?? {}
  )
    .filter((p) => p.endsWith('/tcp'))
    .map((p) => parseInt(p, 10))
    .filter((p) => !Number.isNaN(p));

  const containerName = detailsQuery.data
    ? trimContainerName(detailsQuery.data.Name)
    : '<container>';

  const preview =
    values.mode === 'container'
      ? `${values.scheme}://${containerName}:${values.port || '?'}`
      : values.service || '<destination>';

  return (
    <Form className="form-horizontal">
      <FormControl
        label="Subdomain"
        inputId="cf_new_subdomain"
        errors={errors.subdomain}
        required
      >
        <div className="input-group">
          <Input
            id="cf_new_subdomain"
            name="subdomain"
            placeholder="myapp"
            value={values.subdomain}
            onChange={handleChange}
            data-cy="cloudflare-new-subdomain"
          />
          <span className="input-group-addon">.{settings.ZoneName}</span>
        </div>
      </FormControl>

      <FormControl label="Destination" inputId="cf_new_mode">
        <ButtonSelector<Mode>
          value={values.mode}
          onChange={(mode) => setFieldValue('mode', mode)}
          options={[
            { value: 'container', label: 'Container', icon: Box },
            { value: 'custom', label: 'Custom', icon: Link2 },
          ]}
          aria-label="Destination type"
        />
      </FormControl>

      {values.mode === 'container' ? (
        <>
          <FormControl
            label="Container"
            inputId="cf_new_container"
            errors={errors.containerId}
            required
          >
            <Select
              id="cf_new_container"
              name="containerId"
              value={values.containerId}
              onChange={(e) => {
                handleChange(e);
                setFieldValue('port', 80);
              }}
              options={[
                { value: '', label: 'Select a container' },
                ...containers.map((c) => ({
                  value: c.Id,
                  label: `${c.Names[0]} (${c.Status})`,
                })),
              ]}
              data-cy="cloudflare-new-container"
            />
          </FormControl>

          <FormControl
            label="Container port"
            inputId="cf_new_port"
            errors={errors.port}
            tooltip="Port the application listens on inside the container (not the port published on the host)."
            required
          >
            <div className="flex flex-wrap items-center gap-2">
              <Select<Scheme>
                className="!w-28"
                name="scheme"
                value={values.scheme}
                onChange={handleChange}
                options={[
                  { value: 'http', label: 'http' },
                  { value: 'https', label: 'https' },
                ]}
                data-cy="cloudflare-new-scheme"
              />
              <Input
                id="cf_new_port"
                type="number"
                min={1}
                max={65535}
                className="!w-28"
                value={values.port}
                onChange={(e) => setFieldValue('port', e.target.valueAsNumber)}
                data-cy="cloudflare-new-port"
              />
              {exposedPorts.map((p) => (
                <button
                  key={p}
                  type="button"
                  className="btn btn-xs btn-light"
                  onClick={() => setFieldValue('port', p)}
                >
                  {p}
                </button>
              ))}
            </div>
          </FormControl>

          <div className="form-group">
            <div className="col-sm-12">
              <SwitchField
                label={`Join "${settings.CloudflaredContainer}" to the container network`}
                labelClass="col-sm-3 col-lg-2"
                checked={values.joinNetwork}
                onChange={(checked) => setFieldValue('joinNetwork', checked)}
                tooltip="The connector must share a network with the container to reach it by name."
                data-cy="cloudflare-new-join-network"
              />
            </div>
          </div>
        </>
      ) : (
        <>
          <FormControl
            label="Destination URL"
            inputId="cf_new_service"
            errors={errors.service}
            required
          >
            <Input
              id="cf_new_service"
              name="service"
              placeholder="http://192.168.0.10:3000"
              value={values.service}
              onChange={handleChange}
              data-cy="cloudflare-new-service"
            />
          </FormControl>
          <div className="mb-3">
            <TextTip color="blue">
              Any address the <b>{settings.CloudflaredContainer}</b> connector
              can reach: LAN IP (<code>http://192.168.0.10:8080</code>),
              container name (<code>http://app:3000</code>),{' '}
              <code>https://</code>, <code>tcp://</code>, <code>ssh://</code> or{' '}
              <code>rdp://</code>.
            </TextTip>
          </div>
        </>
      )}

      {(values.mode === 'custom'
        ? isHttpsService(values.service)
        : values.scheme === 'https') && (
        <div className="mb-3">
          <Checkbox
            id="cf_new_notls"
            label="Ignore the destination certificate (self-signed)"
            checked={values.noTLSVerify}
            onChange={(e) => setFieldValue('noTLSVerify', e.target.checked)}
            bold={false}
            data-cy="cloudflare-new-notls"
          />
        </div>
      )}

      <TextTip color="blue">
        <b>
          {values.subdomain || '<subdomain>'}.{settings.ZoneName}
        </b>{' '}
        → <code>{preview}</code>
      </TextTip>

      <div className="mt-3 flex gap-2">
        <LoadingButton
          isLoading={isLoading}
          loadingText="Publishing..."
          disabled={!isValid}
          icon={Cloud}
          data-cy="cloudflare-new-submit"
        >
          Create route
        </LoadingButton>
        {onCancel && (
          <Button
            color="default"
            onClick={onCancel}
            data-cy="cloudflare-new-cancel"
          >
            Cancel
          </Button>
        )}
      </div>
    </Form>
  );
}

function validation() {
  return object({
    subdomain: string()
      .required('Subdomain is required')
      .matches(SUBDOMAIN_REGEX, 'Use letters, digits and hyphens only'),
    mode: mixed<Mode>().oneOf(['container', 'custom']).required(),
    containerId: string().when('mode', {
      is: 'container',
      then: (schema) => schema.required('Select a container'),
    }),
    scheme: mixed<Scheme>().oneOf(['http', 'https']).required(),
    port: number().when('mode', {
      is: 'container',
      then: (schema) =>
        schema
          .typeError('Port is required')
          .required('Port is required')
          .integer()
          .min(1)
          .max(65535),
    }),
    joinNetwork: boolean(),
    service: string().when('mode', {
      is: 'custom',
      then: (schema) =>
        schema
          .required('Destination URL is required')
          .matches(
            /^(https?|tcp|ssh|rdp):\/\/[^\s/:]+(:\d+)?(\/\S*)?$/i,
            'Use protocol://host:port, e.g. http://192.168.0.10:3000'
          ),
    }),
    noTLSVerify: boolean(),
  });
}
