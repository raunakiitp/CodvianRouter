# Codvian Router — provider reference

<!-- GENERATED FILE — do not edit by hand. Regenerate with:
     go run scripts/gen-provider-reference.go
     (or `bash scripts/refresh-readme.sh` at release time).
     Any hand edit is overwritten and fails TestProviderReferenceInSync. -->

This reference is generated from the live catalog registry
(`internal/catalog`) at generation time — one row per provider the
catalog currently serves, re-measured on every run. The table below
had **648 rows** when it was generated.

Every fact in a row comes from the catalog entry itself:

- **Base URL** is the provider's first recorded base URL. When the
  catalog records none, the cell is an em-dash (`—`) — a base
  URL is never invented. Entries whose provider documents the base
  with a placeholder (`{resource}`, `{LOCATION}`) show the template
  exactly as recorded.
- **Auth (default surface)** is the auth kind the catalog resolves
  for the provider's default surface. Auth is resolved per
  (provider, endpoint): a provider can demand a different header on
  another surface than the one shown here.
- **Models** says whether the catalog carries a static model list
  for the provider (`static (N models)`). Without one, models are
  discovered from the live `/v1/models` probe when the provider is
  added — a model list is never guessed.
- **Verification** is the catalog's honesty label, verbatim: how
  the entry's facts were established. Rows are never promoted by a
  rewrite; only a research pass against the provider's own
  documentation is.

Verification labels in this snapshot (re-measured at generation time):

- `verified-from-docs`: **223** entries — base URL, auth scheme and free-tier facts checked against the provider's own official documentation.
- `from-reference-metadata-only`: **425** entries — taken from reference metadata; base URL and auth are NOT independently verified. Treat these rows as leads, not verified facts.
- `unverified`: **0** entries — name only — must never be routed to.

Notes:

- Retired providers are excluded by design: the live catalog drops
  entries whose public inference API is discontinued, so this
  reference never lists a dead upstream.
- The catalog is not a coverage ceiling: any provider can be added
  as a custom provider (any base URL + key), so coverage is never
  capped by this list.
- The committed file must stay in lock-step with the catalog:
  `TestProviderReferenceInSync` regenerates it and fails on any
  diff.

|ID|Category|Auth (default surface)|Base URL|Models|Verification|
|---|---|---|---|---|---|
| 302-ai | api-key | bearer | https://api.302.ai/v1 | static (127 models) | verified-from-docs |
| 360ai | api-key | bearer | https://api.360.cn/v1 | none (live /v1/models at add) | verified-from-docs |
| 9router | upstream-proxy | bearer | — | none (live /v1/models at add) | from-reference-metadata-only |
| abacus | api-key | bearer | https://routellm.abacus.ai/v1 | static (50 models) | from-reference-metadata-only |
| abliteratedllm | api-key | bearer | https://api.abliteratedllm.dev/v1 | static (16 models) | from-reference-metadata-only |
| abliteration-ai | api-key | bearer | https://api.abliteration.ai/v1 | static (4 models) | from-reference-metadata-only |
| above | api-key | bearer | https://api.above.dev/v1 | static (10 models) | from-reference-metadata-only |
| adapta-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| adaption | api-key | bearer | https://api.prod.adaptionlabs.ai/api/v1 | static (7 models) | from-reference-metadata-only |
| adobe-firefly | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| adzuki | api-key | bearer | https://adzukiai.com/v1 | static (12 models) | from-reference-metadata-only |
| agentrouter | api-key | bearer | https://agentrouter.org/v1 | static (5 models) | from-reference-metadata-only |
| agnes | api-key | bearer | https://apihub.agnes-ai.com/v1 | static (4 models) | from-reference-metadata-only |
| agnes-cn | api-key | bearer | https://api.agnes-ai.cn/v1 | static (4 models) | verified-from-docs |
| agy | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| ai-router | api-key | bearer | https://api.ai-router.dev/v1 | static (5 models) | from-reference-metadata-only |
| ai-tokens | api-key | bearer | https://api.aitokens.ch/v1 | none (live /v1/models at add) | verified-from-docs |
| aiand | api-key | bearer | https://api.aiand.com/v1 | static (12 models) | from-reference-metadata-only |
| aigrow | api-key | bearer | https://aigrow.gg/v1 | static (18 models) | from-reference-metadata-only |
| aihorde | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| aihubmix | api-key | bearer | https://aihubmix.com/v1 | static (147 models) | from-reference-metadata-only |
| aimlapi | api-key | bearer | https://api.aimlapi.com/v1 | static (150 models) | from-reference-metadata-only |
| ainative | api-key | bearer | https://api.ainative.studio/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| ainetcafe | api-key | bearer | https://microquickjs.com/v1 | static (1 models) | from-reference-metadata-only |
| aion | api-key | bearer | https://api.aionlabs.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| aipg | api-key | bearer | https://api.aipowergrid.io/v1 | static (2 models) | from-reference-metadata-only |
| aistupidlevel | api-key | bearer | https://aistupidlevel.info/v1 | static (10 models) | from-reference-metadata-only |
| aixy | api-key | bearer | https://api.aixy-gateway.com/v1 | static (13 models) | from-reference-metadata-only |
| aki-io | api-key | bearer | https://aki.io/openai/v1 | static (8 models) | from-reference-metadata-only |
| alibaba | api-key | bearer | https://dashscope-intl.aliyuncs.com/compatible-mode/v1 | static (49 models) | from-reference-metadata-only |
| alibaba-cn | api-key | bearer | https://dashscope.aliyuncs.com/compatible-mode/v1 | static (71 models) | from-reference-metadata-only |
| alibaba-token-plan | api-key | bearer | https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1 | static (28 models) | from-reference-metadata-only |
| amazon-nova | api-key | bearer | https://bedrock-runtime.{region}.amazonaws.com | none (live /v1/models at add) | verified-from-docs |
| amazon-q | oauth | oauth | https://q.us-east-1.amazonaws.com | none (live /v1/models at add) | verified-from-docs |
| ambient | api-key | bearer | https://api.ambient.xyz/v1 | static (9 models) | from-reference-metadata-only |
| amd | api-key | bearer | https://developer.amd.com.cn/radeon/api/v1 | static (11 models) | from-reference-metadata-only |
| amux | api-key | bearer | https://gateway.amux.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| anonrouter | api-key | bearer | https://api.anonrouter.ai/v1 | static (3 models) | from-reference-metadata-only |
| ant-ling | api-key | bearer | https://api.ant-ling.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| anthropic | api-key | bearer | https://api.anthropic.com | static (16 models) | verified-from-docs |
| antigravity | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| anyapi | api-key | bearer | https://api.anyapi.ai/v1 | static (30 models) | from-reference-metadata-only |
| anysearch-search | search | bearer | https://api.anysearch.com | none (live /v1/models at add) | from-reference-metadata-only |
| aoru | api-key | bearer | https://aoru.ai/api/v1 | none (live /v1/models at add) | verified-from-docs |
| api-airforce | api-key | bearer | https://api.airforce/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| apiko | api-key | bearer | https://api.apiko.app/v1 | static (3 models) | from-reference-metadata-only |
| apimart | api-key | bearer | https://api.apimart.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| apmix | api-key | bearer | https://api.apmix.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| arcee | api-key | bearer | https://api.arcee.ai/api/v1 | static (11 models) | from-reference-metadata-only |
| arcee-ai | api-key | bearer | https://api.arcee.ai/api/v1 | static (11 models) | verified-from-docs |
| assemblyai | audio | bearer | https://api.assemblyai.com/v2 | none (live /v1/models at add) | from-reference-metadata-only |
| atlascloud | api-key | bearer | https://api.atlascloud.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| atomic-chat | api-key | bearer | http://127.0.0.1:1337/v1 | static (5 models) | from-reference-metadata-only |
| auggie | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| augure | api-key | bearer | https://api.augureai.ca/v1 | static (6 models) | from-reference-metadata-only |
| auriko | api-key | bearer | https://api.auriko.ai/v1 | static (15 models) | from-reference-metadata-only |
| autarcho | api-key | bearer | https://api.autarcho.com/v1 | static (1 models) | from-reference-metadata-only |
| avian | api-key | bearer | https://api.avian.io/v1 | none (live /v1/models at add) | verified-from-docs |
| aws-polly | audio | bearer | https://polly.{region}.amazonaws.com | none (live /v1/models at add) | verified-from-docs |
| azure-ai | api-key | api-key | https://{resource}.openai.azure.com/openai/v1 | none (live /v1/models at add) | verified-from-docs |
| azure-openai | api-key | exchange (entra-id) | https://{resource}.openai.azure.com/openai/v1/ | static (101 models) | verified-from-docs |
| bai | api-key | bearer | https://api.b.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| baichuan | api-key | bearer | https://api.baichuan-ai.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| baidu | api-key | bearer | https://api.baiduqianfan.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| bailing | api-key | bearer | https://api.ant-ling.com/v1 | static (5 models) | from-reference-metadata-only |
| baseten | api-key | bearer | https://inference.baseten.co/v1 | static (19 models) | from-reference-metadata-only |
| bazaarlink | api-key | bearer | https://bazaarlink.ai/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| beatapi | api-key | bearer | https://api.beatapi.io/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| bedrock | api-key | exchange (sigv4) | https://bedrock-runtime.{region}.amazonaws.com | static (218 models) | verified-from-docs |
| bee | api-key | bearer | https://api.bee.heossi.com/bee | static (6 models) | from-reference-metadata-only |
| berget | api-key | bearer | https://api.berget.ai/v1 | static (4 models) | from-reference-metadata-only |
| bigmodel | api-key | bearer | https://open.bigmodel.cn/api/paas/v4 | static (19 models) | verified-from-docs |
| black-forest-labs | api-key | bearer | https://api.bfl.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| blackbox-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| blueclaw | api-key | bearer | https://openai.blueclaw.network/v1 | static (1 models) | from-reference-metadata-only |
| bluesminds | api-key | bearer | https://api.bluesminds.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| bothub | api-key | bearer | https://openai.bothub.ru/v1 | static (8 models) | from-reference-metadata-only |
| boundless | api-key | bearer | https://api.inference.boundless.network/v1 | static (20 models) | from-reference-metadata-only |
| brave-search | search | bearer | https://api.search.brave.com/res/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| bumo | api-key | bearer | https://router.bumo.ai/v1 | static (20 models) | from-reference-metadata-only |
| byteplus | api-key | bearer | https://ark.ap-southeast.bytepluses.com/api/v3 | static (14 models) | from-reference-metadata-only |
| cartesia | audio | bearer | https://api.cartesia.ai | none (live /v1/models at add) | from-reference-metadata-only |
| cedarllm | api-key | bearer | https://api.cedarllm.com/v1 | static (1 models) | from-reference-metadata-only |
| cerebras | api-key | bearer | https://api.cerebras.ai/v1 | static (2 models) | verified-from-docs |
| cerebrium | api-key | bearer | https://api.cerebrium.ai/v4/{project_id}/{app_name}/{function_name} | none (live /v1/models at add) | verified-from-docs |
| charm-hyper | api-key | bearer | https://hyper.charm.land/v1 | none (live /v1/models at add) | verified-from-docs |
| chat-oripe | api-key | bearer | https://api.oriper.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| chatanywhere | api-key | bearer | https://api.chatanywhere.org/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| chatgpt | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| chatgpt-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| chatgpt-web-codex | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| chatplayground | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| cheapaimodel | api-key | bearer | https://api.cheapaimodel.ai/v1 | static (5 models) | from-reference-metadata-only |
| cheapest-token | api-key | bearer | https://api.cheapest-token.com/v1 | static (19 models) | from-reference-metadata-only |
| cheapllm | api-key | bearer | https://cheapllm.shop/v1 | static (1 models) | from-reference-metadata-only |
| chenzk | api-key | bearer | https://chenzk.top/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| cherryin | api-key | bearer | https://open.cherryin.net/v1 | none (live /v1/models at add) | verified-from-docs |
| chutes | api-key | bearer | https://llm.chutes.ai/v1 | static (26 models) | from-reference-metadata-only |
| clarifai | api-key | bearer | https://api.clarifai.com/v2/ext/openai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| claude | oauth | oauth (oauth-pkce) | https://api.anthropic.com | none (live /v1/models at add) | verified-from-docs |
| claude-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| claudinio | api-key | bearer | https://api.claudin.io/v1 | static (3 models) | from-reference-metadata-only |
| clawcu | api-key | bearer | https://token.clawcu.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| cline | oauth | bearer | https://api.cline.bot/api/v1 | none (live /v1/models at add) | verified-from-docs |
| clinepass | oauth | oauth | https://api.cline.bot/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| cliproxyapi | upstream-proxy | bearer | — | none (live /v1/models at add) | from-reference-metadata-only |
| cloakapi | api-key | bearer | https://api.cloakapi.io/api/v1 | none (live /v1/models at add) | verified-from-docs |
| closeai-proxy | api-key | bearer | https://api.openai-proxy.org/v1 | none (live /v1/models at add) | verified-from-docs |
| cloudcode-one | api-key | bearer | https://api.cloudcode.one/v1 | static (5 models) | from-reference-metadata-only |
| cloudferro-sherlock | api-key | bearer | https://api-sherlock.cloudferro.com/openai/v1/ | static (5 models) | from-reference-metadata-only |
| cloudflare-ai-gateway | api-key | bearer | https://gateway.ai.cloudflare.com/v1/{account_id}/{gateway_id}/{provider} | static (88 models) | verified-from-docs |
| cloudflare-playground | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| cloudflare-workers-ai | api-key | bearer | https://api.cloudflare.com/client/v4/accounts/{account_id}/ai/v1 | static (18 models) | verified-from-docs |
| cloudgpu | api-key | bearer | https://cloudgpu.app/v1 | none (live /v1/models at add) | verified-from-docs |
| clova-studio | api-key | x-api-key | https://clovastudio.stream.ntruss.com | none (live /v1/models at add) | verified-from-docs |
| cluster-protocol | api-key | bearer | https://api.clusterprotocol.ai | none (live /v1/models at add) | verified-from-docs |
| codebuddy-cn | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| codebuddy-intl | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| codestral | api-key | bearer | https://codestral.mistral.ai/v1 | static (25 models) | from-reference-metadata-only |
| codex | oauth | oauth (chatgpt-oauth) | https://chatgpt.com/backend-api/codex | none (live /v1/models at add) | verified-from-docs |
| codex-app-server | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| codex-cloud | cloud-agent | bearer | — | none (live /v1/models at add) | from-reference-metadata-only |
| codex-search | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| codvian | api-key | bearer | https://api.codvian.com/v1 | none (live /v1/models at add) | verified-from-docs |
| cohere | api-key | bearer | https://api.cohere.com | static (19 models) | verified-from-docs |
| cometapi | api-key | bearer | https://api.cometapi.com/v1 | none (live /v1/models at add) | verified-from-docs |
| comfyui | local | none | http://127.0.0.1:8188 | none (live /v1/models at add) | verified-from-docs |
| command-code | api-key | bearer | https://api.commandcode.ai/provider/v1 | static (90 models) | from-reference-metadata-only |
| comtegra | api-key | bearer | https://llm.comtegra.cloud/v1 | none (live /v1/models at add) | verified-from-docs |
| confidential-ai | api-key | bearer | https://api.confidential.ai/v1 | static (1 models) | verified-from-docs |
| conol-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| context7 | search | bearer | https://context7.com/api | none (live /v1/models at add) | from-reference-metadata-only |
| copilot-m365-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| copilot-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| coralbricks | api-key | bearer | https://inference.coralbricks.ai/v1 | static (4 models) | from-reference-metadata-only |
| cortecs | api-key | bearer | https://api.cortecs.ai/v1 | static (114 models) | from-reference-metadata-only |
| coze | api-key | bearer | https://api.coze.com | none (live /v1/models at add) | from-reference-metadata-only |
| crazyrouter | api-key | bearer | https://api.crazyrouter.com/v1 | none (live /v1/models at add) | verified-from-docs |
| crof | api-key | bearer | https://crof.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| crossmodel | api-key | bearer | https://api.crossmodel.ai/v1 | static (78 models) | from-reference-metadata-only |
| crusoe | api-key | bearer | https://api.inference.crusoecloud.com/v1 | static (17 models) | from-reference-metadata-only |
| cscs | api-key | bearer | https://api.inference.cscs.ch/v1 | none (live /v1/models at add) | verified-from-docs |
| cubence | api-key | bearer | https://api.cubence.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| cursor | oauth | oauth | https://api2.cursor.sh | none (live /v1/models at add) | verified-from-docs |
| cursor-api | api-key | bearer | https://api.cursor.com | none (live /v1/models at add) | verified-from-docs |
| dahl | api-key | bearer | https://inference.dahl.global/v1 | none (live /v1/models at add) | verified-from-docs |
| daoxe | api-key | bearer | https://daoxe.com/v1 | static (9 models) | from-reference-metadata-only |
| databricks | api-key | bearer | https://{DATABRICKS_HOST}/ai-gateway/mlflow/v1 | static (62 models) | from-reference-metadata-only |
| datarobot | api-key | bearer | https://app.datarobot.com/api/v2 | none (live /v1/models at add) | from-reference-metadata-only |
| deapi | api-key | bearer | https://oai.deapi.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| deepai | api-key | api-key | https://api.deepai.org | none (live /v1/models at add) | verified-from-docs |
| deepgram | audio | bearer | https://api.deepgram.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| deepinfra | api-key | bearer | https://api.deepinfra.com/v1/openai | static (81 models) | verified-from-docs |
| deepseek | api-key | bearer | https://api.deepseek.com | static (4 models) | verified-from-docs |
| deepseek-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| demonroute | api-key | bearer | https://api.demonroute.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| devin | cloud-agent | bearer | — | none (live /v1/models at add) | from-reference-metadata-only |
| devin-cli | oauth | oauth | https://api.devin.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| devin-cli-agentic | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| devin-desktop | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| dgrid | api-key | bearer | https://api.dgrid.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| dify | api-key | bearer | https://api.dify.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| digitalocean | api-key | bearer | https://inference.do-ai.run/v1 | static (87 models) | from-reference-metadata-only |
| dinference | api-key | bearer | https://api.dinference.com/v1 | static (3 models) | from-reference-metadata-only |
| dit | api-key | bearer | https://api.dit.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| dmxapi | api-key | bearer | https://www.dmxapi.cn/v1 | none (live /v1/models at add) | verified-from-docs |
| docker-model-runner | local | none | http://localhost:12434/engines/v1 | none (live /v1/models at add) | verified-from-docs |
| dothoosh | api-key | bearer | https://gateway.dothoosh.com/v1 | static (16 models) | from-reference-metadata-only |
| doubao | api-key | bearer | https://ark.cn-beijing.volces.com/api/v3 | static (19 models) | verified-from-docs |
| doubao-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| doubleword | api-key | bearer | https://api.doubleword.ai/v1 | static (18 models) | from-reference-metadata-only |
| dreamprompting | api-key | bearer | https://dreamprompting.com/api/v1 | none (live /v1/models at add) | verified-from-docs |
| duckduckgo-web | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| dxnt | api-key | bearer | https://www.dxnt.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| ebcloud | api-key | bearer | https://maas-api.ebcloud.com/v1 | static (4 models) | from-reference-metadata-only |
| echo | api-key | bearer | https://echo.tracerml.ai/v1 | static (1 models) | from-reference-metadata-only |
| edenai | api-key | bearer | https://api.edenai.run/v3 | static (263 models) | from-reference-metadata-only |
| electronhub | api-key | bearer | https://api.electronhub.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| elevenlabs | audio | bearer | https://api.elevenlabs.io/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| empiriolabs | api-key | bearer | https://api.empiriolabs.ai/v1 | static (69 models) | from-reference-metadata-only |
| empower | api-key | bearer | https://app.empower.dev/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| engy | api-key | bearer | https://api.engy.ai/v1 | static (12 models) | from-reference-metadata-only |
| entrim | api-key | bearer | https://api.entrim.ai/v1 | static (4 models) | from-reference-metadata-only |
| eurouter | api-key | bearer | https://api.eurouter.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| evroc | api-key | bearer | https://models.think.evroc.com/v1 | static (16 models) | from-reference-metadata-only |
| exa-search | search | bearer | https://api.exa.ai | none (live /v1/models at add) | verified-from-docs |
| ezkielyna | api-key | bearer | https://api.ezkielyna.store/v1 | static (5 models) | from-reference-metadata-only |
| factory | api-key | bearer | https://api.factory.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| fal-ai | api-key | bearer | https://fal.run | none (live /v1/models at add) | verified-from-docs |
| fastrouter | api-key | bearer | https://api.fastrouter.ai/api/v1 | static (60 models) | from-reference-metadata-only |
| featherless-ai | api-key | bearer | https://api.featherless.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| fenayai | upstream-proxy | bearer | — | none (live /v1/models at add) | from-reference-metadata-only |
| fenno | api-key | bearer | https://api.fenno.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| fiftyx | api-key | bearer | https://api.ai.50x.energy/v1 | static (1 models) | from-reference-metadata-only |
| firecrawl | search | bearer | https://api.firecrawl.dev/v2 | none (live /v1/models at add) | from-reference-metadata-only |
| fireworks | api-key | bearer | https://api.fireworks.ai/inference/v1 | static (44 models) | verified-from-docs |
| fishaudio | audio | bearer | https://api.fish.audio/compat/v1 | none (live /v1/models at add) | verified-from-docs |
| fortytwo | api-key | bearer | https://api.fortytwo.network/v1 | static (2 models) | from-reference-metadata-only |
| free-ai | api-key | bearer | https://api.free.ai/v1/chat/ | none (live /v1/models at add) | from-reference-metadata-only |
| freeaiapikey | api-key | bearer | https://freeaiapikey.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| freebuff | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| freeinference | api-key | bearer | https://freeinference.org/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| freemodel | api-key | bearer | https://cc.freemodel.dev/v1 | static (5 models) | from-reference-metadata-only |
| freemodel-dev | api-key | bearer | https://api.freemodel.dev/v1 | static (5 models) | verified-from-docs |
| freetheai | api-key | bearer | https://api.freetheai.org/v1 | none (live /v1/models at add) | verified-from-docs |
| frequency | api-key | bearer | https://llm.scalefrequency.com/v2 | static (1 models) | from-reference-metadata-only |
| friendliai | api-key | bearer | https://api.friendli.ai/serverless/v1 | static (5 models) | from-reference-metadata-only |
| frogbot | api-key | bearer | https://app.frogbot.ai/api/v1 | static (46 models) | from-reference-metadata-only |
| g4f-gemini | api-key | bearer | https://g4f.space/api/gemini | none (live /v1/models at add) | from-reference-metadata-only |
| g4f-groq | api-key | bearer | https://g4f.space/api/groq | none (live /v1/models at add) | from-reference-metadata-only |
| g4f-nvidia | api-key | bearer | https://g4f.space/api/nvidia | none (live /v1/models at add) | from-reference-metadata-only |
| g4f-ollama | api-key | bearer | https://g4f.space/api/ollama | none (live /v1/models at add) | from-reference-metadata-only |
| g4f-pollinations | api-key | bearer | https://g4f.space/api/pollinations | none (live /v1/models at add) | from-reference-metadata-only |
| gemini | api-key | x-goog-api-key | https://generativelanguage.googleapis.com/v1beta | static (36 models) | verified-from-docs |
| gemini-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| getgoapi | api-key | bearer | https://getgoapi.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| ghe-copilot | oauth | oauth | https://api.enterprise.githubcopilot.com | none (live /v1/models at add) | verified-from-docs |
| gigachat | api-key | bearer | https://gigachat.devices.sberbank.ru/api/v1 | none (live /v1/models at add) | verified-from-docs |
| gisoo | api-key | bearer | https://gisoo.pro/api/v1 | static (16 models) | from-reference-metadata-only |
| github-copilot | oauth | oauth | https://api.githubcopilot.com | static (33 models) | from-reference-metadata-only |
| gitlab | api-key | bearer | https://{instance}/api/v4 | static (28 models) | verified-from-docs |
| gitlab-duo | oauth | oauth | https://{gitlab-instance}/api/v4 | none (live /v1/models at add) | verified-from-docs |
| gitlawb | api-key | bearer | https://api.twigpine.com/v1 | none (live /v1/models at add) | verified-from-docs |
| gitlawb-gmi | api-key | bearer | https://api.twigpine.com/v1 | none (live /v1/models at add) | verified-from-docs |
| gizmo | api-key | bearer | https://api.gizmoplatforms.com/api/v1 | none (live /v1/models at add) | verified-from-docs |
| gladia | audio | bearer | https://api.gladia.io | none (live /v1/models at add) | from-reference-metadata-only |
| glm | api-key | bearer | https://api.z.ai/api/coding/paas/v4 | static (19 models) | verified-from-docs |
| glm-cn | api-key | bearer | https://open.bigmodel.cn/api/anthropic | static (19 models) | verified-from-docs |
| glmt | api-key | bearer | https://open.bigmodel.cn/api/paas/v4 | static (19 models) | verified-from-docs |
| gmicloud | api-key | bearer | https://api.gmi-serving.com/v1 | static (17 models) | verified-from-docs |
| gonkarouter | api-key | bearer | https://api.gonkarouter.io/v1 | none (live /v1/models at add) | verified-from-docs |
| google-pse-search | search | bearer | https://www.googleapis.com/customsearch/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| gpt4all | local | none | http://localhost:4891/v1 | none (live /v1/models at add) | verified-from-docs |
| graphn | api-key | bearer | https://model.graphn.ai/v1 | static (7 models) | from-reference-metadata-only |
| greenpt | api-key | bearer | https://api.greenpt.ai/v1 | static (43 models) | from-reference-metadata-only |
| grok-cli | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| grok-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| grokified | api-key | bearer | https://api.grokified.com/v1 | none (live /v1/models at add) | verified-from-docs |
| groq | api-key | bearer | https://api.groq.com/openai/v1 | static (13 models) | verified-from-docs |
| haiper | api-key | bearer | https://api.haiper.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| hcnsec | api-key | bearer | https://api.hcnsec.cn/v1 | none (live /v1/models at add) | verified-from-docs |
| helicone | api-key | bearer | https://ai-gateway.helicone.ai/v1 | static (89 models) | verified-from-docs |
| helixmind | api-key | bearer | https://helixmind.online/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| helyxai | api-key | bearer | https://helyxai.space/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| heroku | api-key | bearer | https://us.inference.heroku.com/v1 | none (live /v1/models at add) | verified-from-docs |
| hetzner | api-key | bearer | https://inference.hetzner.com/v1 | static (3 models) | from-reference-metadata-only |
| hopper | api-key | bearer | https://api.withhopper.com/v1 | static (2 models) | from-reference-metadata-only |
| hostinger-router | api-key | bearer | https://router.hostinger.com/v1 | static (7 models) | from-reference-metadata-only |
| hpc-ai | api-key | bearer | https://api.hpc-ai.com/inference/v1 | static (6 models) | from-reference-metadata-only |
| huawei-maas | api-key | bearer | https://api.modelarts-maas.com/openai/v1 | static (8 models) | verified-from-docs |
| hubris | api-key | bearer | https://api.hubris.pw/v1 | static (16 models) | from-reference-metadata-only |
| huggingchat | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| huggingface | api-key | bearer | https://router.huggingface.co/v1 | static (106 models) | verified-from-docs |
| humain | api-key | bearer | https://api.node.humainaic.com/v1 | static (2 models) | from-reference-metadata-only |
| hyperagent | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| hyperbolic | api-key | bearer | https://api.hyperbolic.ai/inference/v1 | none (live /v1/models at add) | verified-from-docs |
| ideogram | api-key | x-api-key | https://api.ideogram.ai/v2 | none (live /v1/models at add) | verified-from-docs |
| iflytek | api-key | bearer | https://spark-api-open.xf-yun.com/v1 | none (live /v1/models at add) | verified-from-docs |
| ifm | api-key | bearer | https://api.ifm.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| impossibl | api-key | bearer | https://api.impossibl.com/v1 | static (67 models) | from-reference-metadata-only |
| inception | api-key | bearer | https://api.inceptionlabs.ai/v1 | static (4 models) | from-reference-metadata-only |
| inceptron | api-key | bearer | https://api.inceptron.io/v1 | static (6 models) | from-reference-metadata-only |
| inco | api-key | bearer | https://api.inco.ai/v1 | static (3 models) | from-reference-metadata-only |
| infer | api-key | bearer | https://infer.flow7.org/v1 | static (10 models) | from-reference-metadata-only |
| infer-flow7 | api-key | bearer | https://infer.flow7.org/v1 | none (live /v1/models at add) | verified-from-docs |
| inferall | api-key | bearer | https://api.inferall.ai/v1 | static (3 models) | from-reference-metadata-only |
| inferbase | api-key | bearer | https://api.inferbase.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| inference-coop | api-key | bearer | https://gateway.inference.coop/v1 | static (8 models) | from-reference-metadata-only |
| inference-net | api-key | bearer | https://inference.net/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| inferenceapis | api-key | bearer | https://api.inferenceapis.com/v1 | static (11 models) | from-reference-metadata-only |
| infermatic | api-key | bearer | https://api.totalgpt.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| inferris | api-key | bearer | https://api.inferris.ai/v1 | static (4 models) | from-reference-metadata-only |
| infersia | api-key | bearer | https://api.infersia.com/v1 | static (6 models) | from-reference-metadata-only |
| inferway | api-key | bearer | https://api.inferway.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| inferx | api-key | bearer | https://model.inferx.net/endpoints/v1 | static (12 models) | from-reference-metadata-only |
| infomaniak | api-key | bearer | https://api.infomaniak.com/2/ai/${INFOMANIAK_PRODUCT_ID}/openai/v1 | static (10 models) | from-reference-metadata-only |
| infron | api-key | bearer | https://llm.onerouter.pro/v1 | none (live /v1/models at add) | verified-from-docs |
| inner-ai | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| internlm | api-key | bearer | https://chat.intern-ai.org.cn/api/v1 | none (live /v1/models at add) | verified-from-docs |
| inworld | audio | bearer | https://api.inworld.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| io-intelligence | api-key | bearer | https://api.intelligence.io.solutions/api/v1 | none (live /v1/models at add) | verified-from-docs |
| io-net | api-key | bearer | https://api.intelligence.io.solutions/api/v1 | static (11 models) | from-reference-metadata-only |
| isoquant | api-key | bearer | https://api.isoquant.ai/v1 | static (2 models) | from-reference-metadata-only |
| iteracompute | api-key | bearer | https://api.iteracompute.com/v1 | static (22 models) | from-reference-metadata-only |
| jad-ai | api-key | bearer | https://jadai.freesrv.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| jalapeno | api-key | bearer | https://api.jalapeno-cloud.ai/v1 | static (17 models) | from-reference-metadata-only |
| jamaibase | api-key | bearer | https://api.jamaibase.com | none (live /v1/models at add) | verified-from-docs |
| jan | local | none | http://127.0.0.1:1337/v1 | none (live /v1/models at add) | verified-from-docs |
| jembatanai | api-key | bearer | https://freeai.jembatanai.com/v1 | none (live /v1/models at add) | verified-from-docs |
| jiekou | api-key | bearer | https://api.jiekou.ai/openai | static (38 models) | from-reference-metadata-only |
| jina-ai | api-key | bearer | https://api.jina.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| jina-reader | api-key | bearer | https://r.jina.ai | none (live /v1/models at add) | verified-from-docs |
| joingonka | api-key | bearer | https://gate.joingonka.ai/v1 | static (3 models) | from-reference-metadata-only |
| jules | cloud-agent | bearer | — | none (live /v1/models at add) | from-reference-metadata-only |
| jzstoken | api-key | bearer | https://jzstoken.com/api/v1 | static (22 models) | from-reference-metadata-only |
| keenable-search | search | bearer | https://api.keenable.ai | none (live /v1/models at add) | from-reference-metadata-only |
| keln | api-key | bearer | https://api.keln.ai/v1 | static (13 models) | from-reference-metadata-only |
| kenari | api-key | bearer | https://kenari.id/v1 | static (84 models) | from-reference-metadata-only |
| kie | api-key | bearer | https://api.kie.ai/openai/v1 | none (live /v1/models at add) | verified-from-docs |
| kilo-gateway | api-key | bearer | https://ai-gateway.kilo.ai/api/v1 | none (live /v1/models at add) | verified-from-docs |
| kilocode | oauth | bearer | https://ai-gateway.kilo.ai/api/v1 | none (live /v1/models at add) | verified-from-docs |
| kimi | api-key | bearer | https://api.moonshot.ai/v1 | static (6 models) | verified-from-docs |
| kimi-code-plan-cn | api-key | bearer | https://api.kimi.com/coding/v1 | static (6 models) | verified-from-docs |
| kimi-code-plan-global | api-key | bearer | https://api.kimi.ai/coding/v1 | static (6 models) | verified-from-docs |
| kimi-coding | oauth | oauth (kimi-code-membership) | https://api.kimi.com/coding/v1 | none (live /v1/models at add) | verified-from-docs |
| kimi-coding-apikey | api-key | bearer | https://api.kimi.ai/coding/v1 | static (6 models) | verified-from-docs |
| kimi-search | search | bearer | https://api.moonshot.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| kimi-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| kiomon | api-key | bearer | https://api.kiomon.com/v1 | none (live /v1/models at add) | verified-from-docs |
| kiosapi | api-key | bearer | https://kiosapi.com/v1 | none (live /v1/models at add) | verified-from-docs |
| kiro | oauth | oauth | https://q.us-east-1.amazonaws.com | none (live /v1/models at add) | verified-from-docs |
| kitani | api-key | bearer | https://api.kitani.ai/v1 | static (9 models) | from-reference-metadata-only |
| klavo | api-key | bearer | https://api.klavo.ru/v1 | static (10 models) | verified-from-docs |
| klokintegration | api-key | bearer | https://api-gw.klok.ipaas.se/proxy/kloker-key/v1 | static (3 models) | from-reference-metadata-only |
| korouter | api-key | bearer | https://korouter.ai/v1 | static (19 models) | from-reference-metadata-only |
| kosmik | api-key | bearer | https://api.koscompute.com/v1 | static (1 models) | from-reference-metadata-only |
| kuae-cloud-coding-plan | api-key | bearer | https://coding-plan-endpoint.kuaecloud.net/v1 | static (1 models) | from-reference-metadata-only |
| kunavo | api-key | bearer | https://api.kunavo.com/v1 | static (23 models) | from-reference-metadata-only |
| lambda-ai | api-key | bearer | https://api.lambda.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| laozhang | api-key | bearer | https://api.laozhang.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| lattice | api-key | bearer | https://lattice.mebbo.cloud/v1 | none (live /v1/models at add) | verified-from-docs |
| lemonade | local | none | http://localhost:13305/v1 | none (live /v1/models at add) | verified-from-docs |
| leonardo | api-key | bearer | https://cloud.leonardo.ai/api/rest/v1 | none (live /v1/models at add) | verified-from-docs |
| linkup-search | search | bearer | https://api.linkup.so/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| liquid | api-key | bearer | https://router.inference.ai.exchange/v1 | static (8 models) | from-reference-metadata-only |
| literouter | api-key | bearer | https://api.literouter.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| lithosai | api-key | bearer | https://api.lithosai.cloud/v1 | static (6 models) | from-reference-metadata-only |
| llama-cpp | local | none | http://localhost:8080 | none (live /v1/models at add) | verified-from-docs |
| llamafile | local | none | http://localhost:8080/v1 | none (live /v1/models at add) | verified-from-docs |
| llamagate | api-key | bearer | https://api.llamagate.dev/v1 | none (live /v1/models at add) | verified-from-docs |
| llm-kiwi | api-key | bearer | https://api.llm.kiwi/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| llm7 | api-key | bearer | https://api.llm7.io/v1 | none (live /v1/models at add) | verified-from-docs |
| llmgateway | api-key | bearer | https://api.llmgateway.io/v1 | static (223 models) | from-reference-metadata-only |
| llmtech | api-key | bearer | https://api.llmtech.eu/v1 | none (live /v1/models at add) | verified-from-docs |
| llmtr | api-key | bearer | https://llmtr.com/v1 | static (23 models) | from-reference-metadata-only |
| lm-studio | local | none | http://127.0.0.1:1234/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| lmarena | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| localai | local | bearer | http://localhost:8080/v1 | none (live /v1/models at add) | verified-from-docs |
| logfare | api-key | bearer | https://logfare.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| logits | api-key | bearer | https://api.logits.com/v1 | static (2 models) | from-reference-metadata-only |
| longcat | api-key | bearer | https://api.longcat.chat/openai | static (2 models) | from-reference-metadata-only |
| lowrouter | api-key | bearer | https://api.lowrouter.ai/v1 | static (45 models) | from-reference-metadata-only |
| lucidity | api-key | bearer | https://composite.lucidity.sh/v1 | none (live /v1/models at add) | verified-from-docs |
| lucidquery | api-key | bearer | https://api.lucidquery.com/v1 | static (4 models) | from-reference-metadata-only |
| lyceum | api-key | bearer | https://api.lyceum.technology/openai/v1 | static (9 models) | from-reference-metadata-only |
| lynkr | api-key | bearer | http://127.0.0.1:8081/v1 | static (1 models) | from-reference-metadata-only |
| magnific | api-key | x-api-key | https://api.magnific.com | none (live /v1/models at add) | verified-from-docs |
| mallard | api-key | bearer | https://api.mallardai.co.uk/v1 | static (1 models) | from-reference-metadata-only |
| mancer | api-key | bearer | https://neuro.mancer.tech/oai/v1 | none (live /v1/models at add) | verified-from-docs |
| maritalk | api-key | bearer | https://chat.maritaca.ai/api | none (live /v1/models at add) | verified-from-docs |
| martllm | api-key | bearer | https://api.martllm.com/v1 | none (live /v1/models at add) | verified-from-docs |
| maxai | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| megabrain | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| meganova | api-key | bearer | https://api.meganova.ai/v1 | static (18 models) | from-reference-metadata-only |
| meganova-ai | api-key | bearer | https://api.meganova.ai/v1 | static (18 models) | from-reference-metadata-only |
| meldport | api-key | bearer | https://api.meldport.com/v1 | none (live /v1/models at add) | verified-from-docs |
| melious | api-key | bearer | https://api.melious.ai/v1 | static (7 models) | from-reference-metadata-only |
| meragpt | api-key | bearer | https://meragpt.com/v1 | static (1 models) | from-reference-metadata-only |
| merge-gateway | api-key | bearer | https://api-gateway.merge.dev/v1/openai | static (221 models) | verified-from-docs |
| meta-llama | api-key | bearer | https://api.meta.ai/v1 | static (8 models) | verified-from-docs |
| miapi | api-key | bearer | https://api.mirapi.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| minimax | api-key | bearer | https://api.minimax.io/v1 | static (9 models) | from-reference-metadata-only |
| minimax-cn | api-key | bearer | https://api.minimax.cn/v1 | static (9 models) | from-reference-metadata-only |
| minimax-code | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| mistral | api-key | bearer | https://api.mistral.ai/v1 | static (25 models) | verified-from-docs |
| mixedbread | api-key | bearer | https://api.mixedbread.com | none (live /v1/models at add) | verified-from-docs |
| mixlayer | api-key | bearer | https://models.mixlayer.ai/v1 | static (5 models) | from-reference-metadata-only |
| mlx-gemma | local | none | http://localhost:8080 | none (live /v1/models at add) | verified-from-docs |
| mlx-qwen | local | none | http://localhost:8080 | none (live /v1/models at add) | verified-from-docs |
| mnn-ai | api-key | bearer | https://api.mnnai.ru/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| moark | api-key | bearer | https://moark.com/v1 | static (8 models) | from-reference-metadata-only |
| modal | api-key | bearer | https://inference.us-west.modal.direct/v1 | static (10 models) | from-reference-metadata-only |
| modavio | api-key | bearer | https://modavio.app/api/v1 | none (live /v1/models at add) | verified-from-docs |
| model-oracle-ai | api-key | bearer | https://api.modeloracle.com/api/v1 | static (14 models) | from-reference-metadata-only |
| modelscope | api-key | bearer | https://api-inference.modelscope.cn/v1 | static (7 models) | from-reference-metadata-only |
| modular | api-key | bearer | https://api.modular.com/v1 | static (8 models) | from-reference-metadata-only |
| moneo | api-key | bearer | https://api.moneo.one/v1 | static (9 models) | from-reference-metadata-only |
| monsterapi | api-key | bearer | https://api.monsterapi.ai | none (live /v1/models at add) | from-reference-metadata-only |
| moonshot | api-key | bearer | https://api.moonshot.ai/v1 | static (6 models) | verified-from-docs |
| moonshotai | api-key | bearer | https://api.moonshot.ai/v1 | static (6 models) | from-reference-metadata-only |
| moonshotai-cn | api-key | bearer | https://api.moonshot.cn/v1 | static (6 models) | from-reference-metadata-only |
| morph | api-key | bearer | https://api.morphllm.com/v1 | static (14 models) | from-reference-metadata-only |
| munito | api-key | bearer | https://api.munito.ai/inference/v1 | static (5 models) | from-reference-metadata-only |
| munito-eu | api-key | bearer | https://api.eu.munito.ai/inference/v1 | static (4 models) | from-reference-metadata-only |
| muse-code | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| muse-spark-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| naga-ac | api-key | bearer | https://api.naga.ac/v1 | none (live /v1/models at add) | verified-from-docs |
| naga-ai | api-key | bearer | https://api.naga.ac/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| nan | api-key | bearer | https://api.nan.builders/v1 | static (11 models) | from-reference-metadata-only |
| nanogpt | api-key | bearer | https://nano-gpt.com/api/v1 | static (624 models) | from-reference-metadata-only |
| nara | api-key | bearer | https://router.bynara.id/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| navy | api-key | bearer | https://api.navy/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| nearai | api-key | bearer | https://cloud-api.near.ai/v1 | static (59 models) | from-reference-metadata-only |
| nebius | api-key | bearer | https://api.tokenfactory.nebius.com/v1 | static (25 models) | from-reference-metadata-only |
| neosantara | api-key | bearer | https://api.neosantara.xyz/v1 | none (live /v1/models at add) | verified-from-docs |
| netwrck | api-key | bearer | https://netwrck.com/v1 | none (live /v1/models at add) | verified-from-docs |
| neuralwatt | api-key | bearer | https://api.neuralwatt.com/v1 | static (23 models) | from-reference-metadata-only |
| nimble-search | search | bearer | https://sdk.nimbleway.com/v2 | none (live /v1/models at add) | from-reference-metadata-only |
| nlpcloud | api-key | bearer | https://api.nlpcloud.io/v1/gpu/ | none (live /v1/models at add) | from-reference-metadata-only |
| nodecode | api-key | bearer | https://api.nodecode.ai/v1 | static (1 models) | from-reference-metadata-only |
| nokeep | api-key | bearer | https://nokeep.ai/v1 | static (3 models) | from-reference-metadata-only |
| nomic | api-key | bearer | https://api-atlas.nomic.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| notion-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| notrack-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| nous-research | api-key | bearer | https://inference-api.nousresearch.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| nova | api-key | bearer | https://api.nova.amazon.com/v1 | static (2 models) | from-reference-metadata-only |
| novita-ai | api-key | bearer | https://api.novita.ai/openai | static (75 models) | from-reference-metadata-only |
| nscale | api-key | bearer | https://inference.api.nscale.com/v1 | none (live /v1/models at add) | verified-from-docs |
| nube | api-key | bearer | https://ai.nube-api.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| nvidia | api-key | bearer | https://integrate.api.nvidia.com/v1 | static (31 models) | verified-from-docs |
| oathbreaker | api-key | bearer | https://oathbreaker.ai/v1 | static (5 models) | from-reference-metadata-only |
| obscurify | api-key | bearer | https://obscurify.ai/v1 | static (15 models) | from-reference-metadata-only |
| oci | api-key | bearer | https://inference.generativeai.us-chicago-1.oci.oraclecloud.com/openai/v1 | static (10 models) | from-reference-metadata-only |
| ofoxai | api-key | bearer | https://api.ofox.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| ollama-cloud | api-key | bearer | https://ollama.com/v1 | static (30 models) | verified-from-docs |
| ollama-local | local | none | http://localhost:11434 | none (live /v1/models at add) | verified-from-docs |
| ollama-search | search | bearer | https://ollama.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| oneminai | api-key | bearer | https://api.1min.ai/openai/v1 | none (live /v1/models at add) | verified-from-docs |
| onomeo | api-key | bearer | https://onomeo.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| oobabooga | local | none | http://127.0.0.1:5000/v1 | none (live /v1/models at add) | verified-from-docs |
| openadapter | api-key | bearer | https://api.openadapter.in/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| openai | api-key | bearer | https://api.openai.com/v1 | static (43 models) | verified-from-docs |
| opencode | api-key | bearer | https://opencode.ai/inference/openai/v1 | static (152 models) | verified-from-docs |
| opencode-go | api-key | bearer | https://opencode.ai/inference/go/openai/v1 | static (49 models) | from-reference-metadata-only |
| opencode-server | local | none | http://127.0.0.1:4096 | none (live /v1/models at add) | verified-from-docs |
| opencode-zen | api-key | bearer | https://opencode.ai/inference/v1 | static (152 models) | verified-from-docs |
| openference | oauth | bearer | https://api.openference.com/v1 | none (live /v1/models at add) | verified-from-docs |
| openference-api | api-key | bearer | https://api.openference.com/v1 | none (live /v1/models at add) | verified-from-docs |
| openreason | api-key | bearer | https://api.openreason.app/v1 | static (3 models) | from-reference-metadata-only |
| openrouter | api-key | bearer | https://openrouter.ai/api/v1 | static (371 models) | verified-from-docs |
| openvecta | api-key | bearer | https://api.openvecta.com/v1 | none (live /v1/models at add) | verified-from-docs |
| opper | api-key | bearer | https://api.opper.ai/v3/compat | static (54 models) | from-reference-metadata-only |
| orcarouter | api-key | bearer | https://api.orcarouter.ai/v1 | static (139 models) | from-reference-metadata-only |
| ospreyai | api-key | bearer | https://open.ospreyai.cn | none (live /v1/models at add) | verified-from-docs |
| outerlabs | api-key | bearer | https://api.outerlabs.ai/v1 | static (18 models) | from-reference-metadata-only |
| ovhcloud | api-key | bearer | https://oai.endpoints.kepler.ai.cloud.ovh.net/v1 | static (19 models) | from-reference-metadata-only |
| packycode | api-key | bearer | https://codex-api.packycode.com/v1 | none (live /v1/models at add) | verified-from-docs |
| parallel-search | search | bearer | https://api.parallel.ai | none (live /v1/models at add) | from-reference-metadata-only |
| paraloncloud | api-key | bearer | https://paraloncloud.com/v1 | static (1 models) | from-reference-metadata-only |
| parasail | api-key | bearer | https://api.parasail.io/v1 | none (live /v1/models at add) | verified-from-docs |
| pareto | api-key | bearer | https://api.paretoinference.com/v1 | static (2 models) | from-reference-metadata-only |
| pendra | api-key | bearer | https://api.pendra.ai/api/v1 | static (6 models) | from-reference-metadata-only |
| perplexity | api-key | bearer | https://api.perplexity.ai | static (4 models) | verified-from-docs |
| perplexity-agent | api-key | bearer | https://api.perplexity.ai/v1 | static (52 models) | from-reference-metadata-only |
| perplexity-search | search | bearer | https://api.perplexity.ai | none (live /v1/models at add) | verified-from-docs |
| perplexity-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| phala | api-key | bearer | https://inference.phala.com/v1 | static (19 models) | from-reference-metadata-only |
| phase | api-key | bearer | https://router.phase.xyz/v1 | static (2 models) | from-reference-metadata-only |
| piapi | api-key | x-api-key | https://api.piapi.ai | none (live /v1/models at add) | verified-from-docs |
| pioneer | api-key | bearer | https://api.pioneer.ai/v1 | static (12 models) | from-reference-metadata-only |
| plamo | api-key | bearer | https://api.platform.preferredai.jp/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| playht | audio | bearer | https://api.play.ht | none (live /v1/models at add) | from-reference-metadata-only |
| plugsky | api-key | bearer | https://api.plugsky.com/v1 | none (live /v1/models at add) | verified-from-docs |
| poe | api-key | bearer | https://api.poe.com/v1 | static (139 models) | from-reference-metadata-only |
| poe-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| poixe-ai | api-key | bearer | https://api.poixe.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| pollinations | api-key | bearer | https://text.pollinations.ai/openai | none (live /v1/models at add) | verified-from-docs |
| poolside | api-key | bearer | https://inference.poolside.ai/v1 | static (3 models) | from-reference-metadata-only |
| powerspring | api-key | bearer | https://api.powerspring.eu/v1 | static (7 models) | from-reference-metadata-only |
| predibase | api-key | bearer | https://serving.app.predibase.com/{tenant_id}/deployments/v2/llms/{model}/v1 | none (live /v1/models at add) | verified-from-docs |
| prime-intellect | api-key | bearer | https://api.pinference.ai/api/v1 | none (live /v1/models at add) | verified-from-docs |
| privatemode-ai | api-key | bearer | https://proxyless-api.privatemode.ai/v1 | static (9 models) | verified-from-docs |
| promptql | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| proxystacks | api-key | bearer | https://proxystacks.com/v1 | static (4 models) | from-reference-metadata-only |
| publicai | api-key | bearer | https://api.publicai.co | none (live /v1/models at add) | verified-from-docs |
| qianfan | api-key | bearer | https://qianfan.baidubce.com/v2 | none (live /v1/models at add) | verified-from-docs |
| qihang-ai | api-key | bearer | https://api.qhaigc.net/v1 | static (5 models) | from-reference-metadata-only |
| qiniu | api-key | bearer | https://api.qnaigc.com/v1 | static (45 models) | from-reference-metadata-only |
| qoder | oauth | oauth | https://api.qoder.com/api/v1/cloud | none (live /v1/models at add) | verified-from-docs |
| qwen-cloud | api-key | bearer | https://dashscope.aliyuncs.com/compatible-mode/v1 | static (49 models) | verified-from-docs |
| qwen-cloud-token-plan | api-key | bearer | https://dashscope.aliyuncs.com/compatible-mode/v1 | static (49 models) | verified-from-docs |
| qwenwork | api-key | bearer | https://openapi.qwenwork.ai | none (live /v1/models at add) | verified-from-docs |
| qwenwork-enterprise | api-key | bearer | https://openapi.qwenwork.ai | none (live /v1/models at add) | verified-from-docs |
| rayline | api-key | bearer | https://api.rayline.ai/v1 | static (2 models) | from-reference-metadata-only |
| recraft | api-key | bearer | https://external.api.recraft.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| reflection | api-key | bearer | https://api.reflection.ai/openai/v1 | static (1 models) | from-reference-metadata-only |
| refuseless | api-key | bearer | https://api.refuseless.com/v1 | static (5 models) | from-reference-metadata-only |
| regolo | api-key | bearer | https://api.regolo.ai/v1 | static (15 models) | from-reference-metadata-only |
| reka | api-key | bearer | https://api.reka.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| renderhour | oauth | oauth | https://renderhour.com/api/mcp | none (live /v1/models at add) | verified-from-docs |
| replicate | api-key | bearer | https://api.replicate.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| requesty | api-key | bearer | https://router.requesty.ai/v1 | static (212 models) | from-reference-metadata-only |
| rev-ai | audio | bearer | https://api.rev.ai | none (live /v1/models at add) | from-reference-metadata-only |
| rewind | api-key | bearer | https://api.rewind.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| routerplex | api-key | bearer | https://api.routerplex.com/v1 | none (live /v1/models at add) | verified-from-docs |
| routeway | api-key | bearer | https://api.routeway.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| routing-run | api-key | bearer | https://api.routing.run/v1 | static (3 models) | from-reference-metadata-only |
| ruapi | api-key | bearer | https://www.ruapi.ai/v1 | static (10 models) | from-reference-metadata-only |
| runcrate | api-key | bearer | https://api.runcrate.ai/v1 | static (11 models) | from-reference-metadata-only |
| runinfra | api-key | bearer | https://api.runinfra.ai/v1 | static (5 models) | from-reference-metadata-only |
| runpod | api-key | bearer | https://api.runpod.ai/v2/{endpoint-id}/openai/v1 | none (live /v1/models at add) | verified-from-docs |
| runwayml | api-key | bearer | https://api.dev.runwayml.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| sagg | api-key | bearer | https://api.privatedeskai.com/v1 | static (1 models) | from-reference-metadata-only |
| sakana | api-key | bearer | https://api.sakana.ai/v1 | static (4 models) | from-reference-metadata-only |
| salad-cloud | api-key | bearer | https://ai.salad.cloud/v1 | static (1 models) | verified-from-docs |
| sambanova | api-key | bearer | https://api.sambanova.ai/v1 | static (4 models) | from-reference-metadata-only |
| sandbase | api-key | bearer | https://api.sandbase.ai/v1 | static (10 models) | from-reference-metadata-only |
| sap | api-key | bearer | https://api.ai.{region}.aws.ml.hana.ondemand.com/v2 | static (44 models) | verified-from-docs |
| sarvam | api-key | bearer | https://api.sarvam.ai/v1 | static (7 models) | from-reference-metadata-only |
| scaleway | api-key | bearer | https://api.scaleway.ai/v1 | static (17 models) | from-reference-metadata-only |
| scx-ai | api-key | bearer | https://api.scx.ai/v1 | static (12 models) | from-reference-metadata-only |
| sdwebui | local | none | http://127.0.0.1:7860 | none (live /v1/models at add) | verified-from-docs |
| sealion | api-key | bearer | https://api.sea-lion.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| searchapi-search | search | bearer | https://www.searchapi.io/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| searxng-search | local | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| seekai | api-key | bearer | https://seekai.cc/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| segmind | api-key | bearer | https://api.segmind.com/v1/ | none (live /v1/models at add) | from-reference-metadata-only |
| sensenova | api-key | bearer | https://token.sensenova.cn/v1 | static (6 models) | from-reference-metadata-only |
| septor | api-key | bearer | https://api.septorlabs.com/v1 | none (live /v1/models at add) | verified-from-docs |
| serper-search | search | bearer | https://google.serper.dev | none (live /v1/models at add) | from-reference-metadata-only |
| shengsuanyun | api-key | bearer | https://router.shengsuanyun.com/api | none (live /v1/models at add) | verified-from-docs |
| siliconflow | api-key | bearer | https://api.siliconflow.com/v1 | static (57 models) | from-reference-metadata-only |
| siliconflow-cn | api-key | bearer | https://api.siliconflow.cn/v1 | static (39 models) | from-reference-metadata-only |
| simplellm | api-key | bearer | https://api.simplellm.eu/v1 | none (live /v1/models at add) | verified-from-docs |
| snowflake-cortex | api-key | bearer | https://${SNOWFLAKE_ACCOUNT}.snowflakecomputing.com/api/v2/cortex/v1 | static (25 models) | from-reference-metadata-only |
| sokkan | api-key | bearer | https://router.sokkan.ch/v1 | static (4 models) | from-reference-metadata-only |
| soniox | audio | bearer | https://api.soniox.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| sparkdesk | api-key | bearer | https://spark-api-open.xf-yun.com/v1 | none (live /v1/models at add) | verified-from-docs |
| sparrowcodes | api-key | bearer | https://api.sparrowcodes.com/v1 | static (19 models) | from-reference-metadata-only |
| speechmatics | audio | bearer | https://eu1.asr.api.speechmatics.com/v2 | none (live /v1/models at add) | from-reference-metadata-only |
| speka | api-key | bearer | https://speka.me/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| stability-ai | api-key | bearer | https://api.stability.ai/v2beta | none (live /v1/models at add) | verified-from-docs |
| stackit | api-key | bearer | https://api.openai-compat.model-serving.eu01.onstackit.cloud/v1 | static (7 models) | verified-from-docs |
| standardcompute | api-key | bearer | https://api.stdcmpt.com/v1 | static (36 models) | from-reference-metadata-only |
| steadyrouter | api-key | bearer | https://api.steadyrouter.com/v1 | static (20 models) | from-reference-metadata-only |
| stepfun | api-key | bearer | https://api.stepfun.com/v1 | static (10 models) | from-reference-metadata-only |
| stepfun-ai | api-key | bearer | https://api.stepfun.ai/v1 | static (9 models) | from-reference-metadata-only |
| stepping-stone | api-key | bearer | https://llm.stoney-cloud.com/v1 | static (15 models) | from-reference-metadata-only |
| subconscious | api-key | bearer | https://api.subconscious.dev/v1 | static (2 models) | from-reference-metadata-only |
| submodel | api-key | bearer | https://llm.submodel.ai/v1 | static (9 models) | from-reference-metadata-only |
| subq | api-key | bearer | https://api.subq.ai/v1 | static (1 models) | verified-from-docs |
| sumopod | api-key | bearer | https://ai.sumopod.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| superbot-gg | api-key | bearer | https://api.superbot.gg/v1 | static (2 models) | from-reference-metadata-only |
| synap | api-key | bearer | https://synap402.com/v1 | none (live /v1/models at add) | verified-from-docs |
| synthetic | api-key | bearer | https://api.synthetic.new/openai/v1 | static (7 models) | from-reference-metadata-only |
| synthorai | api-key | bearer | https://synthorai.io/v1 | static (12 models) | from-reference-metadata-only |
| syntx | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| t3-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| tabitoken | api-key | bearer | https://tabitoken.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| tavily-search | search | bearer | https://api.tavily.com | none (live /v1/models at add) | from-reference-metadata-only |
| teamorouter | api-key | bearer | https://api.teamorouter.com/v1 | static (10 models) | from-reference-metadata-only |
| teapot-router | api-key | bearer | https://api.teapotrouter.com/v1 | static (7 models) | from-reference-metadata-only |
| tencent | api-key | bearer | https://api.hunyuan.cloud.tencent.com/v1 | none (live /v1/models at add) | verified-from-docs |
| tencent-aistudio-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| tencent-tokenhub | api-key | bearer | https://tokenhub.tencentmaas.com/v1 | static (33 models) | from-reference-metadata-only |
| tensormesh | api-key | bearer | https://serverless.tensormesh.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| tensorx | api-key | bearer | https://api.tensorx.ai/v1 | static (25 models) | from-reference-metadata-only |
| tenstorrent | api-key | bearer | https://console.tenstorrent.com/v1 | static (4 models) | from-reference-metadata-only |
| the-grid-ai | api-key | bearer | https://api.thegrid.ai/v1 | static (17 models) | from-reference-metadata-only |
| thebai | api-key | bearer | https://api.theb.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| therouter | api-key | bearer | https://api.therouter.ai/v1 | static (1 models) | verified-from-docs |
| thinkingmachines | api-key | bearer | https://tinker.thinkingmachines.dev/services/tinker-prod/anthropic/api/v1 | static (42 models) | from-reference-metadata-only |
| tinfoil | api-key | bearer | https://inference.tinfoil.sh/v1 | static (9 models) | from-reference-metadata-only |
| tinycms-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| tinyfish | api-key | bearer | https://api.fetch.tinyfish.ai | none (live /v1/models at add) | from-reference-metadata-only |
| toapis | api-key | bearer | https://toapis.com/v1 | static (3 models) | from-reference-metadata-only |
| together | api-key | bearer | https://api.together.xyz/v1 | static (27 models) | verified-from-docs |
| token-kiosk | api-key | bearer | https://agent-router.gaib.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| tokenflux | api-key | bearer | https://tokenflux.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| tokengo | api-key | bearer | https://api.tokengo.com/v1 | static (13 models) | from-reference-metadata-only |
| tokenharbor | api-key | bearer | https://tokenharbor.ai/v1 | static (91 models) | from-reference-metadata-only |
| tokenify | api-key | bearer | https://api.tokenify.dev/v1 | static (5 models) | from-reference-metadata-only |
| tokenlab | api-key | bearer | https://api.tokenlab.sh/v1 | static (1 models) | from-reference-metadata-only |
| tokenlio | api-key | bearer | https://api.tokenlio.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| tokenmarket | api-key | bearer | https://api.tokensmarket.ai/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| tokenomix | api-key | bearer | https://api.tokenomixai.com/v1 | none (live /v1/models at add) | verified-from-docs |
| tokenreply | api-key | bearer | https://api.tokenreply.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| tokenrouter | api-key | bearer | https://api.tokenrouter.com/v1 | static (1 models) | from-reference-metadata-only |
| tokensg | api-key | bearer | https://api.tokensg.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| tokenwatt | api-key | bearer | https://api.tokenwatt.io/v1 | static (1 models) | from-reference-metadata-only |
| topaz | api-key | bearer | https://api.topazlabs.com/image/v1 | none (live /v1/models at add) | verified-from-docs |
| trae | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| triton | local | none | http://localhost:9000/v1 | none (live /v1/models at add) | verified-from-docs |
| trustedrouter | api-key | bearer | https://api.trustedrouter.com/v1 | static (7 models) | from-reference-metadata-only |
| trustedtokens | api-key | bearer | https://api.trustedtokens.eu/v1 | static (10 models) | from-reference-metadata-only |
| twinmind | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| typesafe | api-key | bearer | https://api.typesafe.ai | none (live /v1/models at add) | from-reference-metadata-only |
| typhoon | api-key | bearer | https://api.opentyphoon.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| uc | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| uc-direct | api-key | bearer | https://api.uncensored.com/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| udio | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| umans-ai | api-key | bearer | https://api.code.umans.ai/v1 | static (9 models) | from-reference-metadata-only |
| unbiased | api-key | bearer | https://api.unbiased.ai/v1 | static (1 models) | from-reference-metadata-only |
| uncensuredai | api-key | bearer | https://uncensuredai.com/v1 | static (3 models) | from-reference-metadata-only |
| uncloseai | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| unifically | api-key | bearer | https://api.unifically.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| unorouter | api-key | bearer | https://api.unorouter.com/v1 | static (14 models) | from-reference-metadata-only |
| unrestricted | api-key | bearer | https://api.unrestricted.sh/v1 | static (3 models) | from-reference-metadata-only |
| uplinkswitch | api-key | bearer | https://api.uplinkswitch.com/v1 | static (12 models) | from-reference-metadata-only |
| upstage | api-key | bearer | https://api.upstage.ai/v1/solar | static (3 models) | from-reference-metadata-only |
| v0-vercel | api-key | bearer | https://api.v0.dev/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| v0-vercel-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| vancine | api-key | bearer | https://vancine.com/v1 | static (8 models) | from-reference-metadata-only |
| vectoree | api-key | bearer | https://vectoree.ai/api/v1 | none (live /v1/models at add) | verified-from-docs |
| venice | api-key | bearer | https://api.venice.ai/api/v1 | static (128 models) | verified-from-docs |
| venice-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| veoaifree-web | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| vercel-ai-gateway | api-key | bearer | https://ai-gateway.vercel.sh/v1 | static (425 models) | verified-from-docs |
| verda | api-key | bearer | https://inference.verda.com/v1 | static (3 models) | verified-from-docs |
| vertex | api-key | exchange (service-account-json) | https://{LOCATION}-aiplatform.googleapis.com/v1/projects/… | static (53 models) | verified-from-docs |
| vertex-partner | api-key | exchange (service-account-json) | https://{LOCATION}-aiplatform.googleapis.com/v1/projects/{PROJECT}/locations/{LOCATION} | none (live /v1/models at add) | verified-from-docs |
| vispark | api-key | bearer | https://api.lab.vispark.in/v1 | static (3 models) | from-reference-metadata-only |
| vivgrid | api-key | bearer | https://api.vivgrid.com/v1 | static (33 models) | from-reference-metadata-only |
| vllm | local | none | http://localhost:8000/v1 | none (live /v1/models at add) | verified-from-docs |
| void-ai | api-key | bearer | https://api.voidai.app/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| volcengine | api-key | bearer | https://ark.cn-beijing.volces.com/api/v3 | static (19 models) | from-reference-metadata-only |
| volcengine-agent-plan | api-key | bearer | https://ark.cn-beijing.volces.com/api/plan/v3 | static (19 models) | verified-from-docs |
| volcengine-coding-plan | api-key | bearer | https://ark.cn-beijing.volces.com/api/coding/v3 | static (14 models) | from-reference-metadata-only |
| voyage-ai | api-key | bearer | https://api.voyageai.com/v1 | none (live /v1/models at add) | verified-from-docs |
| vultr | api-key | bearer | https://api.vultrinference.com/v1 | static (9 models) | verified-from-docs |
| wafer | api-key | bearer | https://pass.wafer.ai/v1 | static (11 models) | from-reference-metadata-only |
| wallaby | api-key | bearer | https://api.wallabytoken.com/v1 | static (3 models) | from-reference-metadata-only |
| wally | api-key | bearer | https://inference.runanywhere.ai/v1 | static (9 models) | from-reference-metadata-only |
| wandb | api-key | bearer | https://api.inference.wandb.ai/v1 | static (24 models) | from-reference-metadata-only |
| watsonx | api-key | bearer | https://{region}.ml.cloud.ibm.com/ml/v1 | static (5 models) | verified-from-docs |
| watt | api-key | bearer | https://api.watt-cloud.com/v1 | static (18 models) | from-reference-metadata-only |
| workbuddy | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| writer | api-key | bearer | https://api.writer.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| x-search | search | bearer | https://api.x.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| x5lab | api-key | bearer | https://api.x5lab.dev/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| xai | api-key | bearer | https://api.x.ai/v1 | static (11 models) | verified-from-docs |
| xai-oauth | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| xiaomi-mimo | api-key | bearer | https://api.xiaomimimo.com/v1 | static (3 models) | from-reference-metadata-only |
| xiaomi-mimo-token-plan | api-key | bearer | https://token-plan-cn.xiaomimimo.com/v1 | static (3 models) | verified-from-docs |
| xinference | local | none | http://127.0.0.1:9997/v1 | none (live /v1/models at add) | verified-from-docs |
| xkiro | api-key | bearer | https://api.xkiro.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| xpersona | api-key | bearer | https://www.xpersona.co/v1 | static (13 models) | from-reference-metadata-only |
| xquik-search | search | bearer | https://xquik.com/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| xxapi | api-key | bearer | https://xxapi.ai/v1 | static (16 models) | from-reference-metadata-only |
| y-api | api-key | bearer | https://api.y-api.bestvirtualgoods.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| yi | api-key | bearer | https://api.01.ai/v1 | none (live /v1/models at add) | verified-from-docs |
| yolo-auto | api-key | bearer | https://yolo-auto.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| youcom-search | search | bearer | https://api.you.com/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| yuanbao-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| zai | api-key | bearer | https://api.z.ai/api/paas/v4 | static (21 models) | from-reference-metadata-only |
| zai-web | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| zcode | no-auth | none | — | none (live /v1/models at add) | from-reference-metadata-only |
| zed | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| zed-hosted | oauth | oauth | — | none (live /v1/models at add) | from-reference-metadata-only |
| zeldoc | api-key | bearer | https://api.zeldoc.ai/v1 | static (1 models) | from-reference-metadata-only |
| zenifra | api-key | bearer | https://ai.zenifra.com/v1 | static (13 models) | from-reference-metadata-only |
| zenmux | api-key | bearer | https://zenmux.ai/api/v1 | static (99 models) | from-reference-metadata-only |
| zenmux-free | web-cookie | cookie | — | none (live /v1/models at add) | from-reference-metadata-only |
| zerogpu | api-key | bearer | https://api.zerogpu.ai/v1 | static (9 models) | from-reference-metadata-only |
| zerolimitai | api-key | bearer | https://www.zerolimitai.com/api/v1 | none (live /v1/models at add) | from-reference-metadata-only |
| zhipuai | api-key | bearer | https://open.bigmodel.cn/api/paas/v4 | static (19 models) | from-reference-metadata-only |
| zro | api-key | bearer | https://zro.moonmath.ai/v1 | static (5 models) | from-reference-metadata-only |
| zylo-api | api-key | bearer | https://api.zyloai.net/v1 | none (live /v1/models at add) | from-reference-metadata-only |
