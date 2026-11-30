# Configurando o Cloudflare Tunnel (Zero Trust) no Portainer

Este guia mostra onde obter, no painel da Cloudflare, cada valor pedido na seção
**Cloudflare Tunnel (Zero Trust)** das configurações do Portainer, e como subir o
conector `cloudflared` no ambiente.

![Formulário do Portainer](images/01-portainer-formulario.png)

## Resumo: onde fica cada campo

| Campo no Portainer           | Onde obter na Cloudflare                                                        |
| ---------------------------- | ------------------------------------------------------------------------------- |
| **API token**                | Perfil > **Tokens de API** > Criar token (permissões na [seção 3](#3-api-token)) |
| **Account ID**               | URL do painel (`dash.cloudflare.com/<ACCOUNT_ID>/...`) ou bloco **API** da Visão geral do domínio |
| **Tunnel ID**                | **Rede > Túneis** > Criar túnel > campo **ID do túnel**                         |
| **Zone ID**                  | **Domínios** > menu `⋯` do domínio > **Copiar ID da zona**                      |
| **cloudflared container name** | Nome que você deu ao container do `cloudflared` no `docker run`              |

> Os valores reais foram cobertos por tarjas cinzas nas imagens deste guia.

---

## 1. Account ID

O Account ID é um hash de 32 caracteres. Há duas formas simples de obtê-lo:

- **Pela URL**: com qualquer página da conta aberta, a URL tem o formato
  `https://dash.cloudflare.com/<ACCOUNT_ID>/...`. O primeiro trecho depois do domínio é o Account ID.
- **Pela Visão geral do domínio**: em **Domínios**, clique no domínio e role a
  **Visão geral** até o bloco **API**, na coluna da direita. Lá aparecem o **ID da conta** e o **ID da zona**.

## 2. Zone ID

1. No menu lateral, abra **Domínios > Visão geral**.
2. Na linha do domínio, clique no menu `⋯` (à direita).
3. Clique em **Copiar ID da zona**.

![Copiar ID da zona](images/07-zone-id.png)

## 3. API token

O token precisa de **exatamente duas políticas**:

| Política | Recurso                         | Permissão                          |
| -------- | ------------------------------- | ---------------------------------- |
| Conta    | A sua conta                     | **Cloudflare Tunnel**: Editar      |
| Zona     | **Zona específica** > seu domínio | **DNS**: Editar (e **Zona**: Lido, opcional) |

### 3.1 Abrir a criação de token

1. Clique no ícone do usuário (canto superior direito) > **Perfil**.
2. Vá em **Credenciais de API > Tokens de API** > **Criar token**.

![Lista de tokens de API](images/11-token-lista.png)

3. Dê um nome (ex.: `key portainer`) e, em **Políticas**, escolha **Começar do zero** (*Custom*).
   Não use o modelo pronto "Editar DNS de zona": ele não inclui a permissão de túnel.

![Criar token](images/02-token-criar.png)

### 3.2 Política de conta: Cloudflare Tunnel

1. Escolha **Começar com uma política de conta**.
2. Em **Incluir**, troque "Todas as contas" pela **sua conta**.
3. Pesquise `tunnel` e marque **Cloudflare Tunnel > Editar** (o **Lido** é marcado junto).
4. Deixe **Diretório de conectividade** desmarcado.

![Política de conta com Cloudflare Tunnel](images/03-token-politica-conta.png)

Sem usar a pesquisa, a permissão fica no grupo **Cloudflare One / Zero Trust** (contador `2/74`
quando marcada), na linha **Cloudflare Tunnel**:

![Grupo Cloudflare One / Zero Trust](images/13-token-conta-zero-trust.png)

![Linha Cloudflare Tunnel marcada](images/14-token-cloudflare-tunnel.png)

> **Cuidado:** o grupo **DNS e zonas** que aparece *dentro da política de conta* contém permissões
> de nível de conta (ex.: *Account DNS Settings*). Não é ali que se marca o DNS do domínio.

### 3.3 Política de zona: DNS

1. Feche o bloco da política de conta pelo **X** do título (não pela lixeira, e não pelo X dentro do campo da conta).
2. Clique em **Adicionar nova política** > **Adicionar nova política de zona**.

![Adicionar nova política de zona](images/04-token-adicionar-politica-zona.png)

3. Em **Incluir**, troque "Todas as zonas" por **Zona específica** e selecione o seu domínio.

![Selecionar zona específica](images/05-token-zona-especifica.png)

4. Em **DNS e zonas**, marque somente:
   - **DNS**: Lido + **Editar**
   - **Zona**: Lido (opcional, ajuda na validação)

   O contador deve ficar em **3/12**. Não use "Selecionar tudo": isso dá ao token
   controle total sobre a zona (inclusive apagá-la).

![Permissões da política de zona](images/06-token-permissoes-zona.png)

### 3.4 Finalizar

Com os blocos fechados, a lista de políticas deve ficar assim:

![Políticas finais do token](images/12-token-politicas-final.png)

1. Clique em **Continuar até o resumo**. O resumo deve mostrar **dois blocos**:
   - **Conta**: Cloudflare Tunnel Write / Read
   - **Zona `<seu domínio>`**: DNS Write / Read (+ Zone Read)
2. (Recomendado) Em **Expiração do token**, prefira **1 ano** em vez de "Sem expiração".
3. (Opcional) Em **Filtragem de endereço IP do cliente**, restrinja ao IP público do servidor do Portainer.
4. Clique em **Criar token** e **copie o valor imediatamente**: ele só é exibido uma vez.

> Se o token já existe e só falta a política de zona, edite-o em **Tokens de API > `⋯` > Editar**.
> O valor do token não muda.

## 4. Tunnel ID e conector `cloudflared`

Crie um **túnel dedicado** ao Portainer. Não reaproveite um túnel que já publica outros
serviços: o Portainer gerencia as rotas (*public hostnames*) do túnel informado e pode
sobrescrever as rotas existentes.

1. No menu lateral, vá em **Rede > Túneis** > **Criar túnel** > **Cloudflared**.
2. Preencha **Nome do túnel** (ex.: `portainer`). O texto cinza no campo é apenas exemplo.
3. Copie o **ID do túnel**: é o valor do campo **Tunnel ID** no Portainer.
4. Em **Sistema operacional**, escolha **Docker** e copie o comando de **Run tunnel with Docker**.
   O valor depois de `--token` é o *token do túnel* (diferente do API token).

![Criar túnel](images/08-tunel-criar.png)

5. No host do ambiente Docker gerenciado pelo Portainer, crie uma rede definida pelo usuário
   e suba o conector com um nome fixo:

```bash
docker network create cloudflared-net
```

```bash
docker run -d --name cloudflared-portainer --restart unless-stopped --network cloudflared-net cloudflare/cloudflared:latest tunnel --no-autoupdate run --token <TUNNEL_TOKEN>
```

6. Aguarde o **Status da conexão** ficar conectado e clique em **Continuar**.
   Não é preciso cadastrar rotas: o Portainer cria as rotas.

Na página do túnel, o status deve aparecer como **Íntegro**, com 1 réplica ativa e 0 rotas:

![Túnel conectado](images/09-tunel-conectado.png)

Para conferir pelo terminal, os logs devem mostrar `Registered tunnel connection`:

```bash
docker logs cloudflared-portainer
```

Os containers que você quiser publicar precisam estar na mesma rede do conector. O Portainer
faz isso sozinho ao publicar (seção 7), mas também é possível conectar manualmente:

```bash
docker network connect cloudflared-net <container>
```

## 5. cloudflared container name

Informe o mesmo valor usado em `--name` no `docker run` (no exemplo, `cloudflared-portainer`).
O valor padrão `cloudflared` só funciona se o container tiver exatamente esse nome.

## 6. Preencher o Portainer

Em **Settings**, na seção **Cloudflare Tunnel (Zero Trust)**, preencha:

- **API token**: token criado na seção 3
- **Account ID**: seção 1
- **Tunnel ID**: seção 4
- **Zone ID**: seção 2
- **cloudflared container name**: seção 5

Clique em **Save and validate**.

## 7. Publicar um container

Depois de salvar, a página do túnel na Cloudflare mostra **Rotas: 0**. Isso é esperado:
o Portainer só cria uma rota quando um container é publicado.

1. No Portainer, abra **Containers** e clique no container que você quer expor.
2. Na página de detalhes, localize o bloco **Cloudflare Tunnel** e preencha:
   - **Subdomain**: ex. `meuapp`, que vira `meuapp.<seu-dominio>`
   - **Container port** e o protocolo (`http` ou `https`)
   - Mantenha ligado **Join "&lt;cloudflared container&gt;" to this container's network**: o Portainer
     conecta o `cloudflared` à rede do container, sem precisar de `docker network connect`.
3. Clique em **Publish on Cloudflare**.

O hostname aparece na tabela **Public hostname** do bloco. Na Cloudflare, o túnel passa a mostrar
**Rotas: 1** e surge um registro DNS do tipo **Túnel** para `meuapp.<seu-dominio>`.

Para despublicar, clique em **Remove** na linha do hostname: o Portainer remove a rota do túnel e
apaga o registro DNS.

## Problemas comuns

### `Unauthorized to access requested resource (code 9109)`

![Erro 9109 no Portainer](images/10-portainer-erro-9109.png)

O token não tem a permissão necessária. Normalmente falta a **política de zona com DNS: Editar**
(seção 3.3), ou a zona selecionada não é a do **Zone ID** informado. Edite o token, confira o
resumo com os dois blocos e clique em **Save and validate** de novo.

### Container do `cloudflared` não encontrado

O campo **cloudflared container name** não bate com o nome do container. Confira com:

```bash
docker ps --filter ancestor=cloudflare/cloudflared --format '{{.Names}}'
```

### Token do túnel exposto

Se o token do túnel vazar, na página do túnel use **Atualizar token > Rotacionar token**
e recrie o container `cloudflared` com o novo token.
