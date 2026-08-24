# Shenzhen Light Mitigation Service

A Go backend for handling residential light-impact complaints around public sports facilities. It tracks a complaint from resident intake through field measurement, mitigation planning, fixture work, professional verification, and the resident feedback window.

## Runtime model

The service uses SQLite in WAL mode with foreign keys, serializable units of work, optimistic versions, durable idempotency records, and an outbox worker with expiring leases. The schema is migrated during startup and remains durable across process restarts.

Roles are intentionally separated:

- `resident_liaison`: submits and follows complaints for an assigned residential zone.
- `officer`: assigns cases, approves mitigation plans, and closes verification rounds.
- `inspector`: records and publishes field measurements and performs verification.
- `operator`: proposes plans and claims fixture work under a bounded lease.
- `admin`: manages users, facilities, residential zones, and fixtures.

The complaint lifecycle is:

```text
submitted -> triaged -> surveying -> mitigation_planned -> executing
          -> verifying -> resolved
                       \-> reopened -> surveying
```

## Requirements

- Go 1.23 or later in the Go 1.23 toolchain line
- Docker 24 or later for container execution
- No external database is required

## Local startup

Set a bootstrap administrator on the first launch:

```bash
export LIGHT_BOOTSTRAP_ADMIN_EMAIL=admin@example.com
export LIGHT_BOOTSTRAP_ADMIN_PASSWORD='replace-with-a-long-local-password'
go run ./cmd/server
```

The service listens on `:8080`. Liveness is at `/livez`; readiness checks database connectivity and the applied schema at `/readyz`.

Create a session:

```bash
curl -sS http://127.0.0.1:8080/v1/session \
  -H 'Content-Type: application/json' \
  -d '{"email":"admin@example.com","password":"replace-with-a-long-local-password"}'
```

Use the returned token as `Authorization: Bearer <token>`. Mutating complaint intake and reopening endpoints also require an `Idempotency-Key` header.

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `LIGHT_ADDR` | `:8080` | HTTP listen address |
| `LIGHT_DATABASE_URL` | SQLite file under `data/` | SQLite DSN and pragmas |
| `LIGHT_SESSION_TTL` | `12h` | Session lifetime |
| `LIGHT_WORKER_INTERVAL` | `2s` | Outbox poll interval |
| `LIGHT_WORKER_LEASE` | `30s` | Durable job lease |
| `LIGHT_WORKER_TIMEOUT` | `20s` | Per-job context deadline |
| `LIGHT_WORKER_BATCH_SIZE` | `20` | Maximum jobs claimed per poll |
| `LIGHT_WORKER_COUNT` | `4` | Maximum parallel handlers |
| `LIGHT_SHUTDOWN_TIMEOUT` | `10s` | HTTP graceful shutdown window |
| `LIGHT_LOG_LEVEL` | `info` | JSON log level |
| `LIGHT_BOOTSTRAP_ADMIN_EMAIL` | empty | Optional first administrator |
| `LIGHT_BOOTSTRAP_ADMIN_PASSWORD` | empty | Password paired with bootstrap email |

Bootstrap credentials are only used to create a missing administrator. They do not overwrite an existing account.

## Verification

```bash
make fmt
make vet
make test
make test-race
make build
```

The tests cover state transitions, authorization, measurement aggregation, verification decisions, transaction rollback, database restart recovery, optimistic concurrency, action leases, outbox retries, dead-letter behavior, and bounded worker concurrency.

## Docker

Build and run the Linux image:

```bash
docker compose up --build
```

The runtime image is non-root, persists the SQLite database in the `light-data` volume, and exposes a readiness-based health check. Change the example bootstrap password before using the compose file outside local development.

## API workflow

1. Create users for the operational roles through `POST /v1/admin/users`.
2. Create a facility, residential zone, and its fixtures through the admin endpoints.
3. Submit a complaint through `POST /v1/cases` with an idempotency key.
4. Assign the complaint, start a measurement, add at least three readings, and publish it.
5. Propose a mitigation plan with one or more fixture actions, obtain operator acceptance, then officer approval.
6. Each action is claimed by its operator and completed before its lease expires. Completion atomically updates the physical fixture state and action state.
7. Start and complete a verification round. A round only passes when the observed lux is within the approved threshold and the resident agrees.
8. A resolved case remains eligible for resident reopening for fourteen days.

All responses are JSON except successful no-content operations. Domain validation maps to `422`, authentication to `401`, authorization to `403`, missing resources to `404`, optimistic/state/lease conflicts to `409`, and dependency failures to `503`.
