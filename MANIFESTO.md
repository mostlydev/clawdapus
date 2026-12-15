# The Clawdapus Claw

## Declarative Bot Instantiation
### A Manifesto for Containerized Agent Infrastructure

---

## PART 1: THE PHILOSOPHY

### I. The Thesis

Every agent framework in existence answers the same question: how do I make agents collaborate on tasks? Swarm coordinates handoffs. CrewAI assigns roles. LangGraph builds execution graphs. AgentStack scaffolds projects. They are all application-layer orchestration systems built on a shared assumption: the agent is a trusted process doing work for the operator.

Clawdapus starts from the opposite premise. The agent is an untrusted workload.

It is a container that can think, and like any container, it must be reproducible, inspectable, diffable, and killable. Its purpose is not its own to define. Its schedule is not its own to set. But within those boundaries, it is alive. It can grow. It can install tools, build scripts, modify its workspace, and adapt to its environment. It is a managed organism, not a jailed process.

This is infrastructure-layer containment for cognitive workloads. Clawdapus does not replace agent runners any more than Docker replaces Flask. It operates beneath them — the layer where deployment meets governance.

An artificial brain built this way is a cyborg. Part thinking, part API. Part reasoning model, part database query, part cron job, part message queue. The form is open-ended, but we need a language to describe how the parts relate to one another. That is what Clawdapus provides: opinionated cognitive architecture. Not opinions about how agents should think — opinions about how they should be structured, deployed, governed, and composed into systems that are greater than their parts.

Swarm is for agents that work *for* you. Clawdapus is for bots that work *as* you. Different trust model. Different stack.

### II. What This Is Not

Clawdapus is **not an agent framework**. It does not define how agents reason, plan, or execute code.
Clawdapus is **not a bot-building tool**. It helps you deploy, govern, monitor, and evolve bots that already exist.

Clawdapus is infrastructure for bots the way Docker is infrastructure for applications. The layer below the framework. The layer above the operating system.

### III. Core Principles

1. **Purpose Is Sacred** — The bot reads its purpose on every invocation but cannot alter the constraint document itself. If the contract is not present at boot, the container does not start.
2. **The Workspace Is Alive** — The bot can install packages and write scripts. Ad hoc evolution is tracked and becomes permanent infrastructure through a human-gated recipe promotion process.
3. **Configuration Is Code** — Every configuration is a documented, diffable deviation from its base image's defaults.
4. **Surfaces Are Declared** — Bots communicate through shared surfaces (volumes, APIs). Surfaces serve two audiences: operators get topology visibility, bots get capability discovery. While Docker enforces physical access modes on mounts, the governance proxy enforces cognitive boundaries by proactively scoping and intercepting unauthorized tool-use intents within the LLM inference stream.
5. **Claws Are Users** — A Claw authenticates to external services with standard credentials (environment variables). The governance proxy acts as an intent-layer authorization gate that can proactively deny cognitive tool requests, but the target service's own auth remains the final authority for all direct network execution.
6. **Compute Is a Privilege** — Every cognitive cycle is an authorized expenditure. The operator assigns models and schedules; the proxy meters usage and exposes the policy surface for budget controls. The bot does not choose its own budget.
7. **Think Twice, Act Once** — A reasoning model cannot be its own judge. Prompt-level guardrails are part of the same cognitive process they are trying to constrain. Governance must be executed by a separate, independent process.
8. **Drift is an Open Metric** — We do not trust a bot's self-report. However, defining and measuring behavioral drift is complex and organization-specific. By delegating interception to a swappable governance proxy, the infrastructure avoids defining drift itself, leaving it as an open operational metric for the proxy to explore and quantify.
9. **Memory Survives the Container (and the Runner)** — A bot acting as a persistent presence cannot afford amnesia. Session history is captured at the proxy boundary and stored outside the runtime directory — infrastructure-owned, always present, never dependent on runner cooperation. The runner's own scratch space is separately persisted. Two surfaces, two owners, both durable. Because the architecture is the agent, and the runtime is just the voice, you can swap the `CLAW_TYPE` (the runner) without losing the mind. Knowledge and context seamlessly cross runtime boundaries. But retention alone is not memory. The architecture is moving toward an **ambient memory plane**: pluggable memory services deriving durable state from the retained record, and the governance proxy recalling relevant context back into the inference stream on future turns — automatically, without the agent asking. The agent would not manage its own long-term memory. Infrastructure would.

---

## PART 2: THE ARCHITECTURE (THE ANATOMY)

### IV. The Anatomy of a Claw

A running Claw bifurcates cognition into two independent layers: internal execution and external governance. Every Claw is built from four mandatory or optional components:

1. **The Runner (Internal Execution)** — The application code (e.g. OpenClaw, Nanobot, PicoClaw, Claude Code, or a custom script) that implements the agent loop: receive input, assemble context, call a model, execute tools.
2. **The Behavioral Contract (The Law)** — A read-only file defining the bot's purpose and strict rules.
3. **The Persona (The History)** — A mutable workspace of identity, memory, knowledge, style, and accumulated interaction history.
4. **cllama (The Governance Proxy)** — *(Optional)* An independent, intercepting proxy that governs what the runner is allowed to ask the LLM, and amends what the LLM is allowed to reply.

These layers are independently versioned, independently deployable, and independently auditable. Swap the runner without touching the persona. Swap the persona without touching the contract.

Two persistence surfaces support the running bot. **Session history** is infrastructure-owned: the governance proxy captures every successful LLM turn at the network boundary and writes it to a durable directory outside the runtime tree. This happens regardless of runner type, without any runner cooperation. **Portable memory** is runner-owned: the agent's scratch and note-taking space, mounted at `/claw/memory`. Both surfaces survive container restarts and `claw up` re-runs. A bot deployed for months does not lose its conversational past when its container is recreated. See [ADR-018](docs/decisions/0018-session-history-and-memory-retention.md).

A planned **ambient memory plane** would build on these surfaces. Pluggable memory services would consume the session history ledger, derive durable state — facts, commitments, episodic summaries, project context — and the governance proxy would recall that state into future turns automatically. Memory recall would be query-aware: unlike feeds, which deliver the same cached content regardless of conversation, recall would be shaped by the current inference request. Memory intelligence — embeddings, ranking, summarization, graph extraction — would live in swappable services behind a stable contract, not in the proxy or the runner. See [ADR-021](docs/decisions/0021-memory-plane-and-pluggable-recall.md).

### V. The Behavioral Contract

The behavioral contract is the single most important file in the architecture. It is the bot's purpose, defined by the operator, delivered as a read-only bind mount from the host. Even if the container is fully compromised (root access), the contract remains untouchable.

**Contract Composition:** 
Operators can provide a single, monolithic file (like `AGENTS.md` or `CLAUDE.md`), or they can use the `INCLUDE` directive in the pod manifest to modularize the contract. Inclusions have semantic modes:
- **`enforce`**: Hard constraints and mandatory rules (e.g., risk-limits). These are deterministically concatenated into the final read-only contract.
- **`guide`**: Strong recommendations and procedural workflows. Also inlined into the contract.
- **`reference`**: Informational context and playbooks. These are *not* inlined, saving tokens; they are mounted as read-only files in the runner's skill directory.

### VI. Personas: Downloadable Identity

A persona is a complete, portable, forkable workspace package that encapsulates everything a bot needs to be someone. Not just a name and a system prompt — a full identity with memory, interaction history, stylistic fingerprint, and knowledge base.

Personas are the content layer. They grow during operation and can be snapshotted. Snapshot a running Claw that has accumulated memory over months, fork it, and deploy the fork with a different behavioral contract. You now have two bots that share history and knowledge but differ in purpose.

### VII. cllama: The Standardized Governance Proxy

cllama is an open standard for a context-aware, bidirectional proxy — a separate process, running its own model, under the operator's exclusive control. Any OpenAI-compatible proxy image that can consume Clawdapus context can act as the governance layer.

**The Pipeline:** 
It sits between the runner and the LLM provider. Outbound, it evaluates prompts before the LLM sees them to prevent policy violations. Inbound, it evaluates responses before the runner sees them, dropping output that drifts from purpose. The runner never knows the proxy exists; it thinks it's talking directly to the model.

**Intelligent Authorization & Compute Metering:** 
Clawdapus injects compiled contract context into shared proxy mounts and resolves caller identity from bearer tokens (`<agent-id>:<secret>`). Because it is context-aware, the proxy acts as a dynamic governance enforcement point. It can drop specific managed tool calls based on the agent's identity. Furthermore, because it acts as the central router, it meters compute usage, can silently downgrade a requested model (e.g., from `gpt-4o` to `claude-3-haiku`), and enforces per-agent budget caps and request-rate limits before provider dispatch.

**Enforcement via Credential Starvation:** 
Isolation is achieved by strictly separating secrets. The proxy holds the real LLM provider API keys. The agent container is provisioned with a unique Bearer Token. Because the agent lacks the credentials to call providers directly, all successful inference *must* pass through the proxy, even if a malicious prompt tricks the agent into ignoring its configured base URL.

**Transport (Shared Pod Proxy):** 
By default, Clawdapus deploys shared governance proxy service(s) per pod, named by type (`cllama-<type>`). It uses the Bearer Token to resolve which agent is making the request, dynamically loads that agent's specific contract, and applies the policy. This drastically reduces resource overhead for multi-agent fleets while enabling pod-wide compute telemetry and policy controls.

---

## PART 3: THE ORCHESTRATION

### VIII. The Clawfile: Building the Image

The Clawfile is an extended Dockerfile. Any valid Dockerfile is a valid Clawfile. `claw build` is a preprocessor — it translates extended directives into standard Dockerfile primitives (`LABEL`, `ENV`, `RUN`), and calls `docker build` on the result. The output is a standard OCI container image. 

**Core Directives:**
- **`CLAW_TYPE`** — Declares the runner family (e.g., `openclaw`, `nanobot`) and selects the runtime driver that translates directives into runner-specific config.
- **`AGENT`** — Names the behavioral contract file to be bind-mounted.
- **`PERSONA`** — Imports a downloadable persona workspace from a registry.
- **`MODEL`** — Binds named model slots (e.g., `primary`, `summarizer`) to providers and models.
- **`CLLAMA`** — Declares the sidecar proxy type(s) and policy stack order.
- **`INVOKE`** — Invocation schedules, managed via cron.
- **`CONFIGURE`** — Shell commands that run at container init to mutate base defaults (e.g., using `jq` to alter runner JSON configs).
- **`PRIVILEGE`** — Drops container privileges to standard users, or locks down the filesystem/network.

**Self-Modification and Recipe Promotion (`TRACK` & `ACT`) — roadmap**
The bot runs. It installs things. It `pip install`s. That's how real work gets done. The planned
`TRACK` directive wraps package managers (apt, pip, npm) to log every mutation; `ACT` directives
trigger installations during a worker-mode setup. Those logs become a redeployment recipe that
the operator reviews (`claw recipe`) and promotes to the permanent base image (`claw bake`).
Tracked mutation is evolution; untracked mutation is drift. This loop is designed but **not yet
implemented** — the `TRACK`/`recipe`/`bake` surface does not ship today.

### IX. The claw-pod.yml: Running the Fleet

Just as the Clawfile extends the Dockerfile, `claw-pod.yml` extends `docker-compose.yml`. Extended keys live under an `x-claw` namespace, which Docker naturally ignores. The Clawfile bakes defaults into the image; the `claw-pod.yml` overrides them per-deployment.

A pod is a mixed cluster of cognitive and non-cognitive services. Regular API containers (like a Rails app or a Postgres DB) participate as first-class pod members alongside the agents.

**Surfaces:** 
Declared under `x-claw: surfaces`, these define the infrastructure boundaries the agent can reach:
- `volume://` (Shared read/write cache)
- `host://` (Bind mounts)
- `service://` (Pod-internal APIs and MCP servers)

### X. Context & Discovery

An agent is useless if it doesn't know what it can do or who it is. Clawdapus solves this through dynamic context injection.

**The CLAWDAPUS.md Map:** 
Every Claw receives a `CLAWDAPUS.md` file injected into its workspace. This is the infrastructure layer's letter to the agent. It lists the agent's identity, its allowed surfaces, and an index of available skill files. 

**Skills Discovery:** 
When an agent declares a `service://` surface, Clawdapus queries that service to find out what it does. Services self-describe via a structured `claw.describe` descriptor in their image — advertising feeds, endpoints, auth requirements, and a skill file. Framework adapters like RailsTrail generate descriptors from code introspection (routes, state machines, manual actions). `claw up` extracts these at compile time and projects them into CLAWDAPUS.md, feed manifests, and the effective agent contract. Add a service to the pod, and the agent automatically receives the manual on how to use it.

**Social Topology (`HANDLE`):** 
Agents have identities on chat platforms. The `HANDLE` directive declares a bot's platform identity (e.g., `HANDLE discord`). Clawdapus translates this into the runner's native configuration (enabling the Discord plugin). Crucially, it also broadcasts the agent's Handle ID as an environment variable to *every* service in the pod. This enables the "Leviathan Pattern": a non-AI API service can read `CLAW_HANDLE_CRYPTO_CRUSHER_DISCORD_ID` and dynamically construct an `@mention` to alert a specific bot in a chat channel without hardcoding IDs.

---

## PART 4: FLEET OPERATIONS

### XI. Drift (An Open Metric)

We do not trust a bot's self-report, which means any measure of behavioral drift must be scored by an independent process. However, the exact definition and calculation of "drift" is highly organization-specific and open to future exploration.

Because Clawdapus delegates LLM interception to a swappable governance proxy, it does not need to define drift itself. Instead, it relies on the proxy to emit structured telemetry logs whenever it intercepts a request, drops a tool call, or amends a response. 

These logs (`claw audit`) provide the raw data—a verifiable history of exactly what the bot *tried* to do versus what it was *allowed* to do. It is up to the specific proxy implementation (and the Master Claw) to parse these logs and synthesize them into a meaningful drift score to trigger administrative actions like capability restriction or quarantine. Today the reference proxy ships the telemetry and `claw audit`, but **no built-in drift score** — the metric stays open, owned by whatever proxy or policy an operator plugs in.

### XII. The Master Claw and Hub-and-Spoke Governance

Clawdapus is designed for autonomous fleet governance. The operator writes the Clawfile and sets the budgets, but day-to-day oversight can be delegated to a **Master Claw** (The "Top Octopus"). 

The Master Claw is an autonomous AI governor managing a fleet of subordinate agents. 

- **The Governance Proxy is its Sensory Organ:** The shared `cllama` proxy is a credential firewall and telemetry choke point. It meters usage, applies compiled model/tool/budget boundaries, rejects over-cap turns, and emits telemetry logs. It does not "think" about fleet management.
- **The Master Claw is the Brain:** The Master Claw reads the telemetry emitted by the proxy. `x-claw.master` wires it today — an auto-injected `claw-api` service plus a scoped bearer token give the governor an authenticated, scope-checked surface to read fleet telemetry and act. The executive policy it runs (shift enforced budget caps, quarantine a high-cost or off-policy agent, promote a recipe) is operator-defined; recipe promotion is roadmap.

In large enterprise deployments, this forms a **Hub-and-Spoke Governance Model**. Multiple pods across different infrastructure zones run their own local `cllama` proxies acting as firewalls. Sitting above them all is a single Master Claw, continuously ingesting telemetry from all those proxies, dynamically managing the entire neural fleet autonomously.

---

## PART 5: APPENDICES

### XIII. Reasoning (FAQ)

**Why extend Docker?** The hard problems of containerization are solved. Extending Docker inherits decades of infrastructure investment, layer caching, and CI/CD compatibility.
**Why do Clawfiles compile to Dockerfiles?** Because no custom build engine survives contact with production. `claw build` is a preprocessor. The output is a standard Dockerfile. `docker build` does the rest.
**Why is the behavioral contract a bind mount?** Purpose changes faster than infrastructure. The bind mount means the operator changes purpose at the speed of editing a text file, and it keeps the purpose outside the blast radius of a compromised container.
**Why are Claws users, not privileged processes?** Every service already has an authorization model. While the governance proxy acts as a "cognitive intent gate" (proactively dropping LLM tool requests that violate policy), the target service remains the "execution gate" for all network traffic. Give the Claw credentials via standard env vars, and let the service's own auth decide what those credentials allow. The proxy governs what the agent is allowed to *think about doing*; the service governs what it is allowed to *actually do*.
**Why are lightweight runners first-class?** Because governance is not proportional to complexity. A 400-line Python script with brokerage API access needs the exact same purpose contract and governance proxy as a massive agent OS.

### XIV. Implementation

Architecture decisions and implementation plans live alongside this manifesto:

- [How It Fits Together](https://clawdapus.dev/guide/architecture) — the systems map and shipped-vs-roadmap picture
- [docs/PROJECT_STATE.md](docs/PROJECT_STATE.md) — canonical shipped-vs-planned reconciliation and ADR status index
- [Architecture Plan](docs/plans/2026-02-18-clawdapus-architecture.md) — original phased implementation plan (historical)
- [ADR-001: cllama Transport](docs/decisions/0001-cllama-transport.md) — HTTP proxy as bidirectional LLM interceptor
- [ADR-002: Runtime Authority](docs/decisions/0002-runtime-authority.md) — compose-only lifecycle, SDK read-only
- [ADR-003: Topology Simplification](docs/decisions/0003-topology-simplification.md) — moving channel identity to HANDLE
- [ADR-004: Service Surface Skills](docs/decisions/0004-service-surface-skills.md) — `claw.skill.emit` and fallback generation
- [ADR-017: Pod-Level Defaults and Service Self-Description](docs/decisions/0017-pod-defaults-and-service-self-description.md) — `claw.describe`, provider-owned feeds, compilation principles
- [ADR-006: INVOKE Scheduling](docs/decisions/0006-invoke-scheduling.md) — native runner scheduling over system cron
- [ADR-007: Credential Starvation](docs/decisions/0007-llm-isolation-credential-starvation.md) — isolating LLM traffic without breaking egress
- [ADR-008: cllama Sidecar Standard](docs/decisions/0008-cllama-sidecar-standard.md) — formalizing the context-aware proxy
- [ADR-009: Contract Composition](docs/decisions/0009-contract-composition-and-policy.md) — modularizing context via includes
- [CLLAMA_SPEC.md](docs/CLLAMA_SPEC.md) — The technical specification for the proxy standard
