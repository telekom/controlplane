<!--
SPDX-FileCopyrightText: 2026 Deutsche Telekom AG

SPDX-License-Identifier: CC0-1.0
-->

# Projector

The projector is a read-only Kubernetes controller that watches Custom Resources and projects their state into a PostgreSQL database via the [ent](https://entgo.io/) ORM. It never writes back to the cluster — it only reads objects and persists them.

## CQRS Projector Pattern

This module implements the **projector** side of the CQRS (Command Query Responsibility Segregation) pattern. In CQRS, the write side (commands) and read side (queries) use separate models optimised for their respective workloads:

- **Command side** — Kubernetes Custom Resources are the source of truth; operators and users mutate them through the K8s API.
- **Query side** — The projector continuously watches those resources and materialises a relational read model in PostgreSQL, optimised for the GraphQL query layer.

The projector bridges these two worlds: it subscribes to change events on the command side and maintains a **materialised projection** — a denormalised, query-friendly representation of the same data. This is analogous to a materialised view in event-sourcing architectures, except the "event log" is the Kubernetes watch stream.

## Architecture

```
main.go                          26-line entrypoint → bootstrap.Run()
│
└─ internal/
   ├── bootstrap/                Wires DB, caches, manager; registers all modules
   ├── config/                   Env-var configuration
   ├── runtime/                  Generic pipeline: Translator → Processor → Reconciler
   ├── module/                   Type-erased Module interface + TypedModule[T,D,K]
   ├── infrastructure/           Shared components: DeleteCache, EdgeCache, IDResolver
   └── domain/
       ├── shared/               Common helpers (Metadata, StatusFromConditions)
       ├── zone/                 Level 0 — no FK dependencies
       ├── group/                Level 0
       ├── team/                 Level 1 — optional Group FK
       ├── application/          Level 2 — required Team + Zone FKs
       ├── apiexposure/          Level 3 — required Application FK
       ├── apisubscription/      Level 3 — required Application FK, optional target ApiExposure FK
       ├── listenerdelivery/     Delivery type, callback URL and SSE URL of a SpectreApplication; required observer Application FK (FeatureSpectre)
       ├── listener/             Required observer Application FK; optional ApiSubscription and ApiExposure FKs; consumer and provider stored as names (FeatureSpectre)
       ├── approval/             Level 4 — required ApiSubscription FK
       ├── approvalrequest/      Level 4 — required ApiSubscription FK
       ├── eventtype/            Level 0 — no FK dependencies (gated behind FeaturePubSub)
       ├── eventexposure/        Level 3 — required Application FK (gated behind FeaturePubSub)
       ├── eventsubscription/    Level 3 — required Application FK, optional target EventExposure FK (gated behind FeaturePubSub)
       └── permissionset/        Level 3 — required Application FK (gated behind FeaturePermission)
```

### Pipeline

Every module follows the same pipeline, built from three generic interfaces:

```
K8s Event
  │
  ▼
SyncEventHandler ──► captures last-known object in DeleteCache on delete
  │
  ▼
ReadOnlyReconciler ──► fetches the live object (or retrieves last-known on delete)
  │
  ▼
Processor[T, D, K]
  ├── ShouldSkip(obj)       → skip if object is not relevant
  ├── Translate(obj) → DTO  → map K8s object to domain payload
  └── Upsert(dto) / Delete(key) → persist via Repository
```

The core interfaces (`runtime/contracts.go`):

| Interface | Type Parameters | Responsibility |
|-----------|----------------|----------------|
| `Translator[T, D, K]` | T = K8s object, D = DTO, K = identity key | Maps objects to domain payloads and derives delete keys |
| `Repository[K, D]` | K = identity key, D = DTO | Typed persistence (Upsert / Delete) |
| `SyncProcessor[T]` | T = K8s object | Type-erased facade consumed by the reconciler |

### Infrastructure

| Component | Purpose |
|-----------|---------|
| `DeleteCache` | `sync.Map` that stores last-known objects on delete events |
| `SyncEventHandler` | Intercepts delete events to populate the DeleteCache |
| `EdgeCache` | Ristretto-based cache for foreign key IDs |
| `IDResolver` | Cache-first, DB-fallback FK lookups (satisfies each module's dependency interface) |

### Entity Dependency Hierarchy

```
Level 0:  Zone    Group    EventType
Level 1:         Team ─────────────┐
Level 2:  Application ◄────────────┘ (Team FK + Zone FK)
Level 3:  ApiExposure   ApiSubscription   EventExposure   EventSubscription   PermissionSet ◄── Application FK
Level 4:  Approval   ApprovalRequest ◄── ApiSubscription FK
```

### Feature-Gated Modules

Some modules are only registered (and their CRD scheme only added to the manager) when a feature flag is enabled, via `<Feature>.IsEnabled()` (e.g. `cconfig.FeaturePubSub.IsEnabled()`) in `internal/bootstrap/bootstrap.go`:

| Feature flag        | Env var                             | Gated modules                                    |
|----------------------|--------------------------------------|---------------------------------------------------|
| `FeaturePubSub`      | `FEATURE_PUBSUB_ENABLED`             | `eventtype`, `eventexposure`, `eventsubscription`  |
| `FeaturePermission`  | `FEATURE_PERMISSION_ENABLED`         | `permissionset`                                    |
| `FeatureSpectre`     | `FEATURE_SPECTRE_ENABLED`            | `listener`, `listenerdelivery`                      |

When a flag is disabled, its modules are not registered with the controller manager and their CRDs are never watched or reconciled.

The Listener module watches `Listener`, `SpectreApplication`, `Application`, `ApiSubscription`, and `ApiExposure`. It resolves the observer through `SpectreApplication.spec.application`, stores the consumer and provider as application and team names, and optionally matches the consumer subscription and provider exposure by owner and exact base path. When the consumer subscription or provider exposure does not exist, for example because Spectre blocks the Listener or the consumer or provider application is deleted, the Listener is still persisted with `NULL` foreign keys and requeued until they appear. Only a missing observer Application keeps the Listener out of the database. The `statusPhase` is `BLOCKED` while Spectre's `Processing` condition has the reason `Blocked`. A Listener approval gate is a single `Approval` per `action`, enforced by a unique index on the Listener and action. A Listener whose SpectreApplication, consumer, or provider reference points to a namespace outside its environment is skipped and its projected row is removed. Spectre is disabled by default. The local Spectre overlay enables it through `controlplane-env`; other installations that include Spectre must set `FEATURE_SPECTRE_ENABLED=true` in `controlplane-env` or `projector-env`.

The ListenerDelivery module watches `SpectreApplication` and requeues the SpectreApplications that reference an `Application` when that Application changes, so a re-created Application gets its row back without a resync. It stores the delivery type and, matching it, either `spec.callback` or `status.sseUrl` as a `ListenerDelivery` row linked to the observer Application. The SSE URL changes only while the SpectreApplication is ready for its current generation; otherwise the last ready URL is kept. The row is removed when the SpectreApplication is deleted or can no longer be represented (application reference outside its environment, unknown delivery type). A missing observer Application is requeued as a missing dependency; a second SpectreApplication for the same Application is skipped with a clear reason.

## Adding a New Entity

Each entity lives in its own package under `domain/` with 4–5 files:

| File | Purpose |
|------|---------|
| `types.go` | DTO struct + identity key type |
| `translator.go` | Implements `Translator[T, D, K]` — maps K8s object to DTO |
| `repository.go` | Implements `Repository[K, D]` — ent upsert/delete logic |
| `deps.go` | Narrow dependency interface for FK resolution (ISP) |
| `module.go` | Exports a `Module` variable (single `TypedModule` struct literal) |

Then add one line to the module registry in `bootstrap/bootstrap.go`:

```go
var modules = []module.Module{
    // ...existing modules...
    yournewentity.Module,
}
```

## Error Handling

The runtime defines sentinel errors that control reconciler behavior:

| Error | Meaning | Reconciler Action |
|-------|---------|-------------------|
| `ErrSkipSync` | Object should not be synced | No requeue |
| `ErrDependencyMissing` | FK parent not yet synced | Requeue with backoff |
| `ErrDeleteKeyLost` | Cannot derive identity from delete event | Log warning, no requeue |
