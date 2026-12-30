# TechGuild Chat System (Week 6)

Real-time chat and communication module for TechGuild. It is a Go library embedded in the main backend (`backend/cmd/server/main.go`), not a separate process; the backend registers all 20 `/v1/communication/*` endpoints and runs the chat migrations and maintenance job at startup.

---

## Architecture

- **Transport:** Centrifugo v5 handles WebSocket connections, presence, and reconnects. Redis Pub/Sub provides multi-pod fanout.
- **Persistence:** PostgreSQL is the source of truth for channels, members, messages, reactions, and pins.
- **Authentication:** `AuthMiddlewareHuma` validates bearer JWT and checks the Redis token blacklist (fail-closed if Redis is unavailable).
- **Authorization:** Centrifugo subscription requests are proxied to `/v1/communication/centrifugo/subscribe-proxy`, which validates the proxy secret and verifies channel membership.
- **Channel creation hooks:** Quest acceptance calls `AutoCreateQuestChannel`; party creation and membership changes call `AutoCreatePartyChannel` and reconcile channel members.
- **File uploads:** `CLAMAV_ADDR` enables ClamAV scanning through `clamd` INSTREAM. Production uploads fail closed when `CLAMAV_ADDR` is unset; development uses an explicit local fallback. Files are stored in Cloudflare R2 using SigV4 (local disk fallback is development-only).
- **Search:** PostgreSQL full-text search uses a GIN index on `to_tsvector('simple', content_text)` with `plainto_tsquery`; non-PostgreSQL test drivers use an escaped `ILIKE` fallback.
- **Cleanup job:** `StartChatCleanupJob` runs daily and is stopped on server shutdown.

---

## Directory Structure

```text
chatSystem/
├── config/
│   └── config.go                   # Environment config, secret validation, limits, CLAMAV_ADDR
├── controllers/
│   ├── channel_controller.go       # Channel management endpoints
│   ├── temporary_channel_controller.go # Temporary pre-hire chat endpoints
│   ├── message_controller.go       # Message endpoints
│   ├── file_controller.go          # Multipart file upload endpoint
│   ├── reaction_controller.go      # Reaction endpoints
│   ├── pin_controller.go           # Pin endpoints
│   ├── search_controller.go        # Search endpoint
│   ├── centrifugo_controller.go    # Token issuance & subscribe proxy
│   └── errors.go                   # Generic 500 response helper
├── dto/                            # Request/response DTOs and Huma examples
├── jobs/
│   └── cleanup_job.go              # Daily maintenance (started by backend main)
├── middleware/
│   ├── auth.go                     # Huma JWT + Redis blacklist auth
│   └── proxy_auth.go               # Centrifugo subscribe-proxy authentication
├── models/
│   ├── communication.go            # GORM models and constraints
│   └── migrate.go                  # Auto-migration, indexes, GIN full-text index
├── routes/
│   └── routes.go                   # Huma registration for all 20 endpoints
├── services/
│   ├── centrifugo_service.go       # Centrifugo HTTP client, token issuance, proxy checks
│   ├── channel_service.go          # Channels, DM dedup, quest/party auto-creation, temporary list/info
│   ├── temporary_channel_service.go # Temporary pre-hire chat lifecycle and auto-close
│   ├── channel_access.go           # Shared channel access, writable guard, event helpers
│   ├── message_service.go          # Messages, edit window, tombstones, pagination
│   ├── file_service.go             # Validation, virus scanning, storage, file messages
│   ├── r2_storage.go               # Cloudflare R2 SigV4 uploads
│   ├── reaction_service.go         # Reactions
│   ├── pin_service.go              # Pinned messages
│   └── search_service.go           # Scoped message search
├── utils/
│   ├── centrifugo_jwt.go           # Centrifugo JWT builder
│   ├── context.go                  # Context key extractors
│   ├── cursor.go                   # Opaque pagination cursor codec
│   ├── validator.go                # Extension, size, and MIME validation
│   └── virus_scanner.go            # ClamAV, unavailable, and dev scanners
├── k8s/                            # Centrifugo Kubernetes manifests (secret-free ConfigMap)
├── terraform/                      # Centrifugo Terraform deployment
├── go.mod
└── go.sum
```

---

## API Endpoints (20)

### Channel Management
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/v1/communication/channels` | List user's channels grouped by type |
| `POST` | `/v1/communication/channels` | Create or return existing 1:1 DM channel |
| `GET` | `/v1/communication/channels/{id}` | Channel info and metadata |
| `GET` | `/v1/communication/channels/{id}/members` | List channel members with roles |
| `PATCH` | `/v1/communication/channels/{id}/mute` | Mute or unmute channel notifications |
| `POST` | `/v1/communication/temporary-chats` | Start or get client-owned pre-hire temporary chat for an application |
| `POST` | `/v1/communication/channels/{id}/end` | End temporary chat (client only; history becomes read-only) |

### Messages
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/v1/communication/channels/{id}/messages` | Cursor-paginated history with reactions/tombstones |
| `POST` | `/v1/communication/channels/{id}/messages` | Send message (`reply_to_id` supported) |
| `PATCH` | `/v1/communication/channels/{id}/messages/{msg_id}` | Edit within 5-minute window |
| `DELETE` | `/v1/communication/channels/{id}/messages/{msg_id}` | Soft delete with tombstone |

### Files
| Method | Endpoint | Description |
|---|---|---|
| `POST` | `/v1/communication/channels/{id}/files` | Multipart upload (`.pdf`, `.xml`, `.doc`, `.docx`, `.md`) with size/MIME checks and ClamAV scan |

### Reactions
| Method | Endpoint | Description |
|---|---|---|
| `POST` | `/v1/communication/channels/{id}/messages/{msg_id}/reactions` | Add emoji reaction |
| `DELETE` | `/v1/communication/channels/{id}/messages/{msg_id}/reactions/{reaction_id}` | Remove own reaction |

### Pinning
| Method | Endpoint | Description |
|---|---|---|
| `POST` | `/v1/communication/channels/{id}/messages/{msg_id}/pin` | Pin message |
| `DELETE` | `/v1/communication/channels/{id}/messages/{msg_id}/pin` | Unpin message |
| `GET` | `/v1/communication/channels/{id}/pinned` | List pinned messages |

### Search
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/v1/communication/search?q=` | Search messages scoped to member channels |

### Centrifugo Bridge
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/v1/communication/token` | Issue Centrifugo connection JWT |
| `POST` | `/v1/communication/centrifugo/subscribe-proxy` | Centrifugo subscription authorization hook |

---

## Database Tables (PostgreSQL)

1. **`communication_records`**: messages, file shares, and tombstones. Indexed by `(channel_id, created_at DESC)`, pinned-message partial index, and GIN full-text index `idx_comm_content_text_fts`.
2. **`message_reactions`**: unique `(message_id, user_id, emoji)`.
3. **`channel_members`**: unique `(channel_id, user_id)`.
4. **`chat_channels`**: quest/party/temporary/DM channel metadata with unique partial index on `dm_key` and unique index on `application_id` for temporary chats.

### Temporary Pre-Hire Chat
- One `temporary` channel per quest application (`temp-<application_id>`), separate from the post-hire `quest-<quest_id>` channel.
- Match rules: client-only start/end, application `pending`/`shortlisted`, quest `open`/`published`; members are the client and individual applicant (party application: applying party leader only).
- Ending makes the chat read-only (all mutations return `409`); history stays readable. Hire, reject, withdraw, and quest cancel auto-close affected temporary chats.
- `GET /v1/communication/channels` returns temporary chats in `temporary`, separate from `dm`, and includes counterpart/application context.

---

## Configuration

Loaded from environment / `.env` via `config.LoadConfig`:

- `CENTRIFUGO_API_URL`, `CENTRIFUGO_API_KEY`, `CENTRIFUGO_TOKEN_HMAC_SECRET_KEY`, `CENTRIFUGO_PROXY_SECRET`, `CENTRIFUGO_WS_URL`
- `JWT_ACCESS_SECRET` (or `JWT_SECRET`)
- `R2_ACCOUNT_ID`, `R2_REGION` (`auto` for Cloudflare R2, AWS region e.g. `ap-south-1` for S3), `R2_ENDPOINT` (optional override for MinIO/custom S3), `R2_ACCESS_KEY_ID`, `R2_ACCESS_KEY_SECRET`, `R2_BUCKET_NAME`, `R2_PUBLIC_URL`
- `CLAMAV_ADDR` (for example `clamav:3310`)
- `MAX_FILE_SIZE_BYTES` (default 25 MB)
- `CHAT_RATE_LIMIT_MESSAGES_PER_MIN` (default `60`), `CHAT_RATE_LIMIT_FILES_PER_MIN` (default `10`), `CHAT_RATE_LIMIT_SEARCH_PER_MIN` (default `30`) — Redis-backed per-user fixed-window limits, fail-closed (`503`) on Redis errors

Non-development environments fail startup when required chat secrets, `CLAMAV_ADDR`, or storage configuration (`R2_BUCKET_NAME`, `R2_PUBLIC_URL`, credentials, and endpoint) are missing. Production uploads fail closed when `CLAMAV_ADDR` is not configured.

---

## Running & Tests

The chat service is started by the main backend:

```bash
cd backend
go run ./cmd/server
```

Run focused chat tests:

```bash
cd chatSystem
go test ./services ./controllers ./utils ./middleware ./models ./routes ./jobs ./dto
```
