---
title: "A blocked Route is completed by its subscriptions, not approved"
status: proposed
date: 2026-12-08
origin: authored
domains: [api, gateway]
governs:
  - "api/internal/handler/apiexposure/handler.go"
  - "api/internal/handler/apisubscription/handler.go"
  - "api/internal/handler/util/getters.go"
  - "gateway/internal/handler/route/handler.go"
---

## Context

In Migration Mode, the Gateway operator blocks a Route whose Kong changes differ from what Kong holds ([ADR-0005](./0005-the-gateway-operator-checks-kong-changes-before-writing-them.md)). A Route lets in the consumers of the API subscriptions that reach it. Kong already lets in every consumer the legacy operator configured.

While API exposures and subscriptions are being applied, a Route sees only some of its subscribers. Its changes would remove the others from Kong, so it is blocked. Approving it then would cut off API consumers that still use the API.

Subscriptions also wait on the Route. If one waits for the Route before registering, the Route never sees all its subscribers. The only exit is then an approval that removes consumers.

## Decision

A Route blocked on missing subscribers is not approved. It completes on its own once every approved subscription is applied, because its changes then match Kong. Migration Mode exists so that nothing is applied partially.

```mermaid
flowchart LR
    S["API subscription"] -->|"registers<br/>without waiting"| C["Consumer of<br/>the Route"]
    C -->|"all present"| R["Route ready,<br/>no approval"]
    R -.->|"waits for"| C
```

To keep this possible, a subscription must register with its Route without waiting for anything Migration Mode can block:

- An API exposure becomes ready without waiting for its Routes or Zones. A Zone is not ready while its own Routes are blocked.
- An API subscription registers with its Route before it waits for the Route to be ready.
- While a new feature flag of the API operator is on, exposures and subscriptions do not wait for an Application to be ready. They need only its client ID, which is set even while the Application is blocked.

The one thing a subscription waits for is its approval. Approvals are not granted for the migration; another component syncs their state from the legacy system:

- A subscription approved in the legacy system is granted by the sync and then registers.
- A subscription not approved there stays blocked; Kong does not let it in either.

So a Route completes once its approvals are synced.

## Options considered

- **Let the subscriptions complete the Route** (chosen): no consumer is removed from Kong, and no approval is needed.
- **Approve the blocked Route**: removes consumers whose subscriptions are not applied yet, the partial apply Migration Mode prevents.
- **List the consumer changes as expected**: lets the same partial apply through unreviewed.
- **Grant every subscription for the migration**: lets in consumers the legacy system never approved.
- **Make an API exposure wait until its Routes are ready**: the Route waits for subscriptions that wait for the exposure; only a destructive approval ends it.

## Consequences

- Until all subscriptions of an API are applied, its Routes and subscriptions are not ready.
- A subscription waiting for its approval sync keeps its Route blocked until the sync arrives. Never approve the Route around it.
- With the flag on, a blocked Application no longer holds up the Routes of its exposures and subscriptions.
- A Route recreated under its name while its deletion awaits approval stays stuck. This rare case is resolved by removing its finalizer by hand.
