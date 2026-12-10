---
title: "SFTP approves opaque operation intents because its backend cannot be read"
status: proposed
date: 2026-12-10
origin: authored
domains: [sftp, common]
governs:
  - "sftp/internal/migration/**"
  - "sftp/cmd/sftp-operator/main.go"
---

## Context

[ADR-0006](./0006-backend-operators-share-one-change-pipeline.md) has every backend operator compare its desired state with what the backend holds. The reviewer then sees real differences.

The SFTP operator cannot do this. Its service client can create or update a user, update public keys and delete a user. It has no call to read them back. Migration Mode still has to hold unexpected SFTP writes for review.

## Decision

For each SFTP operation, the operator builds an intent: the operation name and a fingerprint of the request. The shared pipeline gates that intent like a difference. The comparison with the backend is the only step replaced.

```mermaid
flowchart LR
    O["SFTP operation"] --> I["Intent:<br/>name and fingerprint"]
    I --> G{"Shared gate"}
    G -->|blocked| S["Status shows<br/>the intent"]
    G -->|approved| W["Call SFTP service"]
```

- In `on` and `strict`, every write, deletion, key update and key cleanup needs an approval of its hash. `on` therefore behaves like `strict`, and there is no ignore list.
- The fingerprint covers the object and the request, so a changed request needs a new approval. Request contents are not recorded in the status.
- The mode flags, hash approval, status and the record of applied changes are the shared ones from [ADR-0006](./0006-backend-operators-share-one-change-pipeline.md).

Reviewers and users find the steps in [SFTP: Migration Mode](../architecture/sftp.mdx#migration-mode).

## Options considered

- **Opaque intent through the shared gate** (chosen): one approval flow for all operators, without a read call.
- **Compare with the backend, as the other operators do**: not possible, the SFTP service client has no read call.

## Consequences

- An approval shows that an operation was reviewed, not what it changes. The status holds no request contents, so a reviewer must check the object that caused it.
- The gate cannot detect that someone changed the SFTP service outside the operator.
- The SFTP endpoint is not part of the fingerprint. Changing it in an existing configuration does not invalidate an approval, so it must stay unchanged during the migration.
- If the SFTP service later offers a read call, SFTP can move to a real comparison and ignore list. That change supersedes this record.
