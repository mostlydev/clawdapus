# Architecture Decision Records

Record each standing design or product decision in `docs/decisions/NNNN-slug.md` and add it to this index. Read the relevant decisions before planning, and supersede a decision with a new record rather than overriding it quietly.

Put implementation plans in [`docs/plans/YYYY-MM-DD-slug.md`](../plans/).

Record numbers follow the order of recording (`0005` was never assigned and is intentionally preserved as a gap).

| Number | Date | Title | Status |
| --- | --- | --- | --- |
| [0001](0001-cllama-transport.md) | 2026-02-18 | cllama Transport | Accepted |
| [0002](0002-runtime-authority.md) | 2026-02-18 | Runtime Authority | Accepted |
| [0003](0003-topology-simplification.md) | 2026-02-21 | Topology Simplification and the HANDLE Directive | Accepted |
| [0004](0004-service-surface-skills.md) | 2026-02-21 | Service Surface Skills Strategy | Accepted |
| [0006](0006-invoke-scheduling.md) | 2026-02-21 | INVOKE Scheduling Mechanism | Accepted |
| [0007](0007-llm-isolation-credential-starvation.md) | 2026-02-21 | LLM Isolation via Credential Starvation | Accepted |
| [0008](0008-cllama-sidecar-standard.md) | 2026-02-21 | cllama as a Standardized Sidecar Interface | Accepted |
| [0009](0009-contract-composition-and-policy.md) | 2026-02-21 | Contract Composition and Policy Inclusion | Accepted |
| [0010](0010-cli-surface-simplification.md) | 2026-02-27 | CLI Surface Simplification | Accepted |
| [0011](0011-canonical-project-layout.md) | 2026-02-28 | Canonical-By-Default Scaffold Layout | Accepted |
| [0012](0012-master-claw-fleet-governance.md) | 2026-03-19 | Master Claw and Fleet Governance | Accepted |
| [0013](0013-context-feeds.md) | 2026-03-19 | Context Feeds — Live Data Injection for Claws | Accepted |
| [0014](0014-telemetry-normalization-and-audit.md) | 2026-03-19 | Telemetry Normalization and `claw audit` | Accepted |
| [0015](0015-claw-api-authentication-and-scoping.md) | 2026-03-19 | `claw-api` Authentication and Authorization Scoping | Accepted |
| [0016](0016-canonical-social-identity-and-conformance-spikes.md) | 2026-03-19 | Canonical Social Identity and Conformance Spikes | Proposed |
| [0017](0017-pod-defaults-and-service-self-description.md) | 2026-03-22 | Pod-Level Defaults and Service Self-Description | Accepted |
| [0018](0018-session-history-and-memory-retention.md) | 2026-03-26 | Session History and Persistent Memory Surfaces | Accepted |
| [0019](0019-model-policy-authority-and-declared-failover.md) | 2026-03-27 | Model Policy Authority and Declared Failover | Accepted |
| [0020](0020-cllama-compiled-tool-mediation.md) | 2026-03-29 | Compiled Tool Plane with Native and Mediated Execution Modes | Implemented (mediated path, Phase 3–4; amended 2026-08-03) |
| [0021](0021-memory-plane-and-pluggable-recall.md) | 2026-03-30 | Memory Plane as a Compiled Capability | Implemented (first hardening wave complete) |
| [0022](0022-infra-image-lifecycle-and-four-verb-surface.md) | 2026-04-05 | Infrastructure Image Lifecycle and the Four-Verb Operator Surface | Draft |
| [0023](0023-cllama-ingress-surface-matrix.md) | 2026-04-09 | Explicit cllama Ingress Surface Matrix | Accepted |
| [0024](0024-runner-base-refresh-from-upstream.md) | 2026-04-09 | Runner Base Refresh from Upstream Sources | Draft |
| [0025](0025-policy-plane.md) | 2026-06-23 | Policy Plane — cllama PolicyEvaluator Architecture and Contract | Accepted (design ratified; hooks #307/#308 deferred) |
| [0026](0026-runner-adoption-and-retirement.md) | 2026-08-03 | Runner Adoption Measurement and Driver Retirement Policy | Accepted |
| [0027](0027-task-home-per-run-profile.md) | 2026-11-09 | Task-Home Profile for Per-Run Workers | Accepted |
| [0028](0028-plan-sign-in-model-routes.md) | 2026-11-10 | Plan Sign-In Model Routes | Accepted |
