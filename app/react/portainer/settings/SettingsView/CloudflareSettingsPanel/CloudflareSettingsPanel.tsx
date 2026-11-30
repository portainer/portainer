import { Form, Formik } from 'formik';
import { Cloud } from 'lucide-react';
import { object, string } from 'yup';

import { notifySuccess } from '@/portainer/services/notifications';
import {
  useCloudflareSettings,
  useUpdateCloudflareSettingsMutation,
} from '@/react/portainer/cloudflare/queries';
import {
  CloudflareSettings,
  CloudflareSettingsPayload,
} from '@/react/portainer/cloudflare/types';

import { Widget } from '@@/Widget';
import { TextTip } from '@@/Tip/TextTip';
import { FormControl } from '@@/form-components/FormControl';
import { Input } from '@@/form-components/Input';
import { LoadingButton } from '@@/buttons';

import { CloudflareSetupGuide } from './CloudflareSetupGuide';
import { TunnelConnector } from './TunnelConnector';

export function CloudflareSettingsPanel() {
  const settingsQuery = useCloudflareSettings();

  if (!settingsQuery.data) {
    return null;
  }

  return <CloudflareSettingsForm settings={settingsQuery.data} />;
}

function CloudflareSettingsForm({
  settings,
}: {
  settings: CloudflareSettings;
}) {
  const mutation = useUpdateCloudflareSettingsMutation();

  const initialValues: CloudflareSettingsPayload = {
    APIToken: '',
    AccountID: settings.AccountID,
    TunnelID: settings.TunnelID,
    ZoneID: settings.ZoneID,
  };

  return (
    <Widget id="cloudflare">
      <Widget.Title icon={Cloud} title="Cloudflare Tunnel (Zero Trust)" />
      <Widget.Body>
        <div className="mb-3 space-y-1">
          {settings.Configured && (
            <TextTip color="green">
              Connected to zone <b>{settings.ZoneName}</b>
            </TextTip>
          )}
        </div>

        <CloudflareSetupGuide />

        <Formik
          initialValues={initialValues}
          validationSchema={validation(settings.HasToken)}
          onSubmit={handleSubmit}
          enableReinitialize
        >
          {({ values, errors, handleChange, isValid, dirty }) => (
            <Form className="form-horizontal">
              <FormControl
                label="API token"
                inputId="cloudflare_token"
                errors={errors.APIToken}
                tooltip="Stored on the Portainer server, never sent back to the browser."
                required={!settings.HasToken}
              >
                <Input
                  id="cloudflare_token"
                  name="APIToken"
                  type="password"
                  autoComplete="off"
                  placeholder={
                    settings.HasToken ? '•••••••• (leave empty to keep)' : ''
                  }
                  value={values.APIToken}
                  onChange={handleChange}
                  data-cy="cloudflare-token-input"
                />
              </FormControl>

              <FormControl
                label="Account ID"
                inputId="cloudflare_account"
                errors={errors.AccountID}
                required
              >
                <Input
                  id="cloudflare_account"
                  name="AccountID"
                  value={values.AccountID}
                  onChange={handleChange}
                  data-cy="cloudflare-account-input"
                />
              </FormControl>

              <FormControl
                label="Tunnel ID"
                inputId="cloudflare_tunnel"
                errors={errors.TunnelID}
                tooltip="Leave empty and Portainer creates a tunnel named 'portainer' for you. To reuse an existing tunnel, paste its ID (Networks > Tunnels)."
              >
                <Input
                  id="cloudflare_tunnel"
                  name="TunnelID"
                  placeholder="Leave empty to create a new tunnel automatically"
                  value={values.TunnelID}
                  onChange={handleChange}
                  data-cy="cloudflare-tunnel-input"
                />
              </FormControl>

              <FormControl
                label="Zone ID"
                inputId="cloudflare_zone"
                errors={errors.ZoneID}
                tooltip="Shown in the Overview page of your domain in the Cloudflare dashboard."
                required
              >
                <Input
                  id="cloudflare_zone"
                  name="ZoneID"
                  value={values.ZoneID}
                  onChange={handleChange}
                  data-cy="cloudflare-zone-input"
                />
              </FormControl>

              <LoadingButton
                isLoading={mutation.isLoading}
                loadingText="Validating..."
                disabled={!isValid || (!dirty && settings.Configured)}
                data-cy="cloudflare-save-button"
              >
                Save and validate
              </LoadingButton>
            </Form>
          )}
        </Formik>

        {settings.Configured && (
          <div className="mt-4">
            <TunnelConnector settings={settings} />
          </div>
        )}
      </Widget.Body>
    </Widget>
  );

  function handleSubmit(values: CloudflareSettingsPayload) {
    mutation.mutate(values, {
      onSuccess(data) {
        notifySuccess(
          'Success',
          `Cloudflare connected: zone ${data.ZoneName}${
            data.TunnelName ? `, tunnel ${data.TunnelName}` : ''
          }`
        );
      },
    });
  }
}

function validation(hasToken: boolean) {
  return object({
    APIToken: hasToken
      ? string()
      : string().required('An API token is required'),
    AccountID: string().required('Account ID is required'),
    TunnelID: string(),
    ZoneID: string().required('Zone ID is required'),
  });
}
