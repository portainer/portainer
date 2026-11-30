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
const CONNECTOR_COMMAND = `docker run -d --name ${CONNECTOR_NAME} --restart unless-stopped --network ${CONNECTOR_NETWORK} cloudflare/cloudflared:latest tunnel --no-autoupdate run --token <TOKEN_DO_TUNEL>`;

interface Props {
  /** open the guide by default, e.g. while the integration is not configured */
  defaultOpen?: boolean;
}

export function CloudflareSetupGuide({ defaultOpen = false }: Props) {
  return (
    <FormSection
      title="Passo a passo: como configurar (cerca de 5 minutos)"
      titleSize="sm"
      isFoldable
      defaultFolded={!defaultOpen}
      className="mb-4"
    >
      <div className="space-y-6 text-sm">
        <Overview />

        <Step number={1} title="Copie o Account ID e o Zone ID">
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              Entre no painel da Cloudflare e clique em <b>Domínios</b>.
            </li>
            <li>Clique no seu domínio para abrir a Visão geral.</li>
            <li>
              Role até o bloco <b>API</b>, na coluna da direita. Lá estão o{' '}
              <b>ID da conta</b> (campo <i>Account ID</i>) e o <b>ID da zona</b>{' '}
              (campo <i>Zone ID</i>).
            </li>
          </ol>
          <Hint>
            Atalho: o Zone ID também sai pelo menu <code>⋯</code> do domínio, em{' '}
            <b>Copiar ID da zona</b>.
          </Hint>
          <Screenshot src={zoneId} alt="Copiar ID da zona" />
          <Done>Account ID e Zone ID colados no formulário abaixo.</Done>
        </Step>

        <Step number={2} title="Crie o API token">
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              Clique no ícone de usuário (canto superior direito) e vá em{' '}
              <b>Perfil &gt; Tokens de API &gt; Criar token</b>.
            </li>
            <li>
              Escolha <b>Começar do zero</b>. Não use o modelo &quot;Editar DNS
              de zona&quot;: ele não tem a permissão de túnel.
            </li>
            <li>Crie as duas políticas da tabela, nada além disso:</li>
          </ol>

          <table className="table-bordered !mb-0 table max-w-3xl">
            <thead>
              <tr>
                <th>Política</th>
                <th>Em &quot;Incluir&quot;, escolha</th>
                <th>Marque</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>
                  <b>Conta</b>
                </td>
                <td>a sua conta</td>
                <td>
                  <b>Cloudflare Tunnel: Editar</b> (pesquise <code>tunnel</code>
                  )
                </td>
              </tr>
              <tr>
                <td>
                  <b>Zona</b>
                </td>
                <td>
                  <b>Zona específica</b> e o seu domínio
                </td>
                <td>
                  <b>DNS: Editar</b> e <b>Zona: Lido</b>
                </td>
              </tr>
            </tbody>
          </table>

          <ol className="list-decimal space-y-1 pl-5" start={4}>
            <li>
              Para criar a segunda política, feche o bloco da primeira pelo{' '}
              <b>X</b> do título e clique em{' '}
              <b>Adicionar nova política &gt; política de zona</b>.
            </li>
            <li>
              Clique em <b>Continuar até o resumo</b> e depois em{' '}
              <b>Criar token</b>.
            </li>
            <li>
              Copie o token e cole no campo <i>API token</i>.{' '}
              <b>Ele só aparece uma vez.</b>
            </li>
          </ol>

          <TextTip color="orange">
            Erro mais comum: marcar DNS dentro da política de <b>conta</b>. A
            permissão de DNS do domínio só existe na política de <b>zona</b>.
            Sem ela, o Portainer mostra o erro 9109.
          </TextTip>

          <ScreenshotGroup
            label="Ver prints de cada tela do token"
            images={[
              { src: tokenList, alt: '1. Lista de tokens de API' },
              { src: tokenCreate, alt: '2. Criar token: começar do zero' },
              {
                src: tokenAccountPolicy,
                alt: '3. Política de conta com Cloudflare Tunnel: Editar',
              },
              {
                src: tokenAddZonePolicy,
                alt: '4. Adicionar nova política de zona',
              },
              { src: tokenSpecificZone, alt: '5. Zona específica' },
              {
                src: tokenZonePermissions,
                alt: '6. DNS: Editar e Zona: Lido',
              },
            ]}
          />
          <Screenshot
            src={tokenFinalPolicies}
            alt="Como as políticas devem ficar no final"
          />
          <Done>
            A tela do token mostra 2 políticas: <b>Conta</b> (Cloudflare Tunnel)
            e <b>Zona</b> (DNS e Zone).
          </Done>
        </Step>

        <Step number={3} title="Salve: o Portainer cria o túnel para você">
          <p>
            Deixe o campo <i>Tunnel ID</i> <b>vazio</b> e clique em{' '}
            <b>Save and validate</b>. O Portainer testa o token e o domínio e
            cria na Cloudflare um túnel chamado <code>portainer</code>. Você não
            precisa abrir a tela de túneis da Cloudflare.
          </p>
          <Done>
            Aparece em verde <b>Connected to zone &lt;seu domínio&gt;</b> e,
            abaixo do formulário, o bloco <b>Conector do túnel</b>.
          </Done>
        </Step>

        <Step number={4} title="Inicie o conector com um clique">
          <p>
            No bloco <b>Conector do túnel</b>, escolha o ambiente Docker onde
            estão os seus containers e clique em <b>Iniciar conector</b>. O
            Portainer baixa a imagem e cria o container{' '}
            <code>{CONNECTOR_NAME}</code> na rede{' '}
            <code>{CONNECTOR_NETWORK}</code>, já com o token do túnel. Nada de
            terminal.
          </p>
          <Done>
            O status do túnel muda de <b>Aguardando conector</b> para{' '}
            <b>Conectado</b> (leva alguns segundos).
          </Done>
        </Step>

        <Step number={5} title="Publique um container">
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              Abra <b>Containers</b> e clique no container que você quer expor.
            </li>
            <li>
              No bloco <b>Cloudflare Tunnel</b>, digite o subdomínio (por
              exemplo <code>meuapp</code>) e a porta do app dentro do container.
            </li>
            <li>
              Deixe ligada a opção <b>Join &quot;{CONNECTOR_NAME}&quot;</b>: o
              Portainer coloca o conector na rede do container sozinho.
            </li>
            <li>
              Clique em <b>Publish on Cloudflare</b>.
            </li>
          </ol>
          <Done>
            O endereço <code>https://meuapp.&lt;seu domínio&gt;</code> aparece
            na tabela e abre o app. Para despublicar, clique em <b>Remove</b>.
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
        <b>Como funciona:</b> um container <code>cloudflared</code> roda no seu
        servidor e mantém uma conexão de saída com a Cloudflare. Quando você
        publica um container, o Portainer cria o subdomínio e diz ao túnel para
        mandar o tráfego até esse container. Não precisa abrir portas no
        roteador.
      </p>
      <p>
        Você só copia 3 valores da Cloudflare. O túnel e o conector o Portainer
        cria sozinho:
      </p>
      <table className="table-bordered !mb-0 table max-w-3xl">
        <thead>
          <tr>
            <th>Campo</th>
            <th>Onde está</th>
            <th>Passo</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td>Account ID</td>
            <td>Domínios &gt; seu domínio &gt; bloco API</td>
            <td>1</td>
          </tr>
          <tr>
            <td>Zone ID</td>
            <td>Domínios &gt; seu domínio &gt; bloco API</td>
            <td>1</td>
          </tr>
          <tr>
            <td>API token</td>
            <td>Perfil &gt; Tokens de API &gt; Criar token</td>
            <td>2</td>
          </tr>
          <tr>
            <td>Tunnel ID</td>
            <td>deixe vazio, o Portainer cria</td>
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
        Opcional: usar um túnel que já existe ou subir o conector pelo terminal
      </summary>
      <div className="mt-2 space-y-2">
        <p>
          <b>Túnel existente:</b> em <b>Rede &gt; Túneis</b>, copie o{' '}
          <b>ID do túnel</b> e cole no campo <i>Tunnel ID</i>. O túnel precisa
          ter sido criado pelo painel (não pelo comando{' '}
          <code>cloudflared tunnel create</code>). Prefira um túnel só para o
          Portainer.
        </p>
        <p>
          Na tela de criação de túnel da Cloudflare, você não precisa esperar a
          mensagem &quot;Aguardando conexão&quot;: copie o ID e pode sair da
          tela. O botão <b>Iniciar conector</b> faz o resto.
        </p>
        <Screenshot src={tunnelCreate} alt="Tela de criação do túnel" />
        <p>
          <b>Conector pelo terminal:</b> se preferir não usar o botão, rode no
          servidor os comandos abaixo, trocando{' '}
          <code>&lt;TOKEN_DO_TUNEL&gt;</code> pelo texto que vem depois de{' '}
          <code>--token</code> no comando Docker da tela do túnel.
        </p>
        <Command text={NETWORK_COMMAND} />
        <Command text={CONNECTOR_COMMAND} />
        <Screenshot src={tunnelConnected} alt="Túnel íntegro na Cloudflare" />
      </div>
    </details>
  );
}

function Troubleshooting() {
  return (
    <div className="space-y-2">
      <h4 className="text-sm font-semibold">Deu erro?</h4>
      <Problem title="Unauthorized to access requested resource (code 9109)">
        Falta permissão no token. Quase sempre é a política de <b>zona</b> com{' '}
        <b>DNS: Editar</b> (passo 2), ou o domínio escolhido no token não é o
        mesmo do Zone ID. Edite o token em{' '}
        <b>Tokens de API &gt; ⋯ &gt; Editar</b> (o valor do token não muda) e
        salve de novo aqui.
      </Problem>
      <Problem title="Erro ao criar o túnel: nome já existe">
        Já existe um túnel chamado <code>portainer</code> na sua conta. Copie o
        ID dele em <b>Rede &gt; Túneis</b> e cole no campo <i>Tunnel ID</i>, ou
        apague o túnel antigo.
      </Problem>
      <Problem title="O status fica em Aguardando conector ou Desconectado">
        Clique em <b>Recriar conector</b>. Se continuar, veja os logs do
        container <code>{CONNECTOR_NAME}</code> em <b>Containers</b>. O normal é
        aparecer <code>Registered tunnel connection</code>. O servidor precisa
        de acesso de saída à internet (porta 7844).
      </Problem>
      <Problem title="O subdomínio abre, mas dá erro 502">
        O conector não alcança o container. Confira a porta informada e se o
        container está numa rede criada por você (a rede <code>bridge</code>{' '}
        padrão não funciona).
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
      <b>Pronto quando:</b> {children}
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
        Copiar
      </CopyButton>
    </div>
  );
}

function Screenshot({ src, alt }: { src: string; alt: string }) {
  return (
    <details>
      <summary className="cursor-pointer text-xs text-blue-8">
        Ver print: {alt}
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
