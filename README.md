# Huawei Health → OpenBot

Coletor de passos diários para uma conta Huawei. A cada hora, por padrão, consulta hoje e os dois dias anteriores no Health Kit. Disponibiliza os dados por MCP e pode enviar um POST para cada total novo ou alterado. Os totais do dia atual são parciais. O serviço usa o total agregado retornado pelo Huawei Health, que pode incluir outras fontes da mesma conta.

## Consultar sob demanda via MCP

1. Gere um token com `openssl rand -hex 32`, coloque-o em `MCP_TOKEN` no `.env` e recrie o contêiner com `docker compose up -d --build` após autorizar a Huawei. Você pode deixar `WEBHOOK_URL` vazio se quiser usar apenas o MCP.
2. Coloque o host de ferramentas do agente na mesma rede Docker do coletor. Registre um servidor **MCP Streamable HTTP** com URL `http://health-bridge:8080/mcp` e cabeçalho `Authorization: Bearer <MCP_TOKEN>`. O Compose deixa a porta sem publicação no host. Se o agente roda diretamente no host da VPS, você pode adicionar `ports: ["127.0.0.1:8080:8080"]` ao serviço e usar `http://127.0.0.1:8080/mcp`. Use HTTPS se a conexão passar por outra máquina.
3. Habilite a ferramenta **`consultar_passos`** para o agente e peça, por exemplo, “Quantos passos dei nos últimos sete dias?”. Para um intervalo explícito, passe `data_inicio` e `data_fim` em formato `AAAA-MM-DD`, até 31 dias por consulta. O agente recebe os passos por dia, o fuso e quando ocorreu a última sincronização.

A ferramenta consulta o cache local, inclusive durante falhas de entrega do webhook. O cache retém até 90 dias de dados coletados. Na primeira sincronização, o coletor consulta apenas os três dias da janela normal, então dias anteriores aparecem com `steps: null`. O dia atual vem marcado como parcial. O agente usa o token do MCP e o coletor guarda as credenciais da Huawei.

Para validar a ferramenta de dentro da rede Docker, envie `tools/list` com um cliente MCP ou com `curl`:

```sh
curl http://health-bridge:8080/mcp \
  -H "Authorization: Bearer $MCP_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

O nome dos campos de configuração do servidor MCP varia por distribuição do OpenBot. O modo de webhook `meetopenbot` e o suporte a MCP no agente são integrações independentes. [Transporte MCP Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)

## Produção no Dokploy

Crie um serviço do tipo **Docker Compose**, selecione o repositório `AlineAlves0201/gt5-mcp`, a branch `main` e o Compose Path `./docker-compose.dokploy.yml`. Em **Environment**, cadastre as variáveis antes do primeiro deploy. O Dokploy grava essa configuração em `.env` no diretório do Compose, e o arquivo de produção a carrega no contêiner. [Docker Compose no Dokploy](https://docs.dokploy.com/docs/core/docker-compose)

| Variável | Valor em produção |
| --- | --- |
| `HUAWEI_CLIENT_ID` | ID do app de servidor aprovado pela Huawei. |
| `HUAWEI_CLIENT_SECRET` | Segredo do app de servidor. |
| `HUAWEI_REDIRECT_URI` | URL HTTPS cadastrada no app Huawei, idêntica à usada na autorização. Use um callback sob seu controle que não registre a query. O callback OAuth e a URL MCP são endereços distintos. |
| `MCP_TOKEN` | Token próprio do MCP, gerado com `openssl rand -hex 32`. Use o mesmo valor no cabeçalho do cliente MCP. |
| `HEALTH_TIMEZONE` | Fuso dos dados. Padrão `America/Sao_Paulo`. |
| `POLL_INTERVAL` | Intervalo de coleta. Padrão `1h`, mínimo `1m`. |
| `HUAWEI_SCOPE` | Opcional. Escopo de leitura de passos aprovado, caso seja diferente do padrão documentado abaixo. |
| `GT5_DOCKER_NETWORK` | Opcional. Nome de uma rede existente compartilhada com o OpenBot. Padrão `dokploy-network`. |
| `WEBHOOK_URL` | Opcional. URL do receptor. Deixe vazio para usar apenas MCP. |
| `WEBHOOK_FORMAT` | Opcional. `generic`, `meetopenbot` ou `nightly-openbot`. |
| `OPENBOT_WEBHOOK_SECRET` | Obrigatório no modo `nightly-openbot` quando o webhook estiver ativo. Use o segredo da rotina. |
| `WEBHOOK_BEARER_TOKEN` | Opcional. Preencha se o receptor do webhook exigir bearer token. |
| `OPENBOT_AGENT_ID`, `OPENBOT_CHANNEL_ID`, `OPENBOT_THREAD_ID` | Opcionais. Direcionamento no modo `meetopenbot`. |

Mantenha os valores reais no Dokploy e compartilhe com o OpenBot apenas o token MCP. Conecte o serviço que executa as ferramentas do OpenBot à mesma rede Docker e registre `http://gt5-mcp:8080/mcp` com `Authorization: Bearer <MCP_TOKEN>`. Mantenha **Domains** vazio para usar o endereço interno, sem publicar porta na VPS.

### Primeira autorização

Faça o primeiro deploy para construir a imagem e criar o volume. Até a autorização OAuth, o coletor pode reiniciar com a mensagem `execute authorize primeiro`. Pelo SSH da VPS, localize o diretório e o nome do projeto Compose do contêiner do Dokploy:

```sh
docker ps -a --filter label=com.docker.compose.service=health-bridge --format '{{.Names}}'
# Substitua NOME_DO_CONTAINER pelo contêiner deste deploy.
docker inspect --format '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' NOME_DO_CONTAINER
docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' NOME_DO_CONTAINER
```

No diretório retornado, use o nome retornado no lugar de `NOME_DO_PROJETO`. Isso garante que a autorização use o volume criado pelo Dokploy.

```sh
docker compose -p NOME_DO_PROJETO -f docker-compose.dokploy.yml stop health-bridge
docker compose -p NOME_DO_PROJETO -f docker-compose.dokploy.yml run --rm health-bridge authorize
docker compose -p NOME_DO_PROJETO -f docker-compose.dokploy.yml start health-bridge
```

Abra o link OAuth exibido no terminal e cole a URL completa de retorno quando solicitado. Veja os logs no Dokploy e teste `consultar_passos` no agente. Preserve o volume `health-state` nos redeploys. Para reautorizar, repita os três comandos usando o mesmo projeto.

## Configurar o webhook na VPS

No diretório extraído, execute `cp .env.example .env` e preencha o arquivo. Mantenha o `.env` privado. Use uma única instância do coletor.

- **Destino genérico.** Configure `WEBHOOK_URL` e deixe `WEBHOOK_FORMAT=generic`. O destino precisa aceitar um POST JSON. Se exigir bearer token, preencha `WEBHOOK_BEARER_TOKEN`.
- **meetopenbot/openbot.** Configure `WEBHOOK_FORMAT=meetopenbot` e use o endpoint `/api/publish` da sua instância. O corpo segue o formato documentado de `agent:invoke`. Os campos opcionais `OPENBOT_AGENT_ID`, `OPENBOT_CHANNEL_ID` e `OPENBOT_THREAD_ID` direcionam a entrega. Use um destino em rede privada ou HTTPS.
- **nightly-labs/openbot.** Configure `WEBHOOK_FORMAT=nightly-openbot`, a URL HTTPS da rotina em `WEBHOOK_URL` e o segredo completo em `OPENBOT_WEBHOOK_SECRET`. O coletor assina o corpo com HMAC-SHA256 e envia os cabeçalhos nativos do OpenBot. A rotina pode filtrar `huawei.steps.updated`; para testar com `demo`, use uma rotina que também aceite `huawei.steps.demo`. Confira o histórico da rotina após o POST. [Webhooks do Nightly Labs OpenBot](https://github.com/nightly-labs/openbot/blob/main/docs/webhooks.md)
- **Outras distribuições do OpenBot.** Use o formato genérico com um receptor que aceite o JSON ou um adaptador para a API da sua distribuição.

Se o OpenBot estiver em outro projeto Compose, coloque os dois serviços na mesma rede Docker e use o nome ou alias do contêiner no URL. O `localhost` de dentro do coletor aponta para o próprio coletor.

Teste a entrega com dados fictícios, de preferência em um agente ou canal de teste. Esse comando pode invocar o agente.

```sh
docker compose build
docker compose run --rm health-bridge demo
```

## Conectar a conta Huawei

1. Obtenha um app de servidor com a permissão de leitura do Health Kit aprovada. Preencha `HUAWEI_CLIENT_ID`, `HUAWEI_CLIENT_SECRET` e `HUAWEI_REDIRECT_URI`. Use o mesmo URL HTTPS cadastrado no portal. O coletor inicia o OAuth no terminal e recebe manualmente a URL de retorno. Use um callback sob seu controle que não registre a query, pois ela contém o código de autorização.
2. Ative a sincronização com a nuvem e autorize o compartilhamento com o Health Kit no Huawei Health. Pare o coletor se estiver rodando e execute `docker compose run --rm health-bridge authorize`. Abra o link impresso, autorize com a conta do relógio e cole a URL completa do redirecionamento no terminal assim que ela aparecer. O comando valida o estado da autorização e salva o refresh token no volume Docker.
3. Rode `docker compose up -d` e acompanhe `docker compose logs -f health-bridge`. Compare os passos de um dia com o Huawei Health. Se precisar autorizar novamente, rode `docker compose stop health-bridge`, refaça a autorização e suba o serviço.

O escopo inicial é `https://www.huawei.com/healthkit/extend/sport.read`. Se a Huawei conceder outro escopo aplicável ao endpoint de passos, informe-o em `HUAWEI_SCOPE` no `.env`.

## Contrato do webhook genérico

```json
{"id":"<id-do-evento>","type":"huawei.steps.updated","date":"2026-12-05","timezone":"America/Sao_Paulo","steps":4321}
```

Qualquer HTTP 2xx confirma a entrega. Falhas são tentadas novamente na próxima consulta, enquanto a data estiver na janela de três dias. O coletor registra os totais aceitos no volume Docker. Um timeout após o receptor aceitar a requisição pode causar reenvio. Para deduplicar tentativas, use o cabeçalho `Idempotency-Key` no receptor. O coletor envia o total mais recente disponível em cada consulta e pode pular valores intermediários durante falhas. O modo de demonstração usa o tipo `huawei.steps.demo`.

[Endpoint de passos da Huawei](https://developer.huawei.com/consumer/en/doc/hmscore-guides/steps-delta-scene-0000001050779060/) · [Aprovação do Health Kit](https://developer.huawei.com/consumer/en/doc/hmscore-guides/apply-kitservice-0000001050071707/) · [API do meetopenbot](https://github.com/meetopenbot/openbot#api)
