# Polza in NeoChat

Run [the server](running-locally.md) and enter your Polza API key under Settings → Account. The key stays in this browser and travels to NeoChat with each request that needs it. The optional Image API key overrides it for media. Existing keys from other providers are ignored. Use HTTPS outside localhost.

## Model library

The initial list in [configs/models.json](../configs/models.json) contains 35 chat models and five image generators. The order groups families by capability and puts newer versions first within a family. The tier names and inherited task scores are local routing estimates. Model availability, route names, supported inputs, context windows and token rates come from [Polza's catalog](https://polza.ai/api/v1/models?include_providers=true). USD figures use the project's internal conversion rate.

The picker refreshes on demand after ten minutes. Newer releases from the supported families can join the list. Set `MODEL_CATALOG_LIVE=false` for exactly the checked-in list. The most recent successful list survives refresh errors in the running process.

Add a personal model using its full ID, such as `anthropic/claude-fable-5.2`, or a link under `https://polza.ai/models/`. Check any old custom aliases against Polza's model IDs. Users can rename entries, change their order, and move them into Legacy. With live metadata enabled, manually added video models with explicit duration, resolution, aspect ratio and per-generation price choices can use the video composer. No video models are pinned.

## Routing and search

- Settings → General → Flex sets a preference. A model marked “Flex available” sends a provider allowlist with fallback disabled when enabled. Otherwise NeoChat excludes that model's known Flex routes. Models without a Flex route keep normal routing. [Provider selection](https://polza.ai/docs/gaidy/provider-selection.md)
- Choose an engine in Settings → General → Web search. Search is off until you choose. Auto lets a tool-capable model decide when to search. On and `@search` require a search first. A failed search is reported and the engine never changes automatically.
- Polza · Google pins the [web plugin](https://polza.ai/docs/gaidy/web-search.md) to `engine=google`. On uses the selected model. Auto calls the plugin through a helper model only on demand.
- Perplexity Sonar Pro and Sonar use `perplexity/sonar-pro` and `perplexity/sonar` respectively, through your Polza key. Each group of up to five queries becomes one research prompt without conversation history or local tools. The generated synthesis may omit individual queries. Source cards use citations, structured results and links in the response.
- A subagent gets one task using the same model and key, with a separate charge. It receives no chat history, files or tools. The parent can delegate up to three tasks per answer and gets the results in tool-call order.
- Chat uses `/api/v1/chat/completions`. The client requests streaming usage and retains reasoning details for tool continuations. Claude uses [explicit cache breakpoints](https://polza.ai/docs/osobennosti/caching.md). Other routes handle caching automatically where supported. The actual reported RUB cost takes precedence over estimates.
- Media uses `/api/v1/media`. Settings → Usage reads `/api/v2/balance`. Neither live model access nor paid calls are required for the local test suite.
