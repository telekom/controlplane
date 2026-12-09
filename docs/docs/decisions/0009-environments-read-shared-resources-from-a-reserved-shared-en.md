---
title: "Environments read shared resources from a reserved shared environment"
status: proposed
date: 2026-12-09
origin: authored
domains: [common, notification, admin]
governs:
  - "common/pkg/client/**"
  - "common/pkg/config/labels.go"
  - "notification/internal/handler/notification_handler.go"
  - "notification/internal/handler/notificationtemplate_handler.go"
  - "notification/internal/templatecache/**"
  - "notification/internal/controller/index.go"
  - "admin/internal/webhook/v1/environment_webhook.go"
---

## Context

[ADR-0002](./0002-environments-share-one-cluster-and-are-isolated-virtually.md) isolates environments: every resource belongs to exactly one environment, and the scoped client refuses to read a resource from another. Some resources should still be shared by several environments. NotificationTemplates are the first case. Today an operator has to copy the same template into every environment's namespace.

Notification templates already leak between environments by accident. The template cache is keyed by template name only, so two environments with a template of the same name overwrite each other. A template change also re-queues the Notifications of every environment. Sharing should be explicit, not a side effect.

## Decision

A reserved environment named `shared` holds the resources that every environment may read.

- **Labeled and placed like any environment.** Shared resources carry the label `env=shared` and live in the namespace `shared`. The controllers check them like any other resource.
- **Read only, opt in per kind.** A common helper first looks in the caller's own environment, then in `shared`. Only kinds on an allow list may fall back, starting with NotificationTemplate. The scoped client's `Get`, `List`, write and delete calls stay strict.
- **The environment wins over `shared`.** An environment can override a shared resource by creating one with the same name.
- **Nobody writes to `shared` for an environment.** Shared resources are managed by admins or GitOps, never by the controllers on an environment's behalf.
- **The name is reserved.** The Environment webhook rejects an Environment named `shared`.
- **Caches and watches know the environment.** The template cache is keyed by environment and name. A change to a template re-queues only Notifications in that template's environment. A change to a shared template re-queues the Notifications of every environment.

```mermaid
flowchart LR
    N["Notification<br/>in dev"] --> H["Shared lookup<br/>helper"]
    H -->|"1. env=dev"| D["Template<br/>in dev"]
    H -->|"2. fallback<br/>env=shared"| S["Template<br/>in shared"]
    H -.->|"refused"| P["Template<br/>in prod"]
```

[Rule 13](https://github.com/telekom/controlplane/blob/main/.agents/rules/13-environment-isolation.md) must allow the fallback helper and nothing else.

## Options considered

- **A reserved `shared` environment with fallback** (chosen): it keeps the label and namespace model of ADR-0002. A single extra lookup covers it, and environments can override shared resources. It works for other kinds later.
- **A label on the resource that lists the environments allowed to read it**: a label selector cannot express "my environment or listed in this label". Every list would need two queries or a new index. It also mixes who owns a resource with who may read it.
- **Cluster-scoped kinds, such as `ClusterNotificationTemplate`**: a clean split native to Kubernetes, but each shared kind needs a new API kind, controller and RBAC. Its resources carry no environment, against ADR-0002.
- **Copy resources into every environment**: needs no code change, but every copy has to be kept in sync by hand, and copies drift.

## Consequences

- `shared` can never be used as a real environment name.
- A change to a shared resource affects every environment at once. A broken shared template breaks notifications everywhere that has no override.
- Each new shared kind needs its own decision to add it to the allow list. It also needs its cache and watches to handle the environment.
