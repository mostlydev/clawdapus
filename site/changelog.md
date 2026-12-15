---
outline: deep
---

# Changelog

[Latest release](https://github.com/mostlydev/clawdapus/releases/latest) | [All releases](https://github.com/mostlydev/clawdapus/releases)

## Roadmap

| Phase | Status |
|-------|--------|
| Phase 1 -- Clawfile parser + build | Done |
| Phase 2 -- Driver framework + pod runtime + OpenClaw + volume surfaces | Done |
| Phase 3 -- Surface manifests, service skills, CLAWDAPUS.md | Done |
| Phase 3.5 -- HANDLE directive + social topology (Discord, Telegram, Slack) | Done |
| Phase 3.6 -- INVOKE scheduling + Discord config wiring | Done |
| Phase 3.7 -- Social topology: mentionPatterns, allowBots, peer handle users | Done |
| Phase 3.8 -- Channel surface bindings | Done |
| Phase 4 -- Shared governance proxy integration + credential starvation | Done |
| Phase 4.5 -- Interactive claw init & claw agent add (canonical layout) | Done |
| Phase 4.7 -- Nanobot + PicoClaw + NullClaw + MicroClaw drivers | Done |
| Phase 4.8 -- Hermes driver + shared helper extraction | Done |
| Phase 4.9 -- Peer handles, mention safety, healthcheck passthrough | Done |
| Phase 4.10 -- Capability evolution wave: compiled tools + memory plane | Done (ADRs 020-021) |
| Phase 4.6 -- Unified worker architecture (config, provision, diagnostic) | Design |
| Phase 5 -- Fleet Governance: Master Claw, telemetry, context feeds | Done (ADRs 012-015) |
| Phase 6 -- Recipe promotion + worker mode | Planned |

## Unreleased

- **Default runtime change on Apple Silicon Macs (`darwin/arm64`)** — `claw` now defaults to Apple's `container` runtime (macOS 26+) instead of Docker Compose on Apple Silicon Macs, with no silent fallback. Linux, Windows, and Intel Macs continue defaulting to Docker Compose. **To keep Docker as your default on Apple Silicon, set `export CLAW_RUNTIME=docker` (or pass `--runtime docker`).** Existing pods already up on Docker continue routing to Docker (and active legacy pre-journal `compose.generated.yml` pods refuse Apple takeover until `claw down --runtime docker`). On Apple Silicon without Apple's `container` CLI installed or running, commands fail closed with instructions to start it or pass `--runtime docker`; with it running, stopped pods start against Apple's separate `linux/arm64` image store and Docker-only features (`claw compose`, `claw up --fix`, `claw-api`, schedules, `claw runs`, stdio MCP sidecars, model-family resolution) require `--runtime docker`.
- `claw pull`, `claw build`, and `claw inspect` operate on the Apple `linux/arm64` image store (refusing non-arm64 images and Dockerfiles over 16,000 bytes, and skipping Docker-socket-only `clawdash`/`claw-api` on `claw pull`).
- `claw up -d` on Apple compiles a secret-free `pod.generated.json`, monitors pod-declared restart and health policies with a thin per-pod watcher (exact VM boot-log `on-failure`, in-place consumer `/etc/hosts` updates on producer IP changes, `monitor-stopped` detection), and supports `claw ps`, `claw logs`, `claw health`, and `claw down`.
- `claw up` records the active runtime in `.claw-pod-state.json` beside `claw-pod.yml`, and `claw down` removes it. Lifecycle commands follow the journal and refuse conflicting overrides. Add `.claw-pod-state.json`, `pod.generated.json`, and `.claw-apple/` to your ignore list alongside `compose.generated.yml`.

## v0.37.0 <Badge type="tip" text="Latest" /> {#v0-37-0}

*2026-11-12*

- Task-home launches can select sealed reference snapshots from template-declared versioned roots. Selected IDs and manifest digests are recorded in status, and changed snapshots are refused before worker spawn.

## v0.36.1 {#v0-36-1}

*2026-11-10*

- Fix: deliverables written by a worker on a Linux host could not be read by the supervisor, which runs as another user, and were reported as an empty list. The worker's wrapper now makes `deliverables/` and the regular files directly in it readable at the start and end of every turn, leaving the rest of the home private, and the supervisor creates the directory with each home. A directory or file the supervisor is refused is now `deliverables_unreadable` (503), never an empty list or `deliverable_unknown`. Files from a turn killed mid-way are published when the next run for that home starts. Recompile to pick up the wrapper change.

## v0.36.0 {#v0-36-0}

*2026-11-10*

- Deliverables: a task-home worker puts files for its requester in `deliverables/` at the top of its home, and the supervisor serves them through `GET /v1/homes/{installation}/{home}/deliverables` (list with size, digest and time) and `…/deliverables/{name}` (base64 in JSON, optional `?sha256=` to refuse a file that changed). Regular files up to 512 KiB, flat, at most 200 listed; links, FIFOs and subdirectories are never followed or served. The worker contract tells the worker about the directory, so Hermes task-home templates get a new ID on the next `claw up`.

## v0.35.0 {#v0-35-0}

*2026-11-10*

- Model families now resolve on the ChatGPT plan route: `chatgpt/@<family>` with a pattern and no price ceilings. The pinned cllama (v0.18.0 or later) reads the signed-in account's own model list; `claw` never reads the sign-in and the API-key model list is not used in its place.

- Fix: each task-home run's private network now takes a /29 from one range set aside for runs (`10.213.0.0/16` by default, `CLAW_RUN_SUBNET_BASE` on `claw runs serve` to change it) instead of a whole block from Docker's default address pools. Concurrent runs no longer consume the daemon’s default subnet allocations. A foreign network that overlaps the configured range can still cause a spawn failure; choose a different range in that case. A run that cannot get a block is refused with `network_unavailable`.

- Model families now resolve on the Vercel AI Gateway: `vercel/@<family>` with a pattern over the gateway ID. Members are the language models the gateway reports as eligible for the team, and the price ceiling is checked against the gateway's own listed prices, tiers and the highest price among the providers serving the model.

- Model families: `GET /v1/templates` and a run's status now show `requested` beside the concrete `ref` for a chain entry resolved from a family (`openai/@terra`). The value is part of the compiled template and its ID, so a template that uses a family gets a new ID on the next `claw up`; exact-model templates are unchanged. `claw runs doctor` reports family drift read-only: up to date, a newer candidate within the family and price ceilings, a newer member that is not eligible and why, a locked model absent from the current listing, or an unavailable listing. Service data policy is explicitly not assessed by this report; `claw up` rechecks it.

## v0.34.0 {#v0-34-0}

*2026-11-10*

- Hosted capabilities: a service may declare `x-claw.hosted-capabilities` (`web_search`, `code_interpreter`, `file_search`, `image_generation`), compiled into its cllama context. With cllama v0.17.0, provider-hosted features are refused on the final request unless granted, whatever the data policy; a remote MCP server and vendor plugins cannot be granted. Per-run services cannot declare a grant, so per-run workers run with none. A service under a fully permissive data policy that already uses a hosted feature needs the grant after upgrading.

## v0.33.0 {#v0-33-0}

*2026-11-10*

- Runtime proxy pin advances to cllama v0.16.0, whose read-only price export supplies model-family price bounds. Existing subscription and API request routing is unchanged. cllama v0.16.0 also prices `openai/gpt-6.1-terra` and `openai/gpt-6.1-sol`, so their requests are now costed and count toward budget caps; before, their cost was recorded as unknown.

- Model families: a model slot may name a version-free family (`openai/@terra`) declared once in pod-level `x-claw.model-families` with a pattern and price ceilings. `claw up` resolves it to the highest-versioned member of the provider's model list that the pinned cllama prices exactly within the ceilings, prints any move, and records the choice in `models.lock`. Supported for `openai`, `xai`, `google` and `meta` API-key routes on their standard endpoints; needs cllama v0.16.0 or later for its price export. Exact model IDs behave as before.

- Docs: correct the v0.32.2 exit-field guidance. Public run status exposes `exit_code`; the original Hermes exit is retained in the persisted ledger at `exit_observed.runner_code`, not in a public `exit.runner_code` field. Runtime behavior is unchanged.

- Per-run launch specs accept an optional `template_id`. A launch is refused with `template_changed` (409) when the template was recompiled after the spec was built, so a spec queued outside the supervisor cannot be rebound to another model chain or tool grant. `GET /v1/templates` lists each compiled template's ID and concrete model chain, and a run's status now carries the `template_id` and `models` it was admitted with.

## v0.32.2 {#v0-32-2}

*2026-11-10*

- Fix: a Hermes task-home run no longer fails when Hermes's session line is missing from stderr. The wrapper now proves the turn's session from the home's store (the saved session or its compression continuation; on a first run, the one new session without a parent) and uses Hermes's own report only as a cross-check. The pinned Hermes background review thread redirects the process's stderr, which could drop that line and end a stored, successful turn with exit 70.
- Task-home failures name their cause: `worker_runner_exit`, `worker_turn_not_stored`, `worker_session_unproven`, `worker_session_locator_malformed`, `worker_home_invalid` or `worker_usage` in the run's failure reason and the `end` callback's `reason`, with `exit.runner_code` for a failed runner. The report is an allowlisted name only; no worker output is kept.
- Existing task-home templates need regeneration: after installing the patch, stop the supervisor with no unfinished runs, run `claw up -d`, then restart `claw runs serve`. Existing homes remain in place.

## v0.32.1 {#v0-32-1}

*2026-11-10*

- Fix: ChatGPT plan replies without a Content-Type header are parsed under the existing stream bounds and require a valid completed response. Safe failure diagnostics identify the HTTP status and internal branch without logging body text or sign-in data.
- Fix: OpenAI models absent from the built-in compatibility list can recover from structured token-limit and sampling-parameter rejections through bounded Responses retries. Validated replies teach an endpoint-specific in-memory hint; exact model selections stay unchanged.
- Live verification now covers plan-first first turns, exact-session resume, separate-home control, plan-only Terra requests, an empty-store negative control, and API-key GPT-6.1 Terra adaptation with reuse across runs.

## v0.32.0 {#v0-32-0}

*2026-11-10*

- **Task homes for per-run workers** ([#394](https://github.com/mostlydev/clawdapus/issues/394), [ADR-027](https://github.com/mostlydev/clawdapus/blob/master/docs/decisions/0027-task-home-per-run-profile.md)). A per-run service can opt in with `x-claw.run.home` to a second profile: a persistent home per task, a Hermes worker with a shell and files, and each later run resuming the worker's own session. The stateless PicoClaw profile is unchanged.
  - A launch names a home by an opaque ID; one run at a time may use it. `claw runs home status` and `claw runs home rm` inspect and delete homes.
  - Each run has its own network and a fresh cllama token that is never written into the home.
  - A run can end with a question for a person, reported as `result.outcome: question`. The `end` callback of a task-home run carries `result_outcome` and `session` ([#396](https://github.com/mostlydev/clawdapus/issues/396)); stateless callbacks are unchanged.
  - A networkless read-only meter cancels oversized homes at `run.home.max-bytes` (default 1 GiB). This watchdog is not a hard quota; see the [guide](/guide/per-run-workers#task-homes).
- **Plan sign-in routes for per-run workers** ([#398](https://github.com/mostlydev/clawdapus/issues/398)). With cllama v0.15.0, a model chain can name `chatgpt/<model>`: requests are served from the operator's ChatGPT plan through OpenAI's documented Sign in with ChatGPT plan usage, for an operator's own agents on their own host.
  - Order and fallback are the declared chain. `chatgpt/…` then `openai/…` tries the plan first and the API key second; `chatgpt/…` alone never uses a key. The chain is part of the template ID.
  - The operator signs in with one command on the host. The sign-in lives only in cllama's auth directory, and no worker can reach it.
  - A task-home run's status and `end` callback report `served_by`, `served_by_complete` and `last_plan_failure`. Stateless callbacks are unchanged.
  - `GET /v1/subscriptions` on the run supervisor and `claw runs doctor` show sign-in state without a run.
  - Vercel AI Gateway (`vercel/<provider>/<model>`) and OpenAI direct routes are covered by the same live test on the Hermes task-home worker. See the [guide](/guide/per-run-workers#model-routes-and-plan-sign-ins).

- **Runtime pins:** the five Clawdapus infra images move to `v0.32.0`; cllama moves to [v0.15.0](https://github.com/mostlydev/cllama/releases/tag/v0.15.0). Hermes stays at `v2026.6.19-claw.3`.
- **Verification limits:** live routing checks used real Hermes containers and synthetic provider responses. Real ChatGPT sign-in/inference, a real Vercel key, and a native Linux host task-home run remain unverified.

## v0.31.0 {#v0-31-0}

*2026-10-25*

Pins cllama v0.14.0.

- **Breaking: data policy, conservative by default** ([#390](https://github.com/mostlydev/clawdapus/issues/390)). cllama now enforces a [data policy](/guide/data-policy) on every model request, including each fallback. The default allows processing only in the US or EU, no provider training, no provider retention, and no local content retention.
  - A requirement passes only when the provider applies a per-request control cllama sets, or when the pod attests an account-level guarantee for that exact endpoint. Otherwise the request is refused, and an audit intervention names the unmet requirement.
  - **Migration:** most existing pods will see requests refused until they declare `x-claw.data-policy-defaults` with attestations matching their real provider accounts, or explicitly relax the policy. See [Upgrading](/guide/data-policy#upgrading).
  - Session history now keeps metadata only by default, so budgets and cost reporting still work. Set `local-retention: allowed` to keep content for `claw history` and memory replay.
- **Per-run reasoning effort** ([#384](https://github.com/mostlydev/clawdapus/issues/384)). `x-claw.reasoning-effort` maps a per-run template's model slot to `none`, `minimal`, `low`, `medium` or `high`, which the PicoClaw worker sends on every request for that slot. Templates without it are unchanged.
- **Meta provider keys** ([#386](https://github.com/mostlydev/clawdapus/issues/386)). `META_API_KEY` (and `META_API_KEY_1`, `META_BASE_URL`) under `x-claw.cllama-env` seed cllama's `meta` provider for `meta/<model>` refs. Requires the cllama release that adds the provider.
- **Observed trace capture epoch** ([#388](https://github.com/mostlydev/clawdapus/issues/388)). `claw runs` health reports the trace capture epoch cllama last wrote, and each run's status records the epoch observed just before its worker started (`capture_epoch`, `capture_epoch_observed_at`). The values are file-observed, not proof of the live proxy process.
- **Per-run OpenRouter provider preferences** ([#391](https://github.com/mostlydev/clawdapus/issues/391)). `x-claw.provider-preferences` pins an `openrouter/*` slot's upstream endpoints (`only`) and can require zero retention, no data collection, no fallbacks and full parameter support. Every value can only narrow routing.

## v0.30.0 {#v0-30-0}

*2026-10-23*

- **Run trace journal** through **cllama [v0.13.0](https://github.com/mostlydev/cllama/releases/tag/v0.13.0)** ([cllama#60](https://github.com/mostlydev/cllama/issues/60)). Set `CLLAMA_TRACE_JOURNAL=on` in `cllama-defaults.env` to record every admitted request as a durable segment sealed with a SHA-256 digest, with hidden reasoning dropped and credentials redacted. For per-run workers, a capture epoch, per-request admission sequence and a revocation seal let an orchestrator prove every request of a run was captured. Off by default. See [cllama · Trace Journal](/guide/cllama#trace-journal).
- **Per-run service bearers** ([#382](https://github.com/mostlydev/clawdapus/issues/382)). Per-run descriptor bearer credentials resolve from explicit proxy-only `cllama-env`, keeping service authentication out of worker artifacts while preserving credential-rotation identity.
- **Per-run context ownership** ([#379](https://github.com/mostlydev/clawdapus/issues/379)). Private proxy context directories are created before per-run-only pods start, so rootful Docker no longer takes ownership of the bind source.
- **Dashboard publication controls** ([#380](https://github.com/mostlydev/clawdapus/issues/380)). `CLAW_DASHBOARD_BIND` sets an explicit dashboard host IP and `CLAWDASH_ENABLED=false` omits clawdash. Host binding stays separate from the container listener and preserves the per-run revocation endpoint.
- **Pins infra images**: `claw-api` / `clawdash` / `claw-wall` / `claw-channel-memory` / `claw-mcp-stdio` move to `v0.30.0` with no code changes. cllama moves to [v0.13.0](https://github.com/mostlydev/cllama/releases/tag/v0.13.0). `hermes-base` stays at `v2026.6.19-claw.3`.

## v0.29.1 {#v0-29-1}

*2026-10-21*

- **Per-run workers reach real models** ([#377](https://github.com/mostlydev/clawdapus/issues/377)). PicoClaw per-run workers speak only OpenAI chat/completions, so direct Anthropic keys failed without OpenRouter, and current OpenAI GPT-6 models rejected the parameters PicoClaw sends. Both now work through **cllama [v0.12.0](https://github.com/mostlydev/cllama/releases/tag/v0.12.0)**:
  - Native Anthropic for OpenAI-format runners ([cllama#56](https://github.com/mostlydev/cllama/issues/56)). Requests that resolve to an Anthropic provider are translated to Messages at the provider boundary, so `anthropic/<model>` bills the declared Anthropic key. Sampling fields current Claude models reject are dropped and audited.
  - Current OpenAI reasoning models ([cllama#58](https://github.com/mostlydev/cllama/issues/58)). The documented GPT-6 families use the Responses adapter, and their rejected sampling defaults are dropped and audited.
  - Diagnosable provider rejections ([cllama#57](https://github.com/mostlydev/cllama/issues/57)). `upstream_error` audit events carry allowlisted error code, type and parameter fields, never provider messages, bodies or credentials.
- **Live per-run acceptance**: `TestSpikePerRunProviderLive` runs a real PicoClaw worker against native Anthropic and checks the answer, usage and history, callbacks, revocation and cleanup. `CLAW_SPIKE_PINNED_CLLAMA=1` runs it against the pinned published proxy.
- **Pins infra images**: `claw-api` / `clawdash` / `claw-wall` / `claw-channel-memory` / `claw-mcp-stdio` move to `v0.29.1` with no code changes. cllama moves to [v0.12.0](https://github.com/mostlydev/cllama/releases/tag/v0.12.0). `hermes-base` stays at `v2026.6.19-claw.3`.

## v0.29.0 {#v0-29-0}

*2026-10-20*

- **Pinned OpenClaw refresh** — pins OpenClaw 2026.10.5 with Node 24.22.0, adopts keyed agent configuration and rejects overrides conflicting with cllama routing. SQLite state and transcripts persist per ordinal while writable plugins and auth profiles remain temporary. Image and pod INVOKE schedules use claw-api, adding that sidecar to image-only scheduled pods. (#373)
  - Official Discord and Slack plugins are pinned in the image; Telegram remains bundled. Telegram and Slack now use the current `botToken` schema.
  - Scheduled wakes use fresh sessions and require an explicit target for automatic final delivery. Untargeted wakes no longer post to a remembered route. Explicit OpenClaw timeout settings must be 1–900 seconds, including services without schedules.

- **Per-run workers** ([#372](https://github.com/mostlydev/clawdapus/issues/372)): one isolated, one-shot worker per unit of work for an external orchestrator. The orchestrator never touches Docker.
  - A pod service with `x-claw.lifecycle: per-run` compiles at `claw up` into a run template: a pinned image, a tool grant and limits.
  - `claw runs serve` launches, monitors and cancels workers over a Unix socket that authenticates the peer UID in both directions.
  - Every run is its own Compose project, so Compose stays the only lifecycle writer.
  - Every run gets its own cllama identity.
  - Workers run as uid 65534 with a read-only root filesystem, a tmpfs `/tmp` and no host mounts, on a dedicated `internal` network connecting the workers and cllama.
  - Launches are idempotent per installation and run ID, with a spec digest (RFC 8785) and a generation fence. A cancel always beats a delayed launch, and a cancelled run never comes back.
  - A run reports `revoked` after cllama's durable fence acknowledges it or full-pod teardown verifies proxy termination and removes its context; `stopped` also requires no labelled worker container to remain.
  - Runs are bounded by `authority_expires_at` and `max-runtime`.
  - Optional credential custody drives a start/heartbeat/end callback contract against a configured origin.
  - `claw up` and `claw down` share the supervisor's pod lock. `claw down` can recover from an unavailable proxy through verified full-pod termination.
  - PicoClaw only in v1, with the one-shot contract pinned on v0.2.7. See the [per-run workers guide](/guide/per-run-workers).
  - **cllama moves to [v0.11.0](https://github.com/mostlydev/cllama/releases/tag/v0.11.0)**: the durable revocation fence ([cllama#54](https://github.com/mostlydev/cllama/issues/54)) on both listeners, content-free dispatch audit, and the managed duplicate-failure retry fix.
- **`claw audit` keeps cllama revocation evidence**: `tool_dispatch` and `revocation` events retain `dispatch_id`, `dispatch_status`, `revocation_generation`, `admitted_before_revoke` and `refused_after_revoke` as exact integers. Dispatch records do not count as tool calls.
- **Pins infra images**: `claw-api` / `clawdash` / `claw-wall` / `claw-channel-memory` / `claw-mcp-stdio` move to `v0.29.0`. `claw-api` carries the per-invocation scheduled-turn timeouts and must match this release. cllama moves to [v0.11.0](https://github.com/mostlydev/cllama/releases/tag/v0.11.0). `hermes-base` stays at `v2026.6.19-claw.3`; the Hermes upstream refresh is tracked separately in [#375](https://github.com/mostlydev/clawdapus/issues/375).
- Known limitation: the OpenClaw runner image pins the top-level OpenClaw, Discord and Slack packages by SHA-512, but npm resolves their transitive dependencies at build time.


## v0.28.1 {#v0-28-1}

*2026-08-03*

- **cllama moves to [v0.10.0](https://github.com/mostlydev/cllama/releases/tag/v0.10.0)** -- three opt-in proxy knobs, all validated and audit-observable: `CLLAMA_RESPONSES_DEFAULT_REASONING_EFFORT` (default reasoning effort for Responses-adapted requests that omit one; invalid values skip injection and emit an intervention instead of failing the model fleet-wide), `CLLAMA_RESPONSES_REQUIRED_TOOL_CHOICE_AS_AUTO` (relaxes `tool_choice: "required"` at the adapter boundary, each rewrite logged), and `CLLAMA_TOOL_ARG_PRUNE_SENTINELS` (model-scoped pruning of optional tool args set to their schema minimum -- a filler habit of specific model families). Set them via `x-claw.cllama-defaults.env`.
- Infra image pins stay at `v0.28.0` (no `claw-api`/`clawdash`/`claw-wall`/`claw-channel-memory`/`claw-mcp-stdio` code changes); `hermes-base` stays at `v2026.6.19-claw.3`.

## v0.28.0 {#v0-28-0}

*2026-08-03*

- **Ordered fallback model chains** ([ADR-019 amendment](https://github.com/mostlydev/clawdapus/blob/master/docs/decisions/0019-model-policy-authority-and-declared-failover.md), [#359](https://github.com/mostlydev/clawdapus/issues/359)) -- `x-claw.models.fallback` (and `models-defaults`) now accepts an ordered list. The compiled model policy emits every chain link as a `fallback`-slot entry, so cllama's declared failover traverses the full chain in order when providers are exhausted. The fallback family merges atomically across defaults, service overrides, and image labels -- chains never interleave. OpenClaw receives the whole chain natively (`agents.defaults.model.fallbacks`); `claw init import` now preserves full source fallback chains instead of truncating to one.
- **Responses-only model support via [cllama v0.9.0](https://github.com/mostlydev/cllama/releases/tag/v0.9.0)** -- cllama translates responses-only OpenAI models (`gpt-5.6*`, `gpt-5-pro*` built in) at the provider boundary while agents keep the chat/completions contract; every governance surface observes the unchanged shape. Extend coverage with `CLLAMA_RESPONSES_API_MODELS` or disable with `CLLAMA_RESPONSES_API_DISABLED` via `x-claw.cllama-defaults.env`. Documented in the [cllama guide](/guide/cllama#responses-only-models). A new spike (`TestSpikeOrderedModelFailover`) proves the compiled two-fallback chain end-to-end: red on cllama v0.7.8, green on v0.9.0.
- **`x-claw.terminalOnSuccess` validated at compile time** -- the managed-tool annotation must be a JSON boolean; `claw up` now fails closed on other types instead of letting cllama silently ignore the annotation at runtime. Unknown annotation keys still pass through untouched.
- **Examples and docs refreshed to current provider model shapes** -- stale references (`gpt-4o`, `claude-sonnet-4`, `claude-haiku-3-5`, `claude-opus-4-1`) move to current models priced by cllama v0.9.0 (`gpt-5.6`, `claude-sonnet-5`, `claude-opus-5`, `claude-haiku-4-5`, `gemini-3.6-flash`).
- **NanoClaw, MicroClaw, and NullClaw drivers retired** ([ADR-026](https://github.com/mostlydev/clawdapus/blob/master/docs/decisions/0026-runner-adoption-and-retirement.md), [#353](https://github.com/mostlydev/clawdapus/issues/353)) -- a reproducible upstream-adoption audit (`scripts/runner-adoption-snapshot`, dated evidence under `docs/evidence/`) exposed three ambiguous maintenance cases, and the maintainer chose to stop carrying them. Retired `CLAW_TYPE`s now fail `claw up` with a migration error pointing to Hermes instead of a generic unknown-driver message. The retained set is `openclaw`, `hermes`, `nanobot`, and `picoclaw`; the rollcall conformance pod and trading-desk example were revised to keep full coverage across all four.
- **Slow scheduled wakes no longer block unrelated targets** -- claw-api dispatches due targets concurrently while serializing wakes per runner, coalesces overlapping slots without regressing next-fire state, rejects duplicate manual fires with a conflict, and drains active scheduler dispatches cleanly on shutdown. Coalesced slots are now recorded in schedule state (`suppressed_slots`, `last_suppressed_at`) and surfaced on the clawdash schedule card, so a schedule whose wake outruns its own cadence no longer reads as perfectly healthy. Closes [#347](https://github.com/mostlydev/clawdapus/issues/347).
- **Manual schedule fires honor runner wake budgets** -- `claw api schedule fire` now gives the in-container request 2 minutes 5 seconds and its outer compose transport 2 minutes 10 seconds, enough to return the final result of the longest supported runner wake. Other schedule operations retain their short defaults, and an explicit `--exec-timeout` still overrides the outer transport. Closes [#348](https://github.com/mostlydev/clawdapus/issues/348).
- **Hermes scheduled wakes get a runner-sized timeout** -- claw-api now gives `hermes-exec` the same two-minute wake budget as other runner-native cron paths, preventing a successfully triggered Hermes job from being recorded as `exec timed out` solely because the runner took longer than the generic 30-second transport budget. Closes [#345](https://github.com/mostlydev/clawdapus/issues/345).
- **Pins infra images** -- `claw-api` / `clawdash` / `claw-wall` / `claw-channel-memory` / `claw-mcp-stdio` move to `v0.28.0`; cllama moves to [v0.9.0](https://github.com/mostlydev/cllama/releases/tag/v0.9.0). `hermes-base` stays at `v2026.6.19-claw.3`.

## v0.27.0 {#v0-27-0}

*2026-07-01*

- **Policy plane -- opt-in contract-derived governance** -- cllama gains an optional `PolicyEvaluator` (enabled by setting `CLLAMA_POLICY_URL`) with five interception points over an HTTP policy sidecar: a pre-flight request gate, a managed-tool filter, prompt decoration, a response gate/amend, and an asynchronous score/drift callback. With no policy service configured the proxy stays byte-identical passthrough (a conformance test enforces this across both request formats, plain/managed, and streaming/non-streaming). `enforce`/`guide` contract includes now compile into a per-agent `rules.json` (RulesManifest v1) in the context mount, which the sidecar reads by path + digest. Governor agents are `policy_exempt` (non-recursion); gates default to fail-closed (set `CLLAMA_POLICY_FAIL_MODE=open` to fail-open) while decoration and scoring always fail open. Requires [cllama v0.7.7](https://github.com/mostlydev/cllama/releases/tag/v0.7.7). Closes [#307](https://github.com/mostlydev/clawdapus/issues/307), [#308](https://github.com/mostlydev/clawdapus/issues/308).
- **Pins infra images** -- the `claw-api` / `clawdash` / `claw-wall` / `claw-channel-memory` / `claw-mcp-stdio` images move to `v0.27.0`; cllama moves to [v0.7.7](https://github.com/mostlydev/cllama/releases/tag/v0.7.7). `hermes-base` stays at `v2026.6.19-claw.2`.

## v0.26.0 {#v0-26-0}

*2026-07-01*

- **Channel memory collapses repeated low-change decisions** -- deterministic channel-memory now emits a sparse `decision_repeat` block for same-author, same-channel, same-day repeated no-change decisions while preserving source message IDs for lookup. The digest assembler prefers that block over the covered raw excerpts, reducing repetitive context without hiding hard events. Refs [#260](https://github.com/mostlydev/clawdapus/issues/260).
- **Channel memory elides low-value acknowledgements** -- exact short acknowledgements such as "ok", "thanks", and "got it" now collapse into sparse `low_value_ack` digest blocks by channel/hour before they can bloat raw awareness feeds. Context-bearing messages and hard events remain explicit. Refs [#260](https://github.com/mostlydev/clawdapus/issues/260).
- **Channel memory summarizes long messages off the hot path** -- the async digest worker now generates cached `message_summary` blocks for individual long raw messages, keyed by message identity, content hash, provider, model, and compactor version. `/digest` prefers the summary over the full raw excerpt while hard events and shorter context-bearing messages remain explicit. Refs [#260](https://github.com/mostlydev/clawdapus/issues/260).
- **Age-tiered channel-memory digests** -- `/digest` gains a `budget.raw_recent` age tier so deterministic `raw_excerpt` blocks only serve inside the recent window, while hard events, tombstones, sparse rollups, and LLM summaries are preserved across the full requested horizon; claw-wall requests the age-tiered window. Together these four slices give compact, recency-tiered channel-awareness feeds for long channel tails. Closes [#260](https://github.com/mostlydev/clawdapus/issues/260).
- **cllama v0.7.6 -- managed-tool soft-deadline + bounded history** -- managed-tool turns approaching the hard total-timeout now get a soft-deadline finalization round (tools disabled, a stale-data instruction injected, one final response) instead of a bare timeout; session-history tool traces record per-round wall time and prompt tokens; and each agent `history.jsonl` rotates at a configurable byte cap with reads spanning the rotated file. Requires [cllama v0.7.6](https://github.com/mostlydev/cllama/releases/tag/v0.7.6).
- **Pins infra images** -- the `claw-api` / `clawdash` / `claw-wall` / `claw-channel-memory` / `claw-mcp-stdio` images move to `v0.26.0`; cllama moves to [v0.7.6](https://github.com/mostlydev/cllama/releases/tag/v0.7.6). `hermes-base` stays at `v2026.6.19-claw.2`.

## v0.25.0 {#v0-25-0}

*2026-06-27*

- **Context block manifests** -- `x-claw.context.blocks` compiles short operator-authored context blocks into per-agent `context-blocks.json` files, with pod-level inheritance, service-level replacement, and explicit empty-list suppression. Blocks carry a `kind` tag, support `before_feeds` or `after_feeds` placement, and are exposed by claw-api and Clawdash alongside other runtime JSON so operators can verify the prompt-shaping input before relying on paired cllama runtime injection. Requires [cllama v0.7.5](https://github.com/mostlydev/cllama/releases/tag/v0.7.5). Closes [#324](https://github.com/mostlydev/clawdapus/issues/324).
- **Pins infra images** -- the `claw-api` / `clawdash` / `claw-wall` / `claw-channel-memory` / `claw-mcp-stdio` images move to `v0.25.0`; cllama moves to [v0.7.5](https://github.com/mostlydev/cllama/releases/tag/v0.7.5). `hermes-base` stays at `v2026.6.19-claw.2`.

## v0.24.0 {#v0-24-0}

*2026-06-23*

- **Proxy-enforced compute budgets and request-rate caps** -- new `x-claw.budget` / `x-claw.budget-defaults` compile per-agent spend and request caps into cllama context. cllama checks the current session-history window before OpenAI-compatible or Anthropic-format dispatch, returns 429 with `budget_exceeded` or `rate_limited` when a cap is reached, and logs the matching intervention. Ledger read failures default to fail-open with `budget_check_unavailable` telemetry, with `CLLAMA_BUDGET_FAIL_MODE=closed` available for strict deployments. `fleet.budget.set` now writes live overrides that cllama reads from the mounted governance directory on each request, so operators and Master Claw governors can raise caps without rebuilding the pod. Closes [#310](https://github.com/mostlydev/clawdapus/issues/310).
- **Hermes runtime telemetry stays out of content channels** -- managed Hermes chat services now keep lifecycle, retry/fallback, provider-failure, and background-review status in logs by default instead of delivering it as channel prose. Operators can opt visible status back in with `HERMES_CHAT_STATUS_DELIVERY=on` and background-review summaries with `display.memory_notifications`. The `hermes-base` image refreshes to upstream Hermes `v2026.6.19` with the Clawdapus compatibility patches rebased onto the new module layout. Closes [#257](https://github.com/mostlydev/clawdapus/issues/257), [#259](https://github.com/mostlydev/clawdapus/issues/259).
- **Policy plane architecture ratified** -- [ADR-025](https://github.com/mostlydev/clawdapus/blob/master/docs/decisions/0025-policy-plane.md) fixes the contract for cllama's optional policy sidecar: the interception points, the streaming-safety invariants, governor non-recursion, and the four-hook HTTP surface. Budget enforcement above ships as the first concrete enforcement -- in cllama core, independent of the policy plane. The hook implementation is deferred.
- **Pins infra images** -- the `claw-api` / `clawdash` / `claw-wall` / `claw-mcp-stdio` images move to `v0.24.0` (claw-api gains the `fleet.budget.set` live-override write path). cllama moves to [v0.7.4](https://github.com/mostlydev/cllama/releases/tag/v0.7.4). `hermes-base` moves to `v2026.6.19-claw.2`.

## v0.23.1 {#v0-23-1}

*2026-06-23*

- **Streaming watchdogs for cllama** -- cllama now bounds streaming upstream stalls with configurable first-byte and idle timers. Fallback to the next declared model candidate still happens only before downstream bytes are committed; after partial stream output, cllama emits an SSE error instead of replaying a half-written response. Configure with `CLLAMA_STREAM_FIRST_BYTE_TIMEOUT_MS` (default `300000`) and `CLLAMA_STREAM_IDLE_TIMEOUT_MS` (default `120000`). ([cllama v0.7.3](https://github.com/mostlydev/cllama/releases/tag/v0.7.3)) Closes [#319](https://github.com/mostlydev/clawdapus/issues/319).
- **Hermes effective contract visibility** -- Hermes runners now expose the merged behavioral contract plus `CLAWDAPUS.md` in cllama context and claw-api contract views, so dashboards and operators can inspect the same effective system contract the runner was given. Closes [#199](https://github.com/mostlydev/clawdapus/issues/199).
- **Hermes memory files are larger, bounded, and host-readable** -- `hermes-base` raises default memory limits, allows per-service overrides through `HERMES_MEMORY_INDEX_MAX_CHARS` and `HERMES_USER_MEMORY_MAX_CHARS`, evicts oldest entries when a new entry can fit after eviction, and rewrites `MEMORY.md` as `0666` so host operators and ACLs are not defeated on every write. Closes [#317](https://github.com/mostlydev/clawdapus/issues/317), [#318](https://github.com/mostlydev/clawdapus/issues/318).
- **Pins infra images** -- cllama moves to [v0.7.3](https://github.com/mostlydev/cllama/releases/tag/v0.7.3). `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` republish at `v0.23.1`; `hermes-base` moves to `v2026.5.16-claw.3`.

## v0.23.0 {#v0-23-0}

*2026-06-18*

- **Provider dispatch fallback on transport timeout / 5xx** — when an upstream request times out or returns an eligible 5xx, cllama now advances to the next declared model candidate before any downstream bytes are written, instead of returning the error. A single slow or failing provider no longer burns the whole request when a fallback candidate is configured; on the terminal candidate the upstream response is forwarded unchanged (status and body preserved). The per-candidate request timeout is configurable via `CLLAMA_DISPATCH_CANDIDATE_TIMEOUT_MS` (default `60000`); streaming requests are exempt, and auth/quota/rate-limit handling is unchanged. ([cllama v0.7.2](https://github.com/mostlydev/cllama/releases/tag/v0.7.2)) Closes [#205](https://github.com/mostlydev/clawdapus/issues/205).
- **Host-readable session history and context ledger** — per-agent channel-cursor and `context-ledger` directories are now created `0o777` with cursor files `0o666` so a non-root host operator can read them for `claw audit` and history export. They were previously created root-only (`0o700`/`0o600`), which blocked operator diagnostics on mounted history. ([cllama v0.7.2](https://github.com/mostlydev/cllama/releases/tag/v0.7.2)) Closes [#233](https://github.com/mostlydev/clawdapus/issues/233).
- **`claw up --fix` repairs stale memory and feed descriptors** — the runtime descriptor auto-refresh that already covered managed-tool subscriptions now also triggers on memory and feed subscription resolution failures, so a stale build-backed descriptor is refreshed and retried for all three subscription kinds. Closes [#226](https://github.com/mostlydev/clawdapus/issues/226).
- **Real repair for cross-UID runtime cleanup** — `claw up` rotation cleanup of `.claw-runtime.previous-*` now falls back to a privileged helper when a previous runtime directory holds container-written files owned by a foreign UID, instead of warning and leaving stale directories to accumulate as disk debt on long-running pods. Closes [#169](https://github.com/mostlydev/clawdapus/issues/169).
- **Deduplicated skills in generated context** — `CLAWDAPUS.md` no longer lists the same skill twice when a service manual and a generic operator skill resolve to the same path; the service-manual label wins. Closes [#200](https://github.com/mostlydev/clawdapus/issues/200).
- **CI test gate** — `go vet ./...` and `go test ./...` now run on every push to master and every pull request, with submodules checked out. Previously the suite only ran at release time. Closes [#311](https://github.com/mostlydev/clawdapus/issues/311).
- **Documentation honesty pass** — the manifesto, site, and `CLLAMA_SPEC` now state that the proxy *meters* compute and is the enforcement *point* rather than claiming it already enforces hard compute budgets or rate limits (silent model downgrade remains a real, shipped capability). `CLLAMA_SPEC` drops the unimplemented `drift_score` requirement, reframes §4B–D as the policy-plane contract slot, and documents the `channel_context_op` log type; the cllama guide backfills current managed-tool mediation behavior. Closes [#303](https://github.com/mostlydev/clawdapus/issues/303), [#304](https://github.com/mostlydev/clawdapus/issues/304), [#203](https://github.com/mostlydev/clawdapus/issues/203).
- **Repository hygiene** — removed a stray build binary from the repo root (now gitignored) and committed surviving design plans. Closes [#305](https://github.com/mostlydev/clawdapus/issues/305).
- **Pins infra images** — cllama moves to [v0.7.2](https://github.com/mostlydev/cllama/releases/tag/v0.7.2). `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` republish at `v0.23.0`; `hermes-base` stays at `v2026.5.16-claw.2`.

## v0.22.1 {#v0-22-1}

*2026-06-16*

- **Managed-tool duplicate calls replay the cached result instead of dropping data** — when a model repeats an identical managed tool call, cllama now replays the earlier model-facing result for the new tool call ID instead of returning a data-less HTTP 409. Previously a model that never received the earlier data on the repeat could re-issue the same call until the managed-tool round budget was exhausted, burning the whole turn on one tool without ever finalizing — the trigger was the rejection payload, not the model, so it reproduced independent of model. A consecutive-duplicate streak cutoff (`CLLAMA_MANAGED_DUPLICATE_STREAK_CUTOFF`, default `3`) forces graceful finalization for models that loop even after receiving the replayed result, and `CLLAMA_MANAGED_DUPLICATE_POLICY=reject` restores the legacy 409 behavior. Both OpenAI-compatible and Anthropic mediation paths are covered; `claw audit` gains a `duplicate_managed_tool_call_finalization` intervention. ([cllama v0.7.1](https://github.com/mostlydev/cllama/releases/tag/v0.7.1))
- **Pins infra images** — cllama moves to [v0.7.1](https://github.com/mostlydev/cllama/releases/tag/v0.7.1). `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` republish at `v0.22.1`; `hermes-base` stays at `v2026.5.16-claw.2`.

## v0.22.0 {#v0-22-0}

*2026-06-09*

- **Managed-tool mediation policy is now pod-configurable** — new `x-claw.tool-policy` (service level) and `x-claw.tool-policy-defaults` (pod level) tune `max-rounds`, `timeout-per-tool-ms`, and `total-timeout-ms` for cllama's managed-tool loop. Previously the policy was hardcoded (8 rounds / 30s per tool / 120s total), which made slow reasoning models fail entire mediated turns with 502 `context deadline exceeded` once they outgrew the 120s total budget. Omitted fields keep their defaults; a service-level block replaces the pod default. The merged policy compiles into each agent's `tools.json`. Closes [#285](https://github.com/mostlydev/clawdapus/issues/285).
- **Pre-dispatch tool schema validation** — cllama now validates model-emitted managed tool arguments against the manifest `inputSchema` before calling the providing service. Invalid calls are rejected in-round with a structured `schema_validation` result naming exact violations and JSON paths, including a wrong-nesting hint when a required property exists elsewhere in the payload — turning multi-round guess-and-retry loops against validating providers into a single correction. Validation fails open on schema constructs it does not understand and never blocks a call the provider would accept; `CLLAMA_TOOL_SCHEMA_VALIDATION=off` is the emergency rollback. New `managed_tool_schema_rejected` intervention in `claw audit`. ([cllama v0.7.0](https://github.com/mostlydev/cllama/releases/tag/v0.7.0))
- **Hash-free managed tool names** — tools are presented to models without the hex hash suffix when the sanitized name is unique within the agent's manifest. Some models consistently drop the suffix, which flooded the intervention stream with per-call recovery noise; the class is now eliminated for typical pods. Resolution still accepts canonical, current presented, and legacy hashed forms, so existing session histories keep replaying. ([cllama v0.7.0](https://github.com/mostlydev/cllama/releases/tag/v0.7.0))
- **Configurable feed fetch timeout** — `CLLAMA_FEED_FETCH_TIMEOUT_MS` (default 3000, range 100–120000) joins the feed budget knobs. Slow feed providers no longer silently lose their context block at a hardcoded 3s. ([cllama v0.7.0](https://github.com/mostlydev/cllama/releases/tag/v0.7.0))
- **Zero-credential quickstart** — new [`examples/ollama-quickstart/`](https://github.com/mostlydev/clawdapus/tree/master/examples/ollama-quickstart): a governed agent on a local Ollama sidecar with no API keys, no Discord, and an empty `.env`; the payoff is a governed completion in `claw audit` on turn one. `claw up` now seeds keyless providers (auth `none`) into providers.json when resolved models reference them.
- **Hermes quickstart** — new [Hermes guide](https://clawdapus.dev/guide/hermes) and [`examples/hermes-quickstart/`](https://github.com/mostlydev/clawdapus/tree/master/examples/hermes-quickstart) covering the four real-world Hermes gotchas (identity layering, env passthrough allowlist, tool-only finals, `gateway.log`).
- **Troubleshooting guide** — new [symptom-first guide](https://clawdapus.dev/guide/troubleshooting) mapping production failure modes to diagnoses and fixes, plus a `claw audit` event and intervention reference.
- **Contributor on-ramp** — `CONTRIBUTING.md`, structured issue templates, and project-board links; a weekly CI canary builds `hermes-base` against upstream HEAD so patch-anchor breakage surfaces before an urgent pin bump needs it.
- **Trading-desk example renamed to role-based agents** — `desk-manager`, `momentum-trader`, `value-trader`, `systems-monitor`, and friends replace person-style names; env vars and spike fixtures moved in lockstep.
- Fix: AGENTS.md and TESTING.md doc drift (x-claw.master wiring, write-plane handlers, driver counts).
- **Pins infra images** — cllama moves to [v0.7.0](https://github.com/mostlydev/cllama/releases/tag/v0.7.0). `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` republish at `v0.22.0`; `hermes-base` stays at `v2026.5.16-claw.2`.

## v0.21.2 {#v0-21-2}

*2026-06-02*

- **Managed tool budgets force a final answer instead of dropping output** — cllama now converts managed-tool budget exhaustion into one final no-tool model turn. The proxy returns synthetic `tool_budget_exhausted` results for the requested tools, removes tool schemas from the finalization request, logs a `managed_tool_budget_finalization` intervention, and only fails closed if the model still tries to call tools again. This lets tool-heavy discovery agents commit their best no-go/watchlist/proposal output instead of losing the entire cron response at `max_rounds`.
- **Pins infra images** — `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` move in lockstep to `v0.21.2`. cllama moves to [v0.6.9](https://github.com/mostlydev/cllama/releases/tag/v0.6.9). `hermes-base` stays at `v2026.5.16-claw.2`.

## v0.21.1 {#v0-21-1}

*2026-06-01*

- **Hermes managed pods suppress gateway lifecycle notices** — generated Hermes config now disables upstream gateway restart and shutdown notifications for managed messaging handles, including the active-task interruption notice sent during pod recreation. Operators can opt back into upstream lifecycle pings with explicit Hermes `CONFIGURE` overrides. Closes [#278](https://github.com/mostlydev/clawdapus/issues/278).
- **Hermes managed pods deliver unwrapped cron output** — generated Hermes config now defaults `cron.wrap_response` to `false`, so scheduled posts arrive without the personal-assistant header/footer and "stop reminder" hint that suited single-user reminders but read as noise on channel-delivered fleet posts. Operators can re-enable the wrapper with `CONFIGURE hermes config set --json cron.wrap_response true`. Closes [#282](https://github.com/mostlydev/clawdapus/issues/282).
- **Documentation holistic refresh** — reconciled the site, vision/landing narrative, and README against the shipped code: added a `docs/PROJECT_STATE.md` source-of-truth (ADR status table, capability→doc-location map, drift inventory) and a public "How It Fits Together" architecture page, rewrote the narrative to present tense, and retired stale phase/version claims and orphaned context. Closes [#280](https://github.com/mostlydev/clawdapus/issues/280).

## v0.21.0 {#v0-21-0}

*2026-05-26*

- **Hermes managed pods default to non-interactive gateway UX** — generated Hermes config now disables interactive command-approval prompts while preserving hardline command blocks, queues busy follow-up messages instead of interrupting in-flight work, suppresses busy acknowledgments, and pre-seeds first-touch onboarding flags so pod recreation does not repost setup and tip chatter. Operators can opt back into the personal-assistant UX with explicit Hermes `CONFIGURE` overrides. Closes [#276](https://github.com/mostlydev/clawdapus/issues/276).

## v0.20.0 {#v0-20-0}

*2026-05-25*

- **Channel retrieval tools read durable channel-memory, not just the raw buffer** — when a pod wires `x-claw.channel-memory`, the managed `search_channel_context` and `get_channel_messages` tools now fall through from claw-wall's bounded raw buffer into channel-memory. Searches match durable `source_messages` and sparse digest blocks (returning stable source handles), so a term an agent can see in `raw_window+digest` channel awareness stays retrievable even after the raw buffer has rolled forward, and `get_channel_messages` can resolve message IDs or source handles that have left the buffer. Responses carry `source` (`claw-wall` / `channel-memory` / `mixed`) and `source_counts` provenance so callers can tell retained, durable-source, and sparse-block hits apart. claw-wall remains the ACL gate — effective channels resolve from the request or the agent allowlist before any durable-memory query — and raw-buffer-only pods are unchanged.
- **Pins infra images** — `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` move in lockstep to `v0.20.0`. cllama stays at [v0.6.8](https://github.com/mostlydev/cllama/releases/tag/v0.6.8). `hermes-base` stays at `v2026.5.16-claw.2`.

## v0.19.1 {#v0-19-1}

*2026-05-23*

- **Fix: channel-memory LLM rollups tolerate OpenRouter JSON drift** — the async digest worker now preserves large numeric `source_messages` ids losslessly, extracts JSON objects from fenced or prose-wrapped model output, and uses a configurable 90-second provider timeout so slow structured rollups can finish without blocking raw-window serving. Deterministic digest output and provenance validation remain intact.
- **Pins infra images** — `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` move in lockstep to `v0.19.1`. cllama stays at [v0.6.8](https://github.com/mostlydev/cllama/releases/tag/v0.6.8). `hermes-base` stays at `v2026.5.16-claw.2`.

## v0.19.0 {#v0-19-0}

*2026-05-23*

- **Digest-backed channel awareness is live** — Discord-channel-consuming agents can now receive `channel-awareness` as `raw_window+digest`: a compact digest section with exact `source_channel` / `source_messages` provenance plus a bounded raw-recent tail. claw-wall fetches processed blocks from channel-memory, fails open to raw-only context when digest lookup is unavailable, and exposes digest status, coverage gaps, raw bytes, digest bytes, and deterministic-only state in provider-visible feed headers and `channel_context_op` telemetry. Closes [#267](https://github.com/mostlydev/clawdapus/issues/267).
- **channel-memory is a durable source-backed digest producer** — the new SQLite-backed adapter stores channel source messages by stable `(source_kind, channel_id, message_id, content_hash)` identity, preserves edit/delete/tombstone/forget semantics, records derived-block provenance, and can answer exact source-message lookups for retained messages. Deterministic processing keeps hard events faithful and works without provider credentials. Closes [#265](https://github.com/mostlydev/clawdapus/issues/265).
- **claw-wall pushes channel messages into channel-memory** — optional channel-memory wiring lets claw-wall push backfilled and newly-polled channel messages into the adapter without blocking raw-window serving. Ingest is idempotent, service-token protected, scoped by the existing channel allowlist, and includes a replay path for retained messages. Closes [#266](https://github.com/mostlydev/clawdapus/issues/266).
- **Async LLM digesting stays off the hot path** — channel-memory can optionally run a background worker that compresses verbose raw excerpts into sparse `topic_rollup` and `sequence_rollup` blocks. The worker requires structured JSON with full source-message provenance, caches by source ids plus content hashes, enforces per-channel and per-pod daily call and USD caps, and falls back to deterministic-only output when disabled, over budget, or failing. `/digest` remains LLM-free. Closes [#268](https://github.com/mostlydev/clawdapus/issues/268).
- **Stable source handles round-trip from awareness to retrieval** — channel-awareness and retrieval results now expose compact channel/message source handles so digest provenance can be resolved back to exact retained source messages instead of ambiguous timestamp-only references. Closes [#263](https://github.com/mostlydev/clawdapus/issues/263).
- **Pins infra images** — `claw-api`, `clawdash`, `claw-wall`, `claw-channel-memory`, and `claw-mcp-stdio` move in lockstep to `v0.19.0`. cllama moves to [v0.6.8](https://github.com/mostlydev/cllama/releases/tag/v0.6.8) for digest telemetry. `hermes-base` stays at `v2026.5.16-claw.2`.

## v0.18.0 {#v0-18-0}

*2026-05-19*

- **Hermes native tool presets are compiled explicitly** — Clawdapus now emits explicit Hermes `platform_toolsets` for every active Discord, Slack, and Telegram handle instead of relying on Hermes upstream fallback behavior to decide which native web/terminal/file tools a messaging agent receives. Runner-native tool availability is now a compiled, inspectable part of the generated Hermes config rather than an implicit upstream default. Closes [#156](https://github.com/mostlydev/clawdapus/issues/156).
- **Firecrawl credentials reach Hermes tool execution** — `FIRECRAWL_API_KEY` and `FIRECRAWL_API_URL` are now passed through to the generated Hermes `.env`, so configured Firecrawl access actually reaches the Hermes tool runtime instead of being dropped at the container boundary.
- **Hermes defaults to a sane local no-proxy list** — Hermes now defaults `NO_PROXY`/`no_proxy` to `localhost,127.0.0.1,cllama` so a Docker-injected host proxy (including a malformed unbracketed IPv6 entry) can no longer break local cllama traffic before the agent initializes its client. Explicit operator `NO_PROXY` overrides are preserved.
- **Fix: Hermes silent-final no-op turns stay silent through gateway delivery** — The Hermes agent loop already marked empty visible responses as completed no-op turns when `HERMES_ALLOW_SILENT_FINAL=1`, but the gateway empty-response formatter still converted those completed no-ops into visible "no response was generated" alerts. The gateway now preserves completed silent-final no-ops while still warning on failed or partial turns. Closes [#253](https://github.com/mostlydev/clawdapus/issues/253).
- **Fix: transient Hermes cron upstream failures no longer spam the user channel** — When a scheduled Hermes cron run failed with a transient provider/cllama upstream error, the failure text was posted into the user channel. Transient cron upstream failures are now logged and recorded as failed runs without user-facing delivery by default; set `HERMES_CRON_DELIVER_TRANSIENT_FAILURES=1` to restore the old delivery behavior. Closes [#255](https://github.com/mostlydev/clawdapus/issues/255).
- **Pins infra images** — `hermes-base` moves to `v2026.5.16-claw.2` (upstream Hermes v2026.5.16 plus the updated Clawdapus runtime patches, including the gateway silent-final fix). `claw-api`, `clawdash`, `claw-wall`, and `claw-mcp-stdio` move in lockstep to `v0.18.0`. cllama stays at `v0.6.7`.

## v0.17.4 {#v0-17-4}

*2026-05-19*

- **Hermes base refreshed to upstream v2026.5.16** — The pinned Clawdapus `hermes-base` image moves from upstream Hermes `v2026.4.23` to `v2026.5.16`. The Clawdapus runtime patch anchors were re-synced against upstream `toolsets.py` and agent-kwargs drift so every compatibility patch (intent trimming, non-blocking slash-command sync, reply-mention suppression, contracted identity, tool-only send behavior) still applies cleanly. The Hermes mount contract is unchanged: `HERMES_HOME`, workspace context, memory, session history, and read-only/writable skill surfaces all stay where they were. Closes [#248](https://github.com/mostlydev/clawdapus/issues/248).
- **Hermes silent-final behavior is default for managed messaging agents** — Hermes Discord and Slack agents now set `HERMES_ALLOW_SILENT_FINAL=1` by default so tool-delivered replies can intentionally end without an extra final message. This avoids noisy "empty after tool calls" nudges when `send_message` already delivered the visible response, while preserving an escape hatch via `HERMES_ALLOW_SILENT_FINAL=0`. Closes [#251](https://github.com/mostlydev/clawdapus/issues/251).
- **Fix: Hermes gateway state no longer breaks read-only-rootfs containers** — The Hermes gateway lock directory and XDG state defaulted under `HOME`, which is not writable when an agent container runs with a read-only root filesystem, so the gateway crashed on boot. Hermes now defaults `HERMES_GATEWAY_LOCK_DIR=/tmp/hermes-gateway-locks` and `XDG_STATE_HOME=/tmp/xdg-state` in both the container environment and the sourced Hermes `.env`, with operator overrides preserved. Closes [#249](https://github.com/mostlydev/clawdapus/issues/249).
- **Pins infra images** — `hermes-base` moves to `v2026.5.16-claw.1` (upstream Hermes v2026.5.16 plus the Clawdapus runtime patches). `claw-api`, `clawdash`, `claw-wall`, and `claw-mcp-stdio` move in lockstep to `v0.17.4`. cllama stays at `v0.6.7`.

## v0.17.3 {#v0-17-3}

*2026-05-18*

- **cllama feed injection budgets are configurable** — cllama previously capped every injected feed at a hard-coded 32 KB and the aggregate feed block at 64 KB, so a pod that raised its 24h `channel-awareness` window past those limits would still have the provider-visible context silently truncated or dropped, with earlier feeds (market/style context) crowding out live channel awareness in an all-or-nothing budget. Both caps are now tunable via `CLLAMA_FEED_MAX_RESPONSE_BYTES` and `CLLAMA_FEED_MAX_TOTAL_BYTES`, set through `x-claw.cllama-defaults.env` (or service-level `x-claw.cllama-env`). Defaults stay bounded at 32 KB / 64 KB and invalid values fall back to the defaults, so the knob cannot accidentally unbound prompt injection. When the aggregate cap does drop a feed, the model now sees an explicit `--- FEED: <name> skipped (...) ---` notice instead of the feed vanishing silently, and cllama emits a structured `feed_injection` telemetry event per feed (`included` / `empty` / `skipped_total_cap`) with source/content/block byte counts and effective caps. Context snapshots store the actual provider-visible blocks. Closes [#244](https://github.com/mostlydev/clawdapus/issues/244).
- **claw-wall retention uses one clock** — Discord forward polling, gap recovery, and retrieval now route retention trims through the same injected/request clock instead of mixing that clock with host wall time. This keeps retained channel history from being pruned incorrectly during backfill/retrieval and makes the gap-recovery regression tests deterministic. Closes [#246](https://github.com/mostlydev/clawdapus/issues/246).
- **Pins infra images** — cllama moves to `v0.6.7` (configurable feed budgets). `claw-wall`, `claw-api`, `clawdash`, and `claw-mcp-stdio` move in lockstep to `v0.17.3`. Hermes-base stays at `v2026.4.23-claw.2`.

## v0.17.2 {#v0-17-2}

*2026-05-13*

- **Channel feeds carry the whole conversation, not just the tail** — the default `max_chars` cap on both `channel-context` and `channel-awareness` feeds is raised from 8 KB to 32 KB so 24h on a modestly-active channel actually fits, and `channel-awareness` now honors the existing `x-claw.context.channel` tuning block (pod and service level). One knob raises both feeds together; busy production rooms can crank `max-chars` to 64-256 KB so the awareness surface covers a meaningful slice of the day rather than the last handful of messages. Closes [#242](https://github.com/mostlydev/clawdapus/issues/242).
- **Pins infra images at `v0.17.2`** — `claw-wall`, `claw-api`, `clawdash`, and `claw-mcp-stdio` move in lockstep to `v0.17.2`. cllama stays at `v0.6.6`. Hermes-base stays at `v2026.4.23-claw.2`.

## v0.17.1 {#v0-17-1}

*2026-05-13*

- **Managed tool calls resolve when models emit hashless aliases** — managed tool name resolution between the proxy schema and the system prompt is realigned end-to-end. cllama [v0.6.6](https://github.com/mostlydev/cllama/releases/tag/v0.6.6) now accepts unique sanitized aliases without the disambiguation hash (e.g. `claw-wall_search_channel_context`) in addition to the canonical dotted name and the full hashed presented name, with ambiguous aliases left unresolved and fallback use logged as `managed_tool_hashless_alias:<canonical>`. The `[channel-tool]` result header reinforces the provider-safe schema name on every mediated turn, and generated `CLAWDAPUS.md` now lists the callable provider-safe name first with the canonical dotted name retained as parenthetical metadata. Before this release, models running on Anthropic-format runners emitted the sanitized canonical without the hash because the prompt and the schema disagreed; cllama classified those calls as runner-native and the runner correctly rejected them as nonexistent. Closes [#240](https://github.com/mostlydev/clawdapus/issues/240).
- **Pins cllama [v0.6.6](https://github.com/mostlydev/cllama/releases/tag/v0.6.6) and infra images at `v0.17.1`** — `claw-wall`, `claw-api`, `clawdash`, and `claw-mcp-stdio` move in lockstep to `v0.17.1`. Hermes-base stays at `v2026.4.23-claw.2`.

## v0.17.0 {#v0-17-0}

*2026-05-13*

- **Restart-resilient Discord channel awareness** - `claw-wall` now paginates Discord history backward on startup to fill the configured retention window (default `24h`) before its first forward poll, and uses the same bounded walk to recover full-page poll gaps. The wall retains by time plus a 5000-message safety cap (raised from 500), generated sidecars expose `CLAW_WALL_RETENTION` and `CLAW_WALL_BACKFILL_MAX_PAGES`, and channel feed headers include `backfill_status=complete|partial|rate_limited|unavailable` so short windows are visible instead of silent. The auto-injected sidecar also honors a `CLAW_WALL_DISCORD_BASE_URL` env override so contributor spike tests can run against a fake Discord. Closes [#238](https://github.com/mostlydev/clawdapus/issues/238).

## v0.16.0 {#v0-16-0}

*2026-05-12*

- **Agent-authored skills now survive `claw up`** — every managed claw with a driver-reported skill directory gets a writable persistent mount at `.claw-skills/<claw-id>/skills/`, outside the regenerated `.claw-runtime` tree. Compile-time `SKILL` files, reference includes, and service manuals still mount read-only over that directory, so generated/operator-owned skills remain immutable while runner-created skills persist beside them. Under `x-claw.count > 1`, each ordinal gets its own `.claw-skills/<service>-<N>/skills/` so per-claw self-authored skills do not collide. Closes [#235](https://github.com/mostlydev/clawdapus/issues/235).

## v0.15.0 {#v0-15-0}

*2026-05-12*

- **Bounded 24h channel awareness, default-on** — every Discord-channel-consuming service now gets an auto-wired `channel-awareness` feed from `claw-wall`: an uncursored last-24h raw window bounded by internal defaults (`limit=60`, `max_chars=8192`). Cursorized `channel-context` deltas remain the steady-state feed for routine and cron turns; the new feed exists so a human reference like "wanna pick up CMCSA on Logan's read?" no longer hits the wall just because the consumer's cursor has advanced past that earlier message. Zero new pod YAML — phase 1 ships without a public config surface so the defaults can keep moving. Refs [#232](https://github.com/mostlydev/clawdapus/issues/232).
- **Channel retrieval tools, cllama-mediated** — channel-consuming agents are auto-subscribed to two managed tools projected through cllama: `search_channel_context(query, channels, since, author, limit)` and `get_channel_messages(channels, since, limit, max_chars)`. Calls are mediated by a generated per-agent channel allowlist, claw-wall service-token auth, and forwarded `X-Claw-ID` identity; defense-in-depth checks live on the claw-wall side as well. The compiler now owns a built-in claw-wall descriptor so consumers don't need to know wall paths or auth shape.
- **`context_kind` metadata on channel-context fetches** — provider-visible blocks and audit logs now distinguish `tail` (initial bootstrap), `delta_tail` (steady-state cursorized), and `bootstrap_tail` (post-restart no-cursor catchup from [v0.14.7](#v0-14-7)). Models can stop conflating a cursorized delta with the full 24h room, and `channel_context_op` telemetry lets operators see retrieval intent end-to-end.
- **Pins cllama [v0.6.5](https://github.com/mostlydev/cllama/releases/tag/v0.6.5) and infra images at `v0.15.0`** — `claw-wall`, `claw-api`, `clawdash`, and `claw-mcp-stdio` move in lockstep to `v0.15.0`. Hermes-base stays at `v2026.4.23-claw.2`.
- **Phase 2 deferred** — rolling 24h digest / channel-memory work stays on [#232](https://github.com/mostlydev/clawdapus/issues/232) so the raw-window primitive can settle in production before the salience layer goes on top.

## v0.14.9 {#v0-14-9}

*2026-05-11*

- **Hermes Slack handles get Discord-parity defaults** — Hermes-managed agents with a Slack handle now run in tool-only mode with `HERMES_TOOL_PROGRESS_MODE=off`, ship `SLACK_REQUIRE_MENTION=true` by default, and disable `text_to_speech` unless explicitly opted in via `x-claw.hermes.allow-tools`. Override knobs (`SLACK_ALLOW_BOTS`, `SLACK_ALLOW_ALL_USERS`, `SLACK_FREE_RESPONSE_CHANNELS`, `SLACK_REACTIONS`, `SLACK_REQUIRE_MENTION`) now pass through the Hermes `.env` allowlist so pod authors can tune quiet-channel behavior without forking the driver. Discord-specific reply-mention defaulting stays Discord-only. Closes [#229](https://github.com/mostlydev/clawdapus/issues/229).
- **`claw init` and `claw agent add` scaffold Slack socket mode correctly** — Slack scaffolds now include `SLACK_APP_TOKEN` alongside `SLACK_BOT_TOKEN` and `SLACK_BOT_ID` in both the generated pod `environment:` block and `.env.example`, matching the socket-mode requirement Hermes upstream enforces. The quickstart Slack note calls out the socket-mode token requirement.

## v0.14.8 {#v0-14-8}

*2026-05-09*

- **`claw up --fix` refreshes runtime-emitted descriptors** — when a tool allowlist points at a build-backed provider whose `.claw-describe.json` is emitted at runtime (Rails-style boot-time introspection), `claw up --fix -d` now rebuilds the provider, brings it up through the existing `compose.generated.yml`, snapshots the runtime descriptor into `.claw-discovered/`, and retries capability resolution before final apply. Strict `claw up -d` stays strict but its error message now points operators directly at `claw up --fix -d` instead of the manual `docker compose build → up → cp → up` incantation. First deploys without an existing `compose.generated.yml` still fail loudly. Closes [#224](https://github.com/mostlydev/clawdapus/issues/224).
- **`claw compose build` no longer blocks on stale generated compose** — building a single service image only needs the existing `services.<name>.build` block, so `claw compose build <svc>` now downgrades the staleness guard to a warning that reminds you to run `claw up` afterward to apply pod-level changes. Other `claw compose` subcommands (`ps`, `logs`, `up`, etc.) keep the strict guard. The carve-out applies to the literal `build` subcommand only — `claw compose --progress=plain build foo` still trips the strict guard. Refs [#222](https://github.com/mostlydev/clawdapus/issues/222).

## v0.14.7 {#v0-14-7}

*2026-05-09*

- **Channel context bootstraps on consumer restart** — cllama now stores an optional consumer session epoch alongside per-agent `channel-context` cursors and suppresses `after=` for the first successful fetch after a runner restart. Hermes-base generates `CLLAMA_CONSUMER_SESSION_EPOCH` at container boot and attaches `X-Claw-Consumer-Session-Epoch` only on in-pod cllama OpenAI-compatible requests; cllama keeps that header internal and does not forward it to upstream providers. This release pins cllama [v0.6.4](https://github.com/mostlydev/cllama/releases/tag/v0.6.4) and `ghcr.io/mostlydev/hermes-base:v2026.4.23-claw.2`. Closes [#220](https://github.com/mostlydev/clawdapus/issues/220).

## v0.14.6 {#v0-14-6}

*2026-04-30*

- **Self-history no longer needs an agent-ID placeholder** — `CLAWDAPUS.md` now points cllama-enabled agents at `GET http://cllama:8080/history`, relying on cllama v0.6.3 to infer identity from the pre-wired metadata bearer. The previous `<your-agent-id>` placeholder is gone, and `CLAW_AGENT_ID` is no longer projected for self-history; `CLAW_SELF_HISTORY_URL` and `CLAW_SELF_HISTORY_TOKEN` remain for shell-capable runners. The cross-agent `GET /history/{agentID}` route on cllama is unchanged for memory-replay/admin reads. Closes [#218](https://github.com/mostlydev/clawdapus/issues/218).

## v0.14.5 {#v0-14-5}

*2026-04-30*

- **Self-history introspection in `CLAWDAPUS.md`** — every cllama-enabled agent now sees a `## Self-history introspection` section pointing at `GET http://cllama:8080/history/<your-agent-id>` with auth described as pre-wired by Clawdapus. Agents can read their own retained turns without operator-side hand-holding. Closes #213.
- **New compile-time env vars for cllama-enabled services** — `CLAW_SELF_HISTORY_URL`, `CLAW_SELF_HISTORY_TOKEN`, and `CLAW_AGENT_ID` are now projected per cllama-enabled service (per-ordinal for `count > 1`), available to shell-capable runners. Distinct from the memory-replay `CLAW_HISTORY_URL`/`CLAW_HISTORY_TOKEN` env vars (which target peer-service histories) so a service that is both an agent and a memory consumer never has one env name overloaded with two roles.
- **LLM Proxy section trimmed** — generated `CLAWDAPUS.md` now states the LLM Proxy as a one-line governance directive rather than exposing endpoint, mode, and chain details that the model never acts on. The harness handles wire routing.

## v0.14.4 {#v0-14-4}

*2026-04-29*

- **Hermes silent-final opt-in** — Hermes services can opt into silent-final handling with `x-claw.hermes.allow-silent: true` ([#212](https://github.com/mostlydev/clawdapus/issues/212)). When enabled, a reasoning-model response containing only `<think>` blocks completes as a no-op instead of retrying and posting a Discord warning. Behavior is opt-in and Hermes-only; cllama remains a passthrough.
- **Hermes-base upstream bump v2026.3.17 → v2026.4.23** — rebased the compatibility patch ledger against current upstream Hermes. Dropped four patches that upstream merged equivalents for (members intent, on_ready/slash-command sync, both reply-mention `channel.send` patches), rewrote two against new code shapes (`tool_choice=required` against the new transport-based `_build_api_kwargs`, suppress-duplicate-final around the new `(empty)` sentinel handler), and replaced the per-`channel.send` reply-mention patches with a driver-level `DISCORD_ALLOW_MENTION_REPLIED_USER=false` default that leverages upstream's new env knob. Patch count: 13 → 11. Image bumped to `ghcr.io/mostlydev/hermes-base:v2026.4.23-claw.1`.

## v0.14.3 {#v0-14-3}

*2026-04-29*

- **Vercel AI Gateway as a cllama provider** — `vercel` is now a first-class entry in cllama's provider registry ([#210](https://github.com/mostlydev/clawdapus/issues/210)). Set `AI_GATEWAY_API_KEY` in `x-claw.cllama-env` (with optional `_1`/`_2` backup keys and `AI_GATEWAY_BASE_URL` override) and reference models as `vercel/<provider>/<model>`, e.g. `vercel/anthropic/claude-sonnet-4.6`. The OpenAI-compatible `/v1/chat/completions` path forwards `<provider>/<model>` verbatim — exactly what Vercel expects. Phase 1 covers OpenAI-format only; the Anthropic-compatible `/v1/messages` path via Vercel is a separate follow-up. cllama bumped to [v0.6.2](https://github.com/mostlydev/cllama/releases/tag/v0.6.2).

## v0.14.2 {#v0-14-2}

*2026-04-29*

- Fix: `picoclaw` driver now writes `gateway.host=localhost` and `gateway.port=18790` into the generated `config.json` ([#137](https://github.com/mostlydev/clawdapus/issues/137)). Upstream picoclaw `preCheckConfig` rejects `Gateway.Port <= 0`, and the binary's `DefaultConfig()` only fills defaults when the entire config file is missing or empty — a partially-populated file with no `gateway` block let the field fall to the Go zero value and crashed the gateway with `invalid gateway port: 0`. Operator overrides via `CONFIGURE picoclaw config set gateway.port <n>` still win because CONFIGURE is applied last. The rollcall fixture's `Dockerfile.picoclaw-base` now pins the upstream clone to `--branch v0.2.7` so the spike test stops drifting on upstream HEAD.

## v0.14.1 {#v0-14-1}

*2026-04-29*

- Fix: Hermes Discord agents now hide the upstream `text_to_speech` tool from the model-visible toolset by default ([#208](https://github.com/mostlydev/clawdapus/issues/208)). The Hermes base patch honors `CLAWDAPUS_DISABLED_TOOLS`, and the Hermes driver emits `CLAWDAPUS_DISABLED_TOOLS=text_to_speech` for any service with a Discord handle unless the pod opts back in with `x-claw.hermes.allow-tools: [text_to_speech]`. Telegram-only Hermes agents are unchanged. Hermes base advances to `ghcr.io/mostlydev/hermes-base:v2026.3.17-claw.4`. The previous behavior let the model pick `text_to_speech` for short Discord replies and upload an audio attachment instead of text.
- Fix: `claw history export` and the cllama session-history reader now stream JSONL through `bufio.Reader` instead of `bufio.Scanner` ([#207](https://github.com/mostlydev/clawdapus/issues/207)). Live history files with multi-MB `request_effective` payloads (observed at >1GB on tiverton-house's `tiverton` and `weston` agents) no longer trip the default 64KB token limit with `bufio.Scanner: token too long`. cllama bumped to [v0.6.1](https://github.com/mostlydev/cllama/releases/tag/v0.6.1).

## v0.14.0 {#v0-14-0}

*2026-04-29*

- **Cursored append-only Discord context** — live channel context now arrives as a delta-since-watermark instead of re-pasting the recent tail on every turn ([#204](https://github.com/mostlydev/clawdapus/issues/204)). `claw-wall` accepts `after=channel_id:message_id` cursors on `/channel-context?mode=tail`, returns the newest cursor in the coverage header, and keeps the existing 24h bootstrap tail for cold starts. cllama stores per-agent channel cursors under `$CLAW_CONTEXT_LEDGER_DIR` (defaults to `$CLAW_SESSION_HISTORY_DIR/context-ledger`) and commits them only after a successful 2xx record path — streaming truncation, 5xx, and 4xx leave the cursor untouched so failed turns replay the same delta cleanly.
- **Layered prompt assembly** — feeds, memory recall, and the current time line no longer mutate the first system message. OpenAI-compatible requests get a later `system` message inserted immediately before the invoking user; Anthropic requests get a trailing `user` content block. The stable system contract and the existing first non-system message stay byte-stable across turns, restoring prompt-cache identity on cache-supported providers (Anthropic, OpenAI, Moonshot/Kimi, DeepSeek, Gemini) and preserving OpenRouter sticky routing.
- **Stable feed headers** — `--- BEGIN FEED: name (from src, refreshed TS) ---` no longer carries the refresh timestamp in model-visible text. Unchanged feed content + TTL refresh now produces byte-identical bytes. The `STALE` tag still appears when relevant.
- **Coverage on cap pressure** — when claw-wall caps a delta response, cllama appends a `coverage_partial=true omitted_after_cursor=N newest_returned=...` annotation so partial coverage stays visible instead of silently swallowing a gap. The cursor still advances to the newest returned message.
- **Prompt and cache telemetry** — each request log now includes `static_system_hash`, `first_system_hash`, `first_non_system_hash`, `dynamic_context_hash`, and `tools_hash`. Provider cache counters (`cached_tokens`, `cache_write_tokens`) flow through from upstream usage when present so cache reads/writes are auditable instead of inferred.
- **cllama** bumped to v0.6.0 ([release notes](https://github.com/mostlydev/cllama/releases/tag/v0.6.0)). `feeds.InjectOpenAI` / `feeds.InjectAnthropic` remain in the codebase as legacy helpers but are no longer called from the request hot path; `feeds.AppendLateContext` / `feeds.AppendAnthropicLateContext` are the new append paths.
- Split-out follow-ups filed: dispatchWithRetry fallback policy on transport timeout / 5xx ([#205](https://github.com/mostlydev/clawdapus/issues/205)), tool manifest bloat ([#206](https://github.com/mostlydev/clawdapus/issues/206)), session-history `bufio.Scanner: token too long` ([#207](https://github.com/mostlydev/clawdapus/issues/207)).

## v0.13.7 {#v0-13-7}

*2026-04-29*

- Fix: `claw-wall` channel context now defaults to a non-consuming recent tail (`mode=tail`) instead of draining the oldest unread backlog for Discord invocation context ([#201](https://github.com/mostlydev/clawdapus/issues/201)). Generated feeds use a 24h window with dual caps (`limit=40`, `max_chars=8192`) and emit a stable one-line coverage header so silent gaps stay visible. Legacy cursor paging is still available as `mode=delta`. Pods can tune the tail with `x-claw.context.channel: { since, limit, max-chars, buffer }`; `buffer` flows into the auto-injected wall sidecar's `CLAW_WALL_LIMIT` (default bumped 50 → 500), and Discord poll fetch is clamped to the API maximum of 100. The previous behaviour silently served older backlog to mentioned agents, so the prompt could include a `channel-context` block while still missing the messages that triggered the mention.

## v0.13.6 {#v0-13-6}

*2026-04-29*

- Fix: driver materialization now resolves Compose-style `${VAR}` env references against the same context Compose itself uses — pod `.env` values plus process env overrides — instead of `os.Getenv` only ([#197](https://github.com/mostlydev/clawdapus/issues/197)). The previous behavior silently collapsed compound references like `${OPERATOR_DISCORD_ID},${WESTON_DISCORD_ID}` to `,` in generated runner config (e.g. Hermes `/root/.hermes/.env`) when operators relied on the pod `.env` file rather than sourcing it into the shell before `claw up`. Hermes, Nanobot, NullClaw, MicroClaw, and PicoClaw paths that bake handle tokens, allowlists, and direct-provider API keys are all covered. Unresolvable references now fail fast with the missing variable name instead of writing blanks.

## v0.13.5 {#v0-13-5}

*2026-04-28*

- Fix: Hermes handle validation now accepts Compose-style `${VAR}` env references for `DISCORD_BOT_TOKEN`, `TELEGRAM_BOT_TOKEN`, and `SLACK_BOT_TOKEN`/`SLACK_APP_TOKEN` ([#194](https://github.com/mostlydev/clawdapus/issues/194)). Preflight previously resolved the reference against the `claw` process env and rejected pods that supplied secrets via the pod `.env` file unless operators sourced it manually before `claw up`. The check now confirms the key is declared with a non-blank value and leaves resolution to Docker Compose. Missing keys and blank values are still rejected.

## v0.13.4 {#v0-13-4}

*2026-04-28*

- Fix: managed tool mediation now skips repeated identical managed tool calls within a single turn and feeds the model a structured `duplicate_tool_call` result instead of re-executing the sidecar ([#191](https://github.com/mostlydev/clawdapus/issues/191)). Session history records duplicate metadata in `tool_trace`, cllama logs a duplicate intervention with the tool name, and the stdio MCP wrapper now distinguishes late responses after cancellation or timeout from truly unknown JSON-RPC IDs.
- **Pinned cllama bumped to [v0.5.1](https://github.com/mostlydev/cllama/releases/tag/v0.5.1)** — picks up the duplicate managed tool call skip path above. Without this bump, a `claw` binary at v0.13.3 would still pull `cllama:v0.5.0` and miss the fix.

## v0.13.3 {#v0-13-3}

*2026-04-28*

- Fix: Hermes Discord agents in `HERMES_TOOL_ONLY_MODE=1` no longer silently drop plain final answers after native tool use ([#190](https://github.com/mostlydev/clawdapus/issues/190)). The Hermes runtime patch now applies `tool_choice=required` per user turn, treats `send_message` as the preferred visible delivery path, suppresses duplicate final text only after a successful `send_message`, and otherwise lets final text fall back to the triggering channel. The Hermes driver also defaults `HERMES_TOOL_PROGRESS_MODE=off` for Discord handles while preserving explicit operator overrides.
- Release: Hermes base image advances to `ghcr.io/mostlydev/hermes-base:v2026.3.17-claw.3`.

## v0.13.2 {#v0-13-2}

*2026-04-28*

- Fix: Hermes agents now replace the upstream `You are Hermes Agent` default identity with a Clawdapus-managed identity while retaining Hermes memory, session search, and skill guidance ([#187](https://github.com/mostlydev/clawdapus/issues/187)). The Hermes base patch honors `HERMES_DEFAULT_AGENT_IDENTITY`, the driver emits the managed value, and stale stored session prompts are refreshed when the identity policy changes.
- Fix: Hermes base image now pins to `ghcr.io/mostlydev/hermes-base:v2026.3.17-claw.2`, applies the Clawdapus runtime patches from `dockerfiles/hermes-base/`, and foregrounds the gateway with `hermes gateway run` instead of the systemd-backed `gateway start` path ([#186](https://github.com/mostlydev/clawdapus/issues/186)). Release verification now includes a spike that builds the image and imports `tools.terminal_tool` inside the container, covering the missing `minisweagent_path` failure from the downstream rollout.

## v0.13.1 {#v0-13-1}

*2026-04-28*

- Fix: stdio MCP sidecars no longer inherit pod-level agent or `handles-defaults` blocks ([#185](https://github.com/mostlydev/clawdapus/pull/185), closes [#184](https://github.com/mostlydev/clawdapus/issues/184)). A pod that mixes Discord-bound agents with an `x-claw.mcp-stdio` sidecar parses cleanly without forcing the sidecar to opt out of every default the agents share.

## v0.13.0 {#v0-13-0}

*2026-04-28*

- **MCP stdio self-discovery** ([#182](https://github.com/mostlydev/clawdapus/issues/182)) — `claw discover [service...]` now starts stdio MCP wrapper sidecars ephemerally, performs MCP `initialize` + `tools/list`, and writes deterministic `.claw-discovered/<service>.claw-describe.json` snapshots. `claw up` consumes those snapshots before falling back to image/build descriptors, warns when a snapshot no longer matches the declared stdio command or wrapper image, and offers `--discover-tools` as an explicit convenience for missing or stale snapshots. `x-claw.describe-file` remains supported as an override, but stdio MCP packages no longer require hand-authored descriptor glue for the happy path. Stdio sidecars without any descriptor source now hard-error with a hint pointing at `claw discover`.

## v0.12.0 {#v0-12-0}

*2026-04-28*

- **Stdio MCP wrapper for managed tools** ([#179](https://github.com/mostlydev/clawdapus/issues/179)) — adds the shared `ghcr.io/mostlydev/claw-mcp-stdio` image and `x-claw.mcp-stdio` sidecar block so npm-style stdio MCP servers (perplexity-mcp, filesystem, sqlite, anything stdio JSON-RPC) can be exposed as pod-internal Streamable HTTP `/mcp` endpoints without bespoke per-pod glue. The wrapper handles MCP `initialize` caching, `MCP-Session-Id` minting, JSON-RPC id multiplexing, child restart with backoff, and optional bearer auth; stdio creds (e.g. `PERPLEXITY_API_KEY`) stay in the wrapper container env, never reach agent containers. New `x-claw.describe-file` lets operators supply a deterministic v2 descriptor snapshot from the pod directory. `claw up` still compiles subscribing agents to `tools.json` with `execution.transport = "mcp"`, so cllama's v0.5.0 mediation, audit, session history, budgets, and credential-starvation boundaries remain unchanged.

## v0.11.0 {#v0-11-0}

*2026-04-27*

- **MCP sidecar services as managed tools** ([#177](https://github.com/mostlydev/clawdapus/issues/177)) — `claw.describe` v2 now accepts a top-level `mcp` block (`transport: streamable_http`, `path: /mcp`); when present, individual `tools[]` entries omit `http` and `claw up` compiles them into per-agent `tools.json` with `transport: "mcp"` execution metadata, including the un-namespaced `tool_name` for `tools/call` routing. cllama gains a Streamable HTTP MCP client that runs the `initialize` + `notifications/initialized` handshake, caches sessions per target, parses both JSON and `text/event-stream` JSON-RPC responses, and retries once on session expiry. Tool names stay namespaced (`<service>.<tool>`); audit, session-history, policy budgets, and credential-starvation boundaries are unchanged. Existing HTTP managed-tool descriptors continue to work without modification. `claw discover` (live `tools/list` snapshot into the build context) and baked `.claw-tools.json` artifact support remain follow-up work.
- **cllama bumps to [v0.5.0](https://github.com/mostlydev/cllama/releases/tag/v0.5.0)** — pulls in the new MCP transport and dispatch switch in the proxy. Pinned runtime infra tags advance accordingly.

## v0.10.0 {#v0-10-0}

*2026-04-26*

- **Runner base refresh is part of `claw pull`** ([#128](https://github.com/mostlydev/clawdapus/issues/128)) — built-in local runner aliases (`openclaw:latest`, `nanobot:latest`, `nanoclaw-orchestrator:latest`, `microclaw:latest`, `nullclaw:latest`, `picoclaw:latest`) now refresh through `claw pull` with `docker build --pull --no-cache` against the inline `BaseImage()` recipe, instead of being silently materialized by `claw build` on first use. The four-verb operator surface stays intact. `claw pull --no-runners` preserves the fast pinned-infra-only path. Refresh is transactional: builds into a temporary tag and only retags `<alias>:latest` after build, inspect, and version probe succeed, so a failed refresh leaves the previously usable alias intact.
- **`claw build` stamps runner provenance** — `Dockerfile.generated` now rewrites `FROM <alias>:latest` to `FROM <alias>:v<version>` and injects three labels (`claw.runner.built-against`, `claw.runner.image-id`, `claw.runner.recipe-sha`). `claw inspect` surfaces them. The image ID is the strong drift fingerprint and survives upstream version-string instability.
- **`claw up` soft drift hint** — when a service image was built against an older local runner alias than the one currently tagged, `claw up` prints an informational hint pointing at `claw build`. It does not auto-rebuild and does not probe upstream sources; staleness against upstream is always an explicit `claw pull` action.
- **New driver interfaces** — `RunnerBaseProvider` (with `RunnerAlias()`) and the optional `RunnerVersionProber` (with `RunnerVersionProbe() []string`) live alongside `BaseImageProvider`. Drivers without a verified probe fall back to a `built-YYYYMMDD-<imageid12>` tag whose image-ID suffix prevents same-day collisions across multiple refreshes.
- **Pinned infra images republished at v0.10.0** — `clawdash`, `claw-api`, and `claw-wall` images move in lockstep with each release tag; no behavioural change in those images this round. Pinned cllama unchanged at [v0.4.1](https://github.com/mostlydev/cllama/releases/tag/v0.4.1).

## v0.9.1 {#v0-9-1}

*2026-04-26*

- **Mixed tool-order retries now stay inside the model loop** ([#165](https://github.com/mostlydev/clawdapus/issues/165)) — the managed-prefix path still serializes internally, but native-first or interleaved mixed batches no longer bounce out as a `502` that the runner can surface into Discord. `cllama` now preserves the original mixed assistant/tool-use batch in hidden continuity, feeds the model synthetic rejected-tool results that explain the ordering constraint, and lets it replan on an internal follow-up turn. OpenAI-compatible and Anthropic paths both have regression coverage. A new `mixed_tool_order_internal_retry` intervention log distinguishes this path from `managed_prefix_native_suffix_serialized`. Originally surfaced from a downstream trading-desk pod where the `502` was leaking into Discord.
- **Pinned cllama bumped to [v0.4.1](https://github.com/mostlydev/cllama/releases/tag/v0.4.1)** — picks up the mixed tool-order retry path above.
- **Pinned infra images republished at v0.9.1** — `clawdash`, `claw-api`, and `claw-wall` images move in lockstep with each release tag; no behavioural change in those images this round.

## v0.9.0 {#v0-9-0}

*2026-04-22*

- **Agent context visibility in clawdash** ([#172](https://github.com/mostlydev/clawdapus/issues/172)) — the operational dashboard now surfaces two things that used to require log-diving or guessing: each agent's compiled *contract* (AGENTS.md, CLAWDAPUS.md, feed subscriptions, managed tools, memory wiring, metadata) as rendered at `claw up` time, and a *live context view* showing what was actually assembled and sent to the provider on the most recent turn (system message, tools array, injected feeds, memory recall, time block, interventions). Reached via a new `/agents` index and per-agent `/agents/<id>` detail page. The live snapshot is captured inside the cllama proxy as a side effect of normal request handling, so what you see is the exact payload the model saw — no reconstruction. Credentials and token fields are redacted at capture. Bearer scope: read-only, enforced through `claw-api` principals; no new auth surface exposed to agents.
- **`claw up` now prints the dashboard URL** — when a pod defines a `clawdash` surface, `claw up` emits `[claw] dashboard:  http://localhost:<port>` on success so operators know where to look without re-checking compose output.
- **Pinned cllama bumped to [v0.4.0](https://github.com/mostlydev/cllama/releases/tag/v0.4.0)** — adds the per-agent context snapshot store and two new internal endpoints (`GET /internal/context`, `GET /internal/context/<id>/snapshot`) behind the existing UI bearer. These power the live view above.
- **Pinned infra images bumped to v0.9.0** — `clawdash`, `claw-api`, and `claw-wall` images move in lockstep with the release. The clawdash image carries the new `/agents` routes; `claw-api` carries the snapshot proxy passthrough; `claw-wall` is republished unchanged at v0.9.0 for lockstep.

## v0.8.15 {#v0-8-15}

*2026-04-17*

- **Discord mention matching now requires explicit native mentions** ([#170](https://github.com/mostlydev/clawdapus/issues/170)) — OpenClaw config generation for Discord handles no longer emits the plain-name text regex (`\b@?<username>\b`). Agents on Discord channels now only trigger on native `<@...>` mentions, preventing false activations when a bot's name appears in casual conversation. Non-Discord platforms (Telegram, Slack) still use text-based mention patterns. Mixed-platform services keep text patterns contributed by their non-Discord handles.

## v0.8.14 {#v0-8-14}

*2026-04-16*

- **Managed-first mixed tool batches now serialize instead of hard-failing** ([#165](https://github.com/mostlydev/clawdapus/issues/165)) — when a mediated model response contains a managed tool prefix followed by runner-native tool calls, `cllama` no longer aborts the turn with `mixed managed and runner-native tool calls are not supported in one model response`. The proxy now occludes the runner-native suffix, executes the managed prefix internally, feeds those results back upstream, and waits for the model to re-issue any runner-native step cleanly in a later response. Native-first or interleaved mixed batches still fail closed, but the returned proxy error now explicitly tells the agent to emit managed service tools first and runner-native tools in a later response. OpenAI-compatible and Anthropic paths both have regression coverage. A new `managed_prefix_native_suffix_serialized` intervention log marks the path so operators can see when the proxy reordered a turn rather than failing it.
- **Fix: `CONFIGURE openclaw config set ... --json` no longer corrupts numeric/typed config** ([#167](https://github.com/mostlydev/clawdapus/issues/167)) — the Clawfile `CONFIGURE` parser previously concatenated openclaw-CLI flags such as `--json` into the value, so `CONFIGURE openclaw config set agents.defaults.contextTokens 20000 --json` was stored as the string `"20000 --json"` and the gateway crash-looped on `expected number, received string`. The flag-first form (`set --json <path> <value>`) had the mirror bug, storing `--json` as a literal top-level config key. `ParseConfigSetCommand` now strips `openclaw config set` flags before assembling the path/value pair, and a regression test pins the typed payload.
- **Pinned cllama bumped to [v0.3.6](https://github.com/mostlydev/cllama/releases/tag/v0.3.6)** — picks up the managed-prefix mixed tool serialization above.

## v0.8.13 {#v0-8-13}

*2026-04-15*

- **Hotfix: portable memory ownership is actually repaired across UID boundaries** ([#163](https://github.com/mostlydev/clawdapus/issues/163)) — v0.8.12 introduced an in-process `chmod` pass that hard-failed with `operation not permitted` whenever the host user running `claw up` did not own every file under `.claw-memory/<service>/memory/`, which is the common case on upgrade deploys where the previous generation's runtime wrote memory files under a container UID. v0.8.13 replaces the weak in-process normalization with a real repair path. `claw up` now preflight-scans each service's portable memory tree for mode or ownership drift and, when drift is found, reclaims the tree via a `busybox:1.36.1` helper container that runs as root, normalizes directories to `0o777`, files to `0o666`, and `chown`s everything back to the host UID/GID before `PreparePortableMemory` runs. The idempotent skip remains as a pure fast path — when the tree is already at target, no helper container is launched at all. Originally observed as a hard regression on a downstream trading-desk deployment immediately after the v0.8.12 upgrade.
- **Driver runtime users are now pinned where the contract is ours** — the `MaterializeResult` type has a new `User` field and `claw up` projects it into `compose.generated.yml` as `user:` when the pod YAML does not declare one explicitly. Hermes, Nanobot, and Nanoclaw now pin `0:0` (root); MicroClaw pins the `microclaw` user; PicoClaw pins the `picoclaw` user. This gives deterministic ownership on the runtime-written side of the memory plane so that, going forward, redeploys on these drivers never drift into cross-UID states in the first place. OpenClaw and NullClaw are intentionally not pinned — they still accept variable upstream users — and the portable memory repair helper above covers the cross-UID case for those. Explicit `user:` in `claw-pod.yml` continues to win over the driver default.

## v0.8.12 {#v0-8-12}

*2026-04-15*

- **Fix: OpenClaw scheduled jobs are materialized under the canonical cron store again** ([#159](https://github.com/mostlydev/clawdapus/issues/159)) — the OpenClaw driver now mounts a writable `~/.openclaw/cron/` directory and writes `jobs.json` there instead of under the config directory. Current OpenClaw builds resolve cron definitions from `~/.openclaw/cron/jobs.json`, so the previous layout left `openclaw cron list` empty and `openclaw cron run <id>` failed against jobs Clawdapus thought it had compiled. `claw up` now emits the native store where OpenClaw actually reads it, preserves the dedicated cron directory mount, and keeps pod-origin wakes targeting the runner-native `openclaw cron run <id>` contract.
- **Fix: OpenClaw scheduler wakes no longer burn failures during startup lag** ([#160](https://github.com/mostlydev/clawdapus/issues/160)) — `claw-api` now treats OpenClaw wakes as adapter-aware operations instead of generic 30 second execs. The scheduler defers `openclaw-exec` wakes while Docker health is still `starting` or `unhealthy`, so boot lag stops being recorded as a failed fire, and OpenClaw wakes now get a longer exec budget before being marked as timed out. This reduces false degradation on desks where the runner is still coming up even though the schedule is otherwise valid.
- **Configurable OpenClaw job timeouts** ([#140](https://github.com/mostlydev/clawdapus/issues/140), [#141](https://github.com/mostlydev/clawdapus/issues/141)) — the OpenClaw driver now threads `agents.defaults.timeoutSeconds` through the compiled config so operators can raise the per-invocation budget above the prior hard-coded 300 second default. Invalid values (non-positive, non-integer) are rejected at `claw up` time rather than silently ignored. Covers long-running scheduled tasks whose real runtime exceeds the legacy fixed budget.
- **Fix: portable memory directory permissions are normalized on every `claw up`** — `PreparePortableMemory` now reapplies `0777` to directories and `0666` to files under the portable memory tree regardless of prior state, via a dedicated `normalizePortableMemoryPermissions` pass. Fixes the class of startup failures where a memory plane authored by one container user was unreadable or unwritable by a subsequent redeploy running as a different UID.

## v0.8.11 {#v0-8-11}

*2026-04-14*

- **Fix: `claw up -d` on a live pod can corrupt `.claw-runtime` and leave bind mounts as directories** ([#153](https://github.com/mostlydev/clawdapus/issues/153)) — the previous pipeline did `os.RemoveAll(.claw-runtime)` before `docker compose up -d` recreated the affected containers. That left a window where live containers were still bound to host paths that no longer existed, so when Docker recreated them it auto-created the missing bind-mount sources (`AGENTS.effective.md`, `CLAWDAPUS.md`, per-service config dirs) as *directories* on the host. The next `claw up -d` then crashed in materialization with `chmod config dir: operation not permitted` or `open AGENTS.generated.md: permission denied`, and the only recovery was `claw down`, move `.claw-runtime` aside, and redeploy. `runComposeUp` now rotates the runtime tree instead of destroying it: it renames the existing `.claw-runtime` to a generation-suffixed sibling, stages a fresh one for the new generation, and only removes the previous tree after compose apply succeeds. If apply fails, the old tree is restored in place so the live pod is unaffected and operators have a rollback target. Originally observed on a downstream trading-desk deployment. A new live spike (`TestSpikeComposeUpRuntimeRotation`) proves an in-place redeploy no longer leaves any bind-mount sources as directories.
- **Pinned cllama bumped to [v0.3.5](https://github.com/mostlydev/cllama/releases/tag/v0.3.5)** — the proxy now supports native tool handoff after managed rounds: once a managed tool mediation round completes, the runner's next turn can immediately drive a runner-native tool call without the proxy re-injecting managed tools into the outbound request. Builds on the v0.3.4 additive mediation contract.

## v0.8.10 {#v0-8-10}

*2026-04-13*

- Release note correction: the OpenClaw non-root canonical-home fix shipped in v0.8.9 requires two tmpfs mounts, not one. `/root` must be tmpfs-backed so non-root runtime users can traverse into the canonical home, and `/root/.openclaw` must also be tmpfs-backed so Docker does not leave the state root behind as `0755 root:root` when it creates the nested config bind mount. Without the second tmpfs, the first state write still fails with `EACCES: permission denied, mkdir '/root/.openclaw/agents'`. The runtime contract and code remain the same; this release makes the published changelog match the actual fix that is already on `master`.

## v0.8.9 {#v0-8-9}

*2026-04-13*

- **Fix: OpenClaw pods crash-loop on startup when the runtime container `USER` is not root** ([#149](https://github.com/mostlydev/clawdapus/pull/149) regression, fixed in this release) — v0.8.8's canonical-home rewrite mounted the writable tmpfs at `/root/.openclaw`, leaving `/root` itself at the image layer's baked-in `drwx------ root:root`. Any OpenClaw image whose runtime user is not root — including the upstream `ghcr.io/openclaw/openclaw` image and the documented "`RUN apt install ... && USER node`" pattern that lets agents add packages safely — could not even traverse `/root` to reach the writable subtree, so the gateway died on every restart with `Error: EACCES: permission denied, mkdir '/root/.openclaw/config'` and the pod cycled forever. The fix is two coordinated tmpfs mounts: `/root` itself at mode `1777` so non-root users can traverse the parent, and `~/.openclaw` (`/root/.openclaw`) at mode `1777` so the canonical state root stays writable after Docker creates the nested `/root/.openclaw/config` bind mount (without the second tmpfs, Docker leaves `/root/.openclaw` as `0755 root:root` and non-root users still fail on the first state write like `mkdir ~/.openclaw/agents`). The canonical `~/.openclaw` layout and `OPENCLAW_CONFIG_PATH`/`OPENCLAW_STATE_DIR` contract are unchanged, and any container `USER` (root or not) now both traverses in and writes state. The live regression spike `TestSpikeOpenClawNonRootHomeReachable` now proves both the config read path and the first state write before the gateway starts. Originally observed on a downstream trading-desk deployment within minutes of the v0.8.8 upgrade.

## v0.8.8 {#v0-8-8}

*2026-04-13*

- **Managed tool mediation is now additive** ([#151](https://github.com/mostlydev/clawdapus/issues/151), [#152](https://github.com/mostlydev/clawdapus/pull/152), [cllama#7](https://github.com/mostlydev/cllama/pull/7)) — when an upstream runner already declares its own tools, cllama no longer overwrites them on the way out to the model. Compiled managed tools are appended to the runner's outbound `tools[]` (OpenAI format) or Anthropic `tools` array, so OpenClaw and other drivers keep their native tool surface even when managed mediation is active. Runner-native tool calls in the model's response pass straight back to the runner unchanged, managed tool calls are still executed inside cllama as before, and a response that mixes both fail-closes with a precise error rather than silently dropping or replacing tools. ADR-020 is updated to reflect the additive contract, and a new live spike (`TestSpikeOpenClawAdditiveToolsLive`) proves an OpenClaw agent can hit a native tool followed by a managed tool in the same session. Pinned cllama image bumped to [v0.3.4](https://github.com/mostlydev/cllama/releases/tag/v0.3.4).
- **`claw-api` warns on principal verb skew and surfaces inert principals** ([#144](https://github.com/mostlydev/clawdapus/issues/144), [#150](https://github.com/mostlydev/clawdapus/pull/150)) — follow-up to the v0.8.6 fail-open fix. `claw up` now compares the verbs it emits in `principals.json` against the verb set known to be supported by the pinned `claw-api` image and prints a warning before deployment when a newer CLI is targeting an older API image. The `claw-api` `/health` endpoint now returns `principal_count`, `inert_principals` (principals that loaded with zero recognized verbs), and `normalization_warnings`, so operators can see normalization drops without tailing container stderr. Compile-time validation in `claw up` for user-declared verbs in `x-claw.principals` stays strict.
- **Honor service `TZ` in compiled schedules** ([#135](https://github.com/mostlydev/clawdapus/issues/135), [#145](https://github.com/mostlydev/clawdapus/pull/145)) — `claw up` now resolves a single service timezone from the Docker `TZ` env at compile time and uses it for pod-origin schedule manifest entries when no explicit calendar override is present. The same timezone flows into OpenClaw cron jobs and microclaw config instead of the previous hard-coded UTC. Schedules that depended on local-time semantics (e.g. `0 9 * * *` meaning 9am local) now fire when operators expect them to.
- **OpenClaw runtime uses the canonical `~/.openclaw` home** ([#121](https://github.com/mostlydev/clawdapus/issues/121), [#149](https://github.com/mostlydev/clawdapus/pull/149)) — the OpenClaw driver now mounts state and config under the canonical `~/.openclaw` layout inside the container (config at `/root/.openclaw/config/openclaw.json`), and the legacy `OPENCLAW_HOME` shim is gone. The base image and tmpfs config make the root-home contract explicit, removing a class of subtle path drift between Clawdapus and upstream OpenClaw.
- Doc fix: the `claw-api` principal verb validation behavior is now documented accurately — unknown verbs in `x-claw.principals` fail hard at pod parse time, while unknown verbs in `principals.json` are dropped with warnings at runtime.
- Test coverage: the OpenClaw provider config compilation matrix is now exercised end-to-end across the cllama-rewrite and direct-provider paths.

## v0.8.7 {#v0-8-7}

*2026-04-12*

- **Fix: `claw-wall` Discord rate limit handling** ([#147](https://github.com/mostlydev/clawdapus/issues/147), [#148](https://github.com/mostlydev/clawdapus/pull/148)) — `claw-wall` was polling duplicate channel/token pairs and retrying every non-200 response on the next tick, which could amplify Discord rate limits across multi-bot pods. Three coordinated fixes: (1) compile-time token selection now picks exactly one reader token per consumed Discord channel, preferring the master service's token when available, and fails hard if a consumed channel has no eligible reader; (2) the poller now parses Discord `429` responses into typed rate-limit data with channel-scoped and token-scoped cooldowns that honor `Retry-After` backoff; (3) the default poll interval increases from 15s to 30s, configurable via `CLAW_WALL_POLL_INTERVAL`. Originally observed on a downstream trading-desk deployment.

## v0.8.6 {#v0-8-6}

*2026-04-10*

- **Fix: `claw-api` no longer crash-loops on unknown principal verbs** ([#120](https://github.com/mostlydev/clawdapus/issues/120), [#143](https://github.com/mostlydev/clawdapus/pull/143)) — when a newer `claw` CLI compiled a `principals.json` containing verbs an older deployed `claw-api` image didn't recognize (e.g. `schedule.read` emitted by v0.6.1+ against a pre-`schedule.*` image), the API container hard-failed validation and crash-looped, taking the entire governance surface offline with only `unknown verb "..."` in container logs. The runtime loader is now tolerant: unrecognized verbs are filtered out of the in-memory principal store and logged as warnings on startup, and the service comes up normally. Compile-time validation in `claw up` stays strict — unknown verbs in `x-claw.principals` or hand-written `principals.json` still fail hard. Originally observed on a downstream trading-desk deployment.

## v0.8.5 {#v0-8-5}

*2026-04-10*

- **Formalize the cllama ingress surface matrix** ([#134](https://github.com/mostlydev/clawdapus/issues/134), [ADR-023](https://github.com/mostlydev/clawdapus/blob/master/docs/decisions/0023-cllama-ingress-surface-matrix.md)) — `cllama` now has an explicit, minimum ingress surface contract: OpenAI Chat Completions (`POST /v1/chat/completions`) for non-Anthropic providers and Anthropic Messages (`POST /v1/messages`) for Anthropic-family providers. The previous spec described cllama as OpenAI-only even though the reference implementation has supported both surfaces for a while; `docs/CLLAMA_SPEC.md` and ADR-008 are reconciled with the runtime. Provider identity (`google/gemini-*`, `anthropic/*`, etc.) stays in operator-facing model refs — synthetic `cllama/<provider>` prefixes are explicitly rejected at parse time. The OpenClaw driver no longer owns the canonical provider-to-surface decision: it delegates to the shared `internal/cllama` contract and maps the resulting surface to its own `models.providers.*.api` enum, failing closed on unknown canonical surfaces. This is the architectural backstop behind the Gemini-behind-cllama fix that shipped in v0.8.2.
- **Spike-level regression coverage for ADR-023** ([#139](https://github.com/mostlydev/clawdapus/pull/139)) — `TestSpikeRollCall` is now a multi-model matrix: a dedicated `openclaw + google/gemini-2.5-flash` variant directly regression-tests the #127 incident that triggered the ADR, a new `openclaw + anthropic/claude-sonnet-4-6` variant covers the Anthropic Messages surface, and the stubs exercise distinct provider/model pairs across both surfaces. A final `ingress_surface_coverage` subtest fails the suite if a future change silently reroutes everything to a single surface. `pc-roll` is temporarily gated behind `CLAW_SPIKE_ENABLE_PICOCLAW` while [#137](https://github.com/mostlydev/clawdapus/issues/137) (pre-existing upstream picoclaw `gateway.port=0` crash, reproduces on master) is open.

## v0.8.4 {#v0-8-4}

*2026-04-09*

- **Fix: OpenClaw pod-origin cron schedules stop loading on openclaw ≥ 2026.3.24** ([#132](https://github.com/mostlydev/clawdapus/issues/132)) — OpenClaw `2026.3.24` changed its cron store contract: the jobs file is now resolved under `CONFIG_DIR/cron/jobs.json` using a versioned envelope (`{"version":1,"jobs":[...]}`), not the legacy bare array at `/app/state/cron/jobs.json`. Clawdapus was still emitting the old path and shape, so pod-origin schedules never loaded into OpenClaw's in-memory registry, `openclaw cron run <id>` returned `unknown cron job id`, and `claw-api` eventually marked affected schedules as degraded after repeated wake failures. The driver now writes `jobs.json` under the writable `/app/config/cron/` directory in the versioned envelope format, and the `examples/openclaw/` Clawfile is bumped to `openclaw@2026.4.9` so the example's `INVOKE` heartbeat actually loads.

## v0.8.3 {#v0-8-3}

*2026-04-09*

- **Fix: update-check notifier prints phantom "downgrade" after upgrading** — the update-available notifier used a plain string inequality instead of a semver comparison, so a freshly upgraded binary reading its pre-upgrade cache (within the 1 hour TTL) would print `Update available: v0.8.2 → v0.8.1`. The notifier now uses strict semver ordering, so a stale cache whose `latest_tag` is older than the running binary no longer triggers a bogus notice. As a one-time workaround on an already-upgraded host, `rm ~/.claw/.claw-update-check` clears the stale cache.

## v0.8.2 {#v0-8-2}

*2026-04-09*

- **Fix: OpenClaw Google models behind cllama** ([#127](https://github.com/mostlydev/clawdapus/issues/127)) — when `x-claw.cllama` is set and a `google/*` model is routed through the proxy, OpenClaw now compiles `models.providers.google.api` as `openai-completions` instead of the vendor-native `google-generative-ai` surface. Direct (non-cllama) Google routing is unchanged. This removes the `404 page not found` failure mode reported when running pods like `x-claw.cllama: passthrough` with `google/gemini-3-flash-preview`. Regression coverage added for both the cllama-rewrite case and the direct-provider case.

## v0.8.1 {#v0-8-1}

*2026-04-08*

- **Native Gemini provider support** ([#119](https://github.com/mostlydev/clawdapus/issues/119)) — cllama now supports direct `google/<model>` routing through Google's OpenAI-compatible endpoint. `GEMINI_API_KEY` is the primary seed env var, `GOOGLE_API_KEY` is accepted as a lower-priority alias, `claw up` compiles Google keys into `providers.json`, and the provider-key strip path now also removes xAI/Gemini secrets from agent envs. Pinned cllama image bumped to [v0.3.3](https://github.com/mostlydev/cllama/releases/tag/v0.3.3).

## v0.8.0 {#v0-8-0}

*2026-04-08*

- **Pod-level model slots** ([#118](https://github.com/mostlydev/clawdapus/issues/118)) — `claw-pod.yml` now supports service-level `x-claw.models` and pod-level `x-claw.models-defaults`. `claw up` compiles the merged slot map into each service's runtime config so operators can retarget models per pod without rebuilding shared images. Service-level overrides merge additively per slot over pod defaults, so you can replace `primary` without losing `fallback`. Pod slots still overlay image `MODEL` labels; `models: {}` and `models: null` suppress pod defaults only.
- **Cllama image bump to v0.3.2** — `DefaultCllamaTag` now pins [cllama v0.3.2](https://github.com/mostlydev/cllama/releases/tag/v0.3.2), which carries the cache-friendly feed injection ordering fix. Operators running `claw pull` will now actually receive the Anthropic prompt cache fix tracked in [#122](https://github.com/mostlydev/clawdapus/issues/122).

## v0.7.0 {#v0-7-0}

*2026-04-07*

- **Fix: cllama prompt cache efficiency** ([#122](https://github.com/mostlydev/clawdapus/issues/122)) — feed and time context is now appended after the system prompt rather than prepended, enabling Anthropic prompt cache reuse across requests.
- **Four-verb image lifecycle** — `claw pull` is now the explicit infra freshness command, `claw build` is pod-aware with no path, and `claw up` is strict by default with `--fix` as the opt-in auto-remediation path.
- **Pinned infra manifest plumbing** — release builds stamp first-party infra image tags into the `claw` binary, and source checkouts now use the same pinned refs with fail-closed behavior when a tag is unpublished.
- **Release-time infra verification** — the release workflow now verifies that pinned infra tags already exist in GHCR before publishing the `claw` binary, preventing a broken release from shipping a manifest that points at missing images.
- **Quickstart and operator docs sweep** — README, site quickstart/CLI docs, example READMEs, testing docs, and the embedded Clawdapus skill now teach the explicit `pull -> build -> up -> down` operator flow.

## v0.6.2 {#v0-6-2}

*2026-04-07*

- **Fix: cllama prompt cache efficiency** ([#122](https://github.com/mostlydev/clawdapus/issues/122)) — feed and time context is now appended after the system prompt rather than prepended, enabling Anthropic prompt cache reuse across requests.

## v0.6.1 {#v0-6-1}

*2026-04-05*

- **Managed tool manifest state in `claw audit`** ([#115](https://github.com/mostlydev/clawdapus/issues/115)) — proxy telemetry now emits `manifest_present` (bool) and `tools_count` (int) on every mediated request, and `claw audit` surfaces them in its JSON output. Operators can verify at runtime whether a compiled `tools.json` actually reached cllama for a given agent — closing an observability gap that made it hard to diagnose cases where tools were compiled on disk but not being injected into upstream LLM requests. Requires cllama v0.3.1 or newer.

## v0.6.0 {#v0-6-0}

*2026-04-05*

- **Conditional invoke scheduling control plane** ([#107](https://github.com/mostlydev/clawdapus/issues/107)) — pod-origin `x-claw.invoke` entries compile to an external schedule manifest with calendar-aware `when:` gates (e.g. `when: { calendar: us-equities, session: regular }`). A scheduler loop inside `claw-api` evaluates gates before wake and persists state under `.claw-governance/`. Wake adapters cover the full runner set; Clawfile/image-origin `INVOKE` continues to use runner-native cron unchanged.
- **`claw api schedule` operator CLI** — new subcommands (`list`, `show`, `pause`, `resume`, `skip-next`, `fire`) to inspect and control scheduled pod-origin invocations at runtime. Tunneled through `docker compose exec` so `claw-api` remains internal-only with no published host port. Operators can pause, resume, skip, or manually fire scheduled invocations without rebuilding images.
- **Clawdash Schedule page** — new card-based UI organized around operator mental model: health at a glance, next fire time, last event, and a context-sensitive primary action. Gate/Timing/Wake columns consolidated into a single schedule block; `docker exec` wake commands hidden behind disclosure; always-visible action buttons collapsed into primary + overflow.
- **Capability wave documentation** — new guides for Managed Tools (`site/guide/tools.md`) and Memory Plane; manifesto updated with compiled tool mediation section; ADRs 020 and 021 marked Implemented.
- **Site branding refresh** — new hero lockup (octopus glyph + wordmark) on the landing page.

## v0.5.2 {#v0-5-2}

*2026-04-05*

- **Fix: `claw.describe` discovery for build-only services** ([#112](https://github.com/mostlydev/clawdapus/issues/112)) — `claw up` now inspects locally built images for their `claw.describe` label even when the compose service uses `build:` without an explicit `image:`. Previously the in-image descriptor path was resolved against the host build context and quietly missed, which broke feed/tool subscriptions from sibling services.
- **Scheduler groundwork (internal)** — `claw-api` gains an externalized invoke scheduler and schedule state/control endpoints. These are wiring for upcoming v0.6.0 work; no new CLI or UI surfaces ship with this release.

## v0.5.1 {#v0-5-1}

*2026-04-03*

- **`body_key` in tool descriptors** — `claw.describe` v2 tool HTTP specs now support a `body_key` field that wraps tool arguments under a named JSON key in the request body (e.g. `"body_key": "trade"` sends `{"trade": {...args}}`). Validated at parse time for POST/PUT/PATCH only, propagated through the manifest, and executed by cllama proxy v0.3.0.
- **`claw skill install`** — new command installs the clawdapus-cli skill to `~/.claude/skills/` and `~/.agents/skills/`, giving Claude Code, Codex, Gemini, and OpenCode full operational knowledge of the claw CLI. Auto-updates on every `claw` invocation when a newer binary is installed.

## v0.5.0 {#v0-5-0}

*2026-04-03*

- **Capability wave: compiled tools + memory** (ADRs 020 and 021) — `claw up` now compiles `tools.json` and `memory.json` per agent from `claw.describe` version 2 service descriptors. Non-cllama services that declare `x-claw.tools` or `x-claw.memory` are a hard error at compile time.
- **Managed tool mediation** — cllama injects compiled managed tool schemas into upstream LLM requests (OpenAI-compatible and Anthropic formats), intercepts `tool_call` responses, executes them against the declared service, and loops until terminal text. Runners receive only the final text. Streaming runners receive synthetic SSE re-streaming after mediation completes; long mediated loops emit SSE keepalive comments.
- **Cross-turn tool continuity** — hidden managed tool rounds are reinjected into subsequent upstream requests so the LLM sees the effective transcript that produced each runner-visible reply.
- **Memory plane** — pre-turn recall and post-turn best-effort retain hooks live in cllama. `memory_op` telemetry events carry recall/retain outcome, latency, block count, injected bytes, and policy-removal counts. Secret-shaped values are scrubbed from both retain payloads and recalled blocks before they reach the model.
- **`claw memory backfill`** — replays the durable session ledger into a memory service's `retain` endpoint. Supports `--after` (indexed, no full-rescan), `--limit`, `--agent`, `--url`, and `--auth-token`. Tombstone-aware: forgotten entry IDs are skipped.
- **`claw memory forget`** — dispatches the service's `forget` endpoint and writes infra-owned tombstones under `.claw-memory-tombstones/`. Later backfill runs honor tombstones and skip re-retain.
- **`claw audit` tool events** — session-history `tool_call` events are merged with proxy log events so managed tool activity and failures are visible without manual ledger inspection.
- **Reference memory adapter** — `examples/reference-memory/` ships a file-backed reference implementation: idempotent retain by `entry.id`, tombstone-aware forget, recent/token-matching recall. Used by rollcall and capability-wave spike.
- **Site branding refresh** — new octopus glyph mark with regenerated favicons across all sizes.

## v0.4.3 {#v0-4-3}

*2026-03-28*

- **cllama model policy enforcement** — `claw up` compiles per-service model policies from pod YAML; cllama enforces allowed models, providers, and xAI seed support at the proxy layer.
- **`claw update` subcommand** — self-update via the install script with hourly check during active development.
- **`REPO_ROOT` surface placeholders** — volume surface paths now support `REPO_ROOT` substitution.
- Cross-runner memory portability formalized in docs.

## v0.4.2 {#v0-4-2}

*2026-03-27*

- **Session history** — `claw up` creates a persistent `.claw-session-history/` directory bind-mounted into cllama; proxy writes per-agent `history.jsonl` with `reported_cost_usd` on every 2xx completion. Survives container restarts and driver migrations.
- **Descriptor discovery from Dockerfile labels** — `claw inspect` reads `.claw-describe.json` from image labels, not just the filesystem.
- **Portable history importer** for trading-desk example feeds.
- Fixes: OpenClaw mention regex and workspace permissions, claw-api alert window, claw-wall quiet-turn context.
- ADR-018: session history and memory retention — two surfaces, two owners.

## v0.4.1 {#v0-4-1}

*2026-03-26*

- **Communication tools contract** — all 7 runtimes now enforce private thinking + explicit `send_message` delivery. Agent reasoning never reaches Discord automatically.
  - Hermes: `HERMES_TOOL_ONLY_MODE` injected by driver; runtime patches suppress text auto-routing
  - OpenClaw: already enforced natively
  - NullClaw, MicroClaw, NanoClaw, NanoBot, PicoClaw: `discord-responder.sh` passes a `send_message` tool to the LLM
- **Spike test hardened** — `TestSpikeRollCall` always rebuilds stub base images; 7/7 runtimes pass end-to-end.

## v0.4.0 {#v0-4-0}

*2026-03-26*

- **Hermes tool-only mode** — Hermes agents communicate exclusively via `send_message` tool calls when Discord handles are configured.
- **`hermes-base` image** — real runtime build replaces rollcall stub. `patch-hermes-runtime.py` applies compatibility fixes at build time: disabled intents, non-blocking slash-command sync, reply-mention suppression, `tool_choice=required` on first turn.
- **`claw up` auto-builds `hermes:latest`** via `ensureInfraImages`.
- **cllama v0.2.3** — unpriced request tracking, reported cost passthrough, timezone context injection.
- **clawdash** — surfaces `unpriced_requests` with amber warning in fleet page.
- **CLAWDAPUS.md** — adds `## Communication Tools` section with private-thinking policy when handles are configured.

## v0.3.6 {#v0-3-6}

*2026-03-23*

- **Conversation wall sidecar** (`claw-wall`, #71) — pod-level sidecar that polls Discord channels and serves incremental message history to cllama-enabled agents. Each agent gets a per-consumer cursor so it only sees new messages since its last turn. Auto-injected by `claw up` when any cllama-enabled service has Discord channel IDs; reserved service name `claw-wall` is enforced. `CLAW_WALL_TOKENS` carries `(channelID, token)` pairs supporting multi-bot pods with overlapping channels.
- **Empty-feed skip in cllama** — `FormatFeedBlock` now returns `""` for empty non-unavailable feeds, so quiet conversation wall turns produce no injected context block.
- **Sequential conformance opt-out** (#79) — `sequential-conformance: true` pod flag allows services to share Discord handle IDs (rollcall pattern). Cross-service uniqueness check is bypassed while `count > 1` rejection is still enforced.
- **Write plane security hardening** (#78) — path traversal rejected in governance target validation; master token read after merge to prevent pre-merge injection; reserved service name guard for inject-into; no-master guard rejects principals without `x-claw.master`.

## v0.3.5 {#v0-3-5}

*2026-03-22*

- **ADR-017: Pod defaults, service self-description & unified CLAWDAPUS.md** — `claw.describe` service descriptors, pod-level defaults with spread expansion, feed registry, and unified per-agent CLAWDAPUS.md generation
- **Master Claw API access** — `CLAW_API_TOKEN` injected automatically; feed auth via bearer tokens in `feeds.json`
- **`claw compose` passthrough** — `claw compose <subcommand>` passes through to `docker compose -f compose.generated.yml`
- **Stale guard** — lifecycle commands refuse to run if `claw-pod.yml` is newer than `compose.generated.yml`
- **Hermes SOUL.md** — default SOUL.md overrides runner identity with contracted agent identity; titlecased names
- **Hermes env passthrough** — `CLAW_API_URL` and `CLAW_API_TOKEN` added for master claw
- **Audit feed events** — feed fetch events surfaced with `feed_name` and `feed_url` fields
- **Configurable alert thresholds** — `CLAW_ALERT_*` env vars for error rate, cost, feeds, interventions; wired into `/fleet/alerts`
- **Documentation site** — [clawdapus.dev](https://clawdapus.dev) with full guide, reference, manifesto, and changelog
- OG social cards, favicons, web manifest, and complete meta tags

## v0.3.4 {#v0-3-4}

*2026-03-22*

- **cllama feed injection** (ADR-013 Milestone 2) — the proxy now supports runtime feed injection into LLM requests with TTL caching
- Updated AGENTS.md with cross-driver operational gotchas
- Multi-arch cllama image (amd64 + arm64)

## v0.3.3 {#v0-3-3}

*2026-03-21*

- **Auto-resolve base images** for all drivers — every driver now implements `BaseImageProvider`, eliminating manual `docker pull`
- Hermes first-class scaffold support in `claw init` and `claw agent add`
- README fully updated for v0.3.2+

## v0.3.2 {#v0-3-2}

*2026-03-21*

- Discord bot setup guide added to quickstart
- cllama image now multi-arch (amd64 + arm64)

## v0.3.1 {#v0-3-1}

*2026-03-20*

Bug fixes across all 7 drivers:

- Runtime directories use `0o777` for uid portability
- `mention_only` for Discord in all drivers (prevents feedback loops)
- Explicit `HOME` env var in all drivers
- Peer handles in CLAWDAPUS.md
- Healthcheck passthrough from `claw-pod.yml`
- ADRs 012--016 for fleet governance

## v0.3.0 {#v0-3-0}

*2026-03-19*

- **Hermes driver** added to trading-desk and rollcall examples
- Compose emitter preserves non-managed services/volumes/networks
- Published `ghcr.io/mostlydev/cllama:latest` as public image
- `CLAUDE.md` is now a symlink to `AGENTS.md`
- ADR-012 (Master Claw), ADR-013 (Context Feeds)

## v0.2.2 {#v0-2-2}

*2026-03-08*

- Docs: reorder driver matrix, clarify OpenClaw routing

## v0.2.1 {#v0-2-1}

*2026-03-08*

- Fix runtime regeneration and Discord guild policy handling
- Fix `CLAW_PERSONA_DIR` only set when persona is configured
- Review fixes (`dst.Close` error, `go mod tidy`, no-persona test)

## v0.2.0 {#v0-2-0}

*2026-03-08*

Major release bringing four new drivers, scheduling, channel surfaces, and the cllama proxy:

- **Interactive scaffold**: `claw init` + `claw agent add` with canonical layout
- **Persona materialization** (local refs + OCI artifacts)
- **x-claw include** composition (`enforce`, `guide`, `reference`)
- **Nanobot and PicoClaw drivers**
- **NullClaw driver** with `CONFIGURE` support
- **MicroClaw driver**
- Roll-call spike test covering 6 drivers
- **cllama sidecar wiring** (Phase 4 complete)
- **INVOKE scheduling** + Discord config wiring
- **Channel surface bindings** (map-form)
- Social topology: `mentionPatterns`, `allowBots`, peer handles
- Service surface skills, `SKILL` directive, CLAWDAPUS.md generation
- cllama dashboard (single-page with SSE live updates)
- Install script
- GoReleaser + release workflow

## v0.1.0 {#v0-1-0}

*2026-02-27*

Foundation release establishing the core compilation model:

- **Clawfile parser + build** (Phase 1)
- **OpenClaw driver + pod runtime** (Phase 2)
- Volume surfaces, service surfaces, CLAWDAPUS.md context injection
- `SKILL` directive
- `HANDLE` directive (Discord, Telegram, Slack)
- **NanoClaw driver** (Claude Agent SDK)
- Health probes, compose subcommands
- Manifesto, architecture plan, ADRs 001--009

## v0.0.1 {#v0-0-1}

*2026-02-11*

Initial pre-release tag. "Not quite ready, but tagging nonetheless."
