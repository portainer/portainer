import { PropsWithChildren, ReactNode } from 'react';

import tokenList from '@/assets/images/cloudflare-tunnel/11-token-lista.png';
import tokenCreate from '@/assets/images/cloudflare-tunnel/02-token-criar.png';
import tokenAccountPolicy from '@/assets/images/cloudflare-tunnel/03-token-politica-conta.png';
import tokenAddZonePolicy from '@/assets/images/cloudflare-tunnel/04-token-adicionar-politica-zona.png';
import tokenSpecificZone from '@/assets/images/cloudflare-tunnel/05-token-zona-especifica.png';
import tokenZonePermissions from '@/assets/images/cloudflare-tunnel/06-token-permissoes-zona.png';
import tokenFinalPolicies from '@/assets/images/cloudflare-tunnel/12-token-politicas-final.png';
import zoneId from '@/assets/images/cloudflare-tunnel/07-zone-id.png';
import tunnelCreate from '@/assets/images/cloudflare-tunnel/08-tunel-criar.png';
import tunnelConnected from '@/assets/images/cloudflare-tunnel/09-tunel-conectado.png';

import { FormSection } from '@@/form-components/FormSection';
import { TextTip } from '@@/Tip/TextTip';
import { CopyButton } from '@@/buttons';

// keep in sync with defaultConnectorName in api/http/handler/cloudflare/connector.go
const CONNECTOR_NAME = 'cloudflared-portainer';
const CONNECTOR_NETWORK = 'cloudflared-net';

const NETWORK_COMMAND = `docker network create ${CONNECTOR_NETWORK}`;
const CONNECTOR_COMMAND = `docker run -d --name ${CONNECTOR_NAME} --restart unless-stopped --network ${CONNECTOR_NETWORK} cloudflare/cloudflared:latest tunnel --no-autoupdate run --token <TUNNEL_TOKEN>`;

interface Props {
  /** open the guide by default */
  defaultOpen?: boolean;
}

export function CloudflareSetupGuide({ defaultOpen = false }: Props) {
  return (
    <FormSection
      title="Step-by-step setup (about 5 minutes)"
      titleSize="sm"
      isFoldable
      defaultFolded={!defaultOpen}
      className="mb-4"
    >
      <div className="space-y-6 text-sm">
        <Overview />

        <Step number={1} title="Copy the Account ID and the Zone ID">
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              In the Cloudflare dashboard, click <b>Domains</b>.
            </li>
            <li>Click your domain to open its overview.</li>
            <li>
              Scroll to the <b>API</b> block in the right column: it shows the{' '}
              <b>Account ID</b> and the <b>Zone ID</b>.
            </li>
          </ol>
          <Hint>
            Shortcut: the Zone ID is also available from the <code>⋯</code> menu
            of the domain, in <b>Copy zone ID</b>.
          </Hint>
          <Screenshot src={zoneId} alt="Copy zone ID" />
          <Done>Account ID and Zone ID pasted in the form below.</Done>
        </Step>

        <Step number={2} title="Create the API token">
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              Click the user icon (top right) and go to{' '}
              <b>Profile &gt; API Tokens &gt; Create token</b>.
            </li>
            <li>
              Choose <b>Create custom token</b>. Do not use the &quot;Edit zone
              DNS&quot; template: it lacks the tunnel permission.
            </li>
            <li>Add exactly the two policies of the table:</li>
          </ol>

          <table className="table-bordered !mb-0 table max-w-3xl">
            <thead>
              <tr>
                <th>Policy</th>
                <th>Include</th>
                <th>Permissions</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>
                  <b>Account</b>
                </td>
                <td>your account</td>
                <td>
                  <b>Cloudflare Tunnel: Edit</b> (search for <code>tunnel</code>
                  )
                </td>
              </tr>
              <tr>
                <td>
                  <b>Zone</b>
                </td>
                <td>
                  <b>Specific zone</b> and your domain
                </td>
                <td>
                  <b>DNS: Edit</b> and <b>Zone: Read</b>
                </td>
              </tr>
            </tbody>
          </table>

          <ol className="list-decimal space-y-1 pl-5" start={4}>
            <li>
              To add the second policy, close the first one with the <b>X</b> of
              its title and click <b>Add new policy &gt; zone policy</b>.
            </li>
            <li>
              Click <b>Continue to summary</b>, then <b>Create token</b>.
            </li>
            <li>
              Copy the token and paste it in the <i>API token</i> field.{' '}
              <b>It is only shown once.</b>
            </li>
          </ol>

          <TextTip color="orange">
            Most common mistake: checking DNS inside the <b>account</b> policy.
            The DNS permission of the domain only exists in the <b>zone</b>{' '}
            policy. Without it, saving fails with error 9109.
          </TextTip>

          <ScreenshotGroup
            label="Show screenshots of each token screen"
            images={[
              { src: tokenList, alt: '1. API tokens list' },
              { src: tokenCreate, alt: '2. Create custom token' },
              {
                src: tokenAccountPolicy,
                alt: '3. Account policy with Cloudflare Tunnel: Edit',
              },
              { src: tokenAddZonePolicy, alt: '4. Add a zone policy' },
              { src: tokenSpecificZone, alt: '5. Specific zone' },
              { src: tokenZonePermissions, alt: '6. DNS: Edit and Zone: Read' },
            ]}
          />
          <Screenshot src={tokenFinalPolicies} alt="Final token policies" />
          <Done>
            The token shows 2 policies: <b>Account</b> (Cloudflare Tunnel) and{' '}
            <b>Zone</b> (DNS and Zone).
          </Done>
        </Step>

        <Step number={3} title="Save: Portainer creates the tunnel">
          <p>
            Leave <i>Tunnel ID</i> <b>empty</b> and click{' '}
            <b>Save and validate</b>. Portainer checks the token and the domain
            and creates a tunnel named <code>portainer</code> in Cloudflare. You
            do not need to open the Cloudflare tunnels page.
          </p>
          <Done>
            <b>Connected to zone &lt;your domain&gt;</b> shows in green, and the{' '}
            <b>Tunnel connector</b> block appears below the form.
          </Done>
        </Step>

        <Step number={4} title="Start the connector in one click">
          <p>
            In the <b>Tunnel connector</b> block, pick the Docker environment
            running your containers and click <b>Start connector</b>. Portainer
            pulls the image and creates the <code>{CONNECTOR_NAME}</code>{' '}
            container on the <code>{CONNECTOR_NETWORK}</code> network with the
            tunnel token. No terminal needed.
          </p>
          <Done>
            The tunnel status switches from <b>Waiting for connector</b> to{' '}
            <b>Connected</b> within a few seconds.
          </Done>
        </Step>

        <Step number={5} title="Publish a container">
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              Open <b>Containers</b> and click the container to expose.
            </li>
            <li>
              In the <b>Cloudflare Tunnel</b> block, type the subdomain (e.g.{' '}
              <code>myapp</code>) and the port the app listens on inside the
              container.
            </li>
            <li>
              Keep <b>Join &quot;{CONNECTOR_NAME}&quot;</b> enabled: Portainer
              puts the connector and the container on a shared network.
            </li>
            <li>
              Click <b>Publish on Cloudflare</b>.
            </li>
          </ol>
          <Done>
            <code>https://myapp.&lt;your domain&gt;</code> shows in the table
            and opens the app. All routes can be managed in{' '}
            <b>Administration &gt; Cloudflare Tunnel</b>.
          </Done>
        </Step>

        <Advanced />

        <Troubleshooting />
      </div>
    </FormSection>
  );
}

function Overview() {
  return (
    <div className="space-y-2">
      <p>
        <b>How it works:</b> a <code>cloudflared</code> container runs on your
        server and keeps an outbound connection to Cloudflare. When you publish
        a container, Portainer creates the subdomain and tells the tunnel to
        forward its traffic to that container. No port needs to be opened.
      </p>
      <p>
        You only copy 3 values from Cloudflare. Portainer creates the tunnel and
        the connector:
      </p>
      <table className="table-bordered !mb-0 table max-w-3xl">
        <thead>
          <tr>
            <th>Field</th>
            <th>Where to find it</th>
            <th>Step</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>Account ID</td>
            <td>Domains &gt; your domain &gt; API block</td>
            <td>1</td>
          </tr>
          <tr>
            <td>Zone ID</td>
            <td>Domains &gt; your domain &gt; API block</td>
            <td>1</td>
          </tr>
          <tr>
            <td>API token</td>
            <td>Profile &gt; API Tokens &gt; Create token</td>
            <td>2</td>
          </tr>
          <tr>
            <td>Tunnel ID</td>
            <td>leave empty, Portainer creates it</td>
            <td>3</td>
          </tr>
        </tbody>
      </table>
    </div>
  );
}

function Advanced() {
  return (
    <details className="rounded border border-solid border-gray-5 px-3 py-2">
      <summary className="cursor-pointer font-medium">
        Optional: reuse an existing tunnel or run the connector from a terminal
      </summary>
      <div className="mt-2 space-y-2">
        <p>
          <b>Existing tunnel:</b> in <b>Networks &gt; Tunnels</b>, copy the{' '}
          <b>Tunnel ID</b> and paste it in the <i>Tunnel ID</i> field. The
          tunnel must have been created from the dashboard (not with{' '}
          <code>cloudflared tunnel create</code>). Prefer a tunnel dedicated to
          Portainer.
        </p>
        <p>
          On the Cloudflare tunnel creation page, you do not need to wait for
          the connection: copy the ID and leave the page. The{' '}
          <b>Start connector</b> button does the rest.
        </p>
        <Screenshot src={tunnelCreate} alt="Tunnel creation page" />
        <p>
          <b>Connector from a terminal:</b> instead of the button, run the
          commands below on the server, replacing{' '}
          <code>&lt;TUNNEL_TOKEN&gt;</code> with the value after{' '}
          <code>--token</code> in the Docker command of the tunnel page.
        </p>
        <Command text={NETWORK_COMMAND} />
        <Command text={CONNECTOR_COMMAND} />
        <Screenshot src={tunnelConnected} alt="Healthy tunnel in Cloudflare" />
      </div>
    </details>
  );
}

function Troubleshooting() {
  return (
    <div className="space-y-2">
      <h4 className="text-sm font-semibold">Something went wrong?</h4>
      <Problem title="Unauthorized to access requested resource (code 9109)">
        The token lacks a permission, almost always the <b>zone</b> policy with{' '}
        <b>DNS: Edit</b> (step 2), or the domain selected in the token is not
        the one of the Zone ID. Edit the token in{' '}
        <b>API Tokens &gt; ⋯ &gt; Edit</b> (its value does not change) and save
        again here.
      </Problem>
      <Problem title="Tunnel creation fails: name already exists">
        A tunnel named <code>portainer</code> already exists in your account.
        Copy its ID in <b>Networks &gt; Tunnels</b> and paste it in the{' '}
        <i>Tunnel ID</i> field, or delete the old tunnel.
      </Problem>
      <Problem title="The status stays on Waiting for connector or Down">
        Click <b>Recreate connector</b>. If it persists, check the logs of the{' '}
        <code>{CONNECTOR_NAME}</code> container in <b>Containers</b>: they
        should show <code>Registered tunnel connection</code>. The server needs
        outbound internet access (port 7844).
      </Problem>
      <Problem title="The subdomain opens with a 502 error">
        The connector cannot reach the container. Check the port and that the
        container is on a user-defined network (the default <code>bridge</code>{' '}
        network does not resolve container names).
      </Problem>
    </div>
  );
}

function Step({
  number,
  title,
  children,
}: PropsWithChildren<{ number: number; title: string }>) {
  return (
    <div className="flex gap-3">
      <span className="flex h-7 w-7 flex-none items-center justify-center rounded-full bg-blue-8 text-sm font-semibold text-white">
        {number}
      </span>
      <div className="min-w-0 flex-1 space-y-2">
        <h4 className="!mt-1 text-sm font-semibold">{title}</h4>
        {children}
      </div>
    </div>
  );
}

function Done({ children }: { children: ReactNode }) {
  return (
    <TextTip color="green">
      <b>Done when:</b> {children}
    </TextTip>
  );
}

function Hint({ children }: { children: ReactNode }) {
  return <TextTip color="blue">{children}</TextTip>;
}

function Problem({ title, children }: PropsWithChildren<{ title: string }>) {
  return (
    <details className="rounded border border-solid border-gray-5 px-3 py-2">
      <summary className="cursor-pointer font-medium">{title}</summary>
      <div className="mt-2 space-y-2">{children}</div>
    </details>
  );
}

function Command({ text }: { text: string }) {
  return (
    <div className="flex max-w-3xl items-start gap-2">
      <pre className="!m-0 min-w-0 flex-1 whitespace-pre-wrap break-all text-xs">
        {text}
      </pre>
      <CopyButton
        copyText={text}
        color="light"
        data-cy="cloudflare-guide-copy-command"
      >
        Copy
      </CopyButton>
    </div>
  );
}

function Screenshot({ src, alt }: { src: string; alt: string }) {
  return (
    <details>
      <summary className="cursor-pointer text-xs text-blue-8">
        Show screenshot: {alt}
      </summary>
      <ScreenshotImage src={src} alt={alt} />
    </details>
  );
}

function ScreenshotGroup({
  label,
  images,
}: {
  label: string;
  images: Array<{ src: string; alt: string }>;
}) {
  return (
    <details>
      <summary className="cursor-pointer text-xs text-blue-8">{label}</summary>
      <div className="mt-2 space-y-4">
        {images.map((image) => (
          <figure key={image.src} className="!m-0 space-y-1">
            <figcaption className="text-xs font-medium">{image.alt}</figcaption>
            <ScreenshotImage src={image.src} alt={image.alt} />
          </figure>
        ))}
      </div>
    </details>
  );
}

function ScreenshotImage({ src, alt }: { src: string; alt: string }) {
  return (
    <a href={src} target="_blank" rel="noopener noreferrer">
      <img
        src={src}
        alt={alt}
        loading="lazy"
        className="mt-2 w-full max-w-3xl rounded border border-solid border-gray-5 object-contain"
      />
    </a>
  );
}
