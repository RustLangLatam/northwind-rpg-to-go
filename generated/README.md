# northwind-ibmi-rpg-legacy-application

Generated microservices in Go over GRPC.

## Services (13)

- **nw500r** — owns: TABLE:CODTBL
- **nw600r** — owns: DATA_AREA:NWNXTORD, TABLE:ORDDTL
- **nw620r** — (no owned resources recorded)
- **nw700r** — (no owned resources recorded)
- **nw520r** — owns: TABLE:CUSDEM
- **nw200r** — owns: TABLE:EMPMST, TABLE:EMPNOT
- **nw510r** — owns: TABLE:EMPTER
- **nw100r** — owns: LOCAL_DATA_AREA:*LDA, TABLE:CUSMST
- **nw190r** — (no owned resources recorded)
- **nw400r** — owns: DATA_AREA:NWNXTPRD
- **nw490r** — (no owned resources recorded)
- **nw610r** — (no owned resources recorded)
- **nw300r** — owns: TABLE:SUPMST

## Architecture

Each service follows the **hexagonal (ports & adapters)** architecture:

- `domain` — entities and business rules (no framework dependencies)
- `application` — use cases orchestrating the domain
- `ports` — interfaces (inbound/outbound boundaries)
- `infrastructure` — adapters: persistence, transport, config

**Layout:** `core/services/<service>/{domain,application,ports,infrastructure}`

**Topology:** microservices — N independent gRPC services fronted by an HTTP/JSON **api-gateway** (gRPC→JSON transcoder, `api-gateway/cmd/gateway`).

## Technologies

- **Language:** Go
- **Protocol:** gRPC
- **Framework / transport:** grpc-go
- **Database:** Db2 for i (existing schema, no database container) (driver: db2access over the i400 host-server driver (github.com/RustLangLatam/i400))
  - The customer's Db2 for i schema is used as it is: no DDL, no migrations, no seed data and no database container are shipped.
  - Connection settings are environment variables, listed with placeholders in each service's `.env.example` and in the Configuration table below.
  - `DB2_LIBRARY` is required: it is the default schema, and an unqualified table resolves in it. One library replaces the job's library list (`*LIBL`): a table in another library needs a qualified name.
  - `DB2_COMMIT_MODE` is required (`*NONE`, `*CHG`, `*CS`, `*ALL` or `*RR`). Each `.env.example` gives the mode the source implies, with its evidence, or says how to choose one. A library made with CRTLIB is not journaled: any mode above `*NONE` needs every file the service writes journaled (`CRTJRNRCV`, `CRTJRN`, `STRJRNPF`), otherwise the service refuses to start with SQL7008. `*ALL` and `*RR` on a program that only reads hold read locks until a COMMIT it never issues.
  - `DB2_CCSID` ships as `SET_ME` and the service refuses to start until it is set: the DEFAULT CCSID of your IBM i job (273 on PUB400, 37 for US English and for a job whose CCSID is 65535; ask the operator). A character column without a CCSID clause takes it, and the host stores X'3F' without an error for a character it lacks; the service refuses such text before sending, and refuses to start when the value is not the one the host reports. `0` is the explicit opt-out: only 7-bit ASCII is accepted in those columns. 65535, 1200, 1208 and 13488 are refused.
  - `DB2_CA_FILE` empty verifies the host certificate against the system roots; a private CA is a PEM file (see `deploy/<service>/db2-ca/`). `DB2_MIN_PASSWORD_LEVEL` (default 2, 2 to 4) refuses a host that announces the DES password level.
- **Build/test gate:** `go build ./...` + `go test ./...`

_Go toolchain: the `go` line of `go.mod` is the minimum Go version. The platform's `toolchain go1.27.5` patch pin is dropped from this go.mod, and the image and the gates build with `GOTOOLCHAIN=local`. A local build uses the Go you have installed (1.27 or newer); set `GOTOOLCHAIN=go1.27.4` to build with the exact patch release._

_Exact language/framework versions are pinned in the stack's manifest (go.mod / pyproject.toml / package.json / Cargo.toml / pom.xml / Gemfile / .csproj / CMakeLists.txt)._

## Install and run

### Prerequisites

- Go 1.27.0 or newer (the `go` line of `go.mod`), only to build or test outside Docker.
- Docker with the compose plugin (`docker compose`). The images build offline from `vendor/`; the only download is the base images, pinned by digest (Offline installation below).
- An IBM i whose database host server the containers can reach: port 9471 (TLS, the default, with a certificate the services verify) or 8471 (plaintext, only with `DB2_ALLOW_PLAINTEXT=true`).
- A user profile for `DB2_USER` with *USE authority on the library `DB2_LIBRARY` and on the files the services read, and *CHANGE on the files they write.
- Journaling of every file a service writes when its `DB2_COMMIT_MODE` is above `*NONE` (`CRTJRNRCV`, `CRTJRN`, `STRJRNPF`); without it the service refuses to start (SQL7008).
- The CA that signed the host server certificate, when it is not in the system roots: its PEM in `deploy/<service>/db2-ca/` and `DB2_CA_FILE` (see the README there).

### Secrets and certificates

None of these ship; create them before the first start.

- **nw100r**: `cp deploy/nw100r/secret.env.example deploy/nw100r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw100r/tls/`; a metrics bearer token as the file `token` in `deploy/nw100r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw100r/db2-ca/` (see the README there).
- **nw190r**: `cp deploy/nw190r/secret.env.example deploy/nw190r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw190r/tls/`; a metrics bearer token as the file `token` in `deploy/nw190r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw190r/db2-ca/` (see the README there).
- **nw200r**: `cp deploy/nw200r/secret.env.example deploy/nw200r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw200r/tls/`; a metrics bearer token as the file `token` in `deploy/nw200r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw200r/db2-ca/` (see the README there).
- **nw300r**: `cp deploy/nw300r/secret.env.example deploy/nw300r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw300r/tls/`; a metrics bearer token as the file `token` in `deploy/nw300r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw300r/db2-ca/` (see the README there).
- **nw400r**: `cp deploy/nw400r/secret.env.example deploy/nw400r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw400r/tls/`; a metrics bearer token as the file `token` in `deploy/nw400r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw400r/db2-ca/` (see the README there).
- **nw490r**: `cp deploy/nw490r/secret.env.example deploy/nw490r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw490r/tls/`; a metrics bearer token as the file `token` in `deploy/nw490r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw490r/db2-ca/` (see the README there).
- **nw500r**: `cp deploy/nw500r/secret.env.example deploy/nw500r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw500r/tls/`; a metrics bearer token as the file `token` in `deploy/nw500r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw500r/db2-ca/` (see the README there).
- **nw510r**: `cp deploy/nw510r/secret.env.example deploy/nw510r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw510r/tls/`; a metrics bearer token as the file `token` in `deploy/nw510r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw510r/db2-ca/` (see the README there).
- **nw520r**: `cp deploy/nw520r/secret.env.example deploy/nw520r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw520r/tls/`; a metrics bearer token as the file `token` in `deploy/nw520r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw520r/db2-ca/` (see the README there).
- **nw600r**: `cp deploy/nw600r/secret.env.example deploy/nw600r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw600r/tls/`; a metrics bearer token as the file `token` in `deploy/nw600r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw600r/db2-ca/` (see the README there).
- **nw610r**: `cp deploy/nw610r/secret.env.example deploy/nw610r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw610r/tls/`; a metrics bearer token as the file `token` in `deploy/nw610r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw610r/db2-ca/` (see the README there).
- **nw620r**: `cp deploy/nw620r/secret.env.example deploy/nw620r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw620r/tls/`; a metrics bearer token as the file `token` in `deploy/nw620r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw620r/db2-ca/` (see the README there).
- **nw700r**: `cp deploy/nw700r/secret.env.example deploy/nw700r/secret.env` and fill it in; `tls.crt` and `tls.key` in `deploy/nw700r/tls/`; a metrics bearer token as the file `token` in `deploy/nw700r/metrics/`; for a private CA of the database host, its PEM in `deploy/nw700r/db2-ca/` (see the README there).
- **api-gateway**: `tls.crt` and `tls.key` in `deploy/api-gateway/tls/`, and the CA of the services' certificates as `ca.crt` in `deploy/api-gateway/upstream-ca/` (each service certificate carries its compose hostname).

Compose reads these from a `.env` file next to `docker-compose.yaml` (or the shell) and refuses to start while one is empty. The file holds secrets: create it once, readable by you only:

```sh
umask 077
echo "SCREEN_STATE_KEY=$(openssl rand -base64 32)" >> .env
```

`SCREEN_STATE_KEY` signs the screen state the services hand to the client between screens; it never leaves the services. Every service of a deployment uses the same value; changing it invalidates the screens in progress.


### Environment variables

Every variable the services read, from their `.env.example` files or, where none ships, the `environment:` blocks of `docker-compose.yaml`:

| Variable | Services | Note |
| --- | --- | --- |
| `AUTH_TOKEN_ALLOW_ANY_AUDIENCE` | all | true accepts a token for any audience: an explicit opt-out |
| `AUTH_TOKEN_AUDIENCE` | all | the token audience must match (the service name; change it to your audience) |
| `AUTH_TOKEN_CLOCK_SKEW` | all | tolerated clock difference with the token issuer (at most 2m) |
| `AUTH_TOKEN_ISSUER` | all | when set, the token issuer must match it |
| `AUTH_TOKEN_MAX_LIFETIME` | all | a token that expires later than this from now is refused; keep it at least the issuer's access token lifetime |
| `AUTH_TOKEN_PUBLIC_KEY` | all | REQUIRED in token mode: Ed25519 public key of the token issuer, 64 hex characters (not a secret) |
| `AUTH_TOKEN_REQUIRED_SCOPES` | all | token mode: comma list of scopes every token must carry; empty requires none |
| `AUTH_TOKEN_SCHEMA` | all | JWT or Paseto |
| `DB2_ALLOW_PLAINTEXT` | all | true only for a plaintext host server (port 8471); never with port 9471. |
| `DB2_CA_FILE` | all | PEM file with the CA that signed the host's certificate. Empty = the system roots. |
| `DB2_CCSID` | all | Default CCSID of your IBM i job, REQUIRED (273 on PUB400, 37 for US English or a 65535 job; |
| `DB2_COMMIT_MODE` | all | Commitment control, REQUIRED (no default). |
| `DB2_CONN_MAX_IDLE_TIME` | all | Idle time before a connection is closed, a Go duration from 10s up to the lifetime. |
| `DB2_CONN_MAX_LIFETIME` | all | Lifetime of one connection, a Go duration from 1m to 24h. |
| `DB2_HOST` | all |  |
| `DB2_LIBRARY` | all | Library (schema) that holds your tables; also the default for unqualified names. |
| `DB2_MAX_IDLE_CONNS` | all | Idle connections kept open (0 = none; never above DB2_MAX_OPEN_CONNS). |
| `DB2_MAX_LIMIT` | all | Largest limit a query may ask for itself (default 100000, at most 1000000). |
| `DB2_MAX_OPEN_CONNS` | all | Pool bound: each open connection is one IBM i host job (1 to 256). The bound is per |
| `DB2_MAX_ROWS` | all | Row cap of a query with no limit of its own (at most 1000000). |
| `DB2_MIN_PASSWORD_LEVEL` | all | Lowest password level (QPWDLVL) the host may announce: 2, 3 or 4 (default 2: SHA-1 or |
| `DB2_PASSWORD` | all | Keep the password in single quotes: the file is sourced by the shell. |
| `DB2_PORT` | all | 9471 is the TLS host server (the default, with a verified certificate). |
| `DB2_QUERY_TIMEOUT` | all | Deadline of one statement, a Go duration (at most 1h). |
| `DB2_SERVER_NAME` | all | Name the certificate must carry (empty when it is DB2_HOST). |
| `DB2_USER` | all |  |
| `GRPC_ALLOW_PLAINTEXT` | all | true serves without TLS: local development only, never in a deployment; the bind is then 127.0.0.1 |
| `GRPC_ALLOW_PLAINTEXT_REMOTE` | all | true lets plaintext bind a non-loopback GRPC_HOST: bearer tokens then travel in clear; never in a deployment |
| `GRPC_AUTH_MODE` | all | token (platform access token) or mtls (needs GRPC_TLS_CLIENT_CA_FILE) |
| `GRPC_DEFAULT_TIMEOUT` | all | deadline applied when the caller sends none |
| `GRPC_HOST` | all | Every variable the runtime reads, with its safe default. Empty values marked |
| `GRPC_MAX_CONCURRENT_STREAMS` | all | concurrent streams per connection |
| `GRPC_MAX_RECV_MSG_BYTES` | all | largest accepted request message |
| `GRPC_MTLS_ALLOWED_CLIENTS` | all | REQUIRED in mtls mode: comma list of dns:NAME or uri:URI entries (cn:NAME is deprecated), e.g. dns:billing.internal,uri:spiffe://corp/billing |
| `GRPC_PORT` | all | gRPC port |
| `GRPC_TLS_CERT_FILE` | all | server certificate (PEM), from the Secret nw100r-tls; TLS is required |
| `GRPC_TLS_CLIENT_CA_FILE` | all | set to /etc/nw100r/tls/ca.crt to require client certificates (mTLS) |
| `GRPC_TLS_KEY_FILE` | all | server key (PEM), from the same Secret |
| `LOG_FORMAT` | all |  |
| `LOG_LEVEL` | all | Logging |
| `METRICS_ALLOW_UNAUTHENTICATED` | all | true serves /metrics with no token beyond loopback: only behind a NetworkPolicy that limits who can scrape it |
| `METRICS_BEARER_TOKEN_FILE` | all | file holding the bearer token (16+ bytes) /metrics requires; /health and /readyz stay open; REQUIRED where METRICS_HOST is not loopback |
| `METRICS_HOST` | all | bind of the /health, /readyz and /metrics listener |
| `METRICS_PORT` | all | port of that listener |
| `NW620R_OUTPUT_DIR` | nw620r | Optional: unset = the code's default; remove the # to set it. |
| `NW700R_REPORT_DIR` | nw700r | Optional: reuse (default) or discard (pkg/db2access) |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | all | OTLP/HTTP collector; empty turns tracing off |
| `OTEL_EXPORTER_OTLP_INSECURE` | all | true allows http:// to a collector that is not on loopback |
| `OTEL_SERVICE_NAME` | all | service name on every span |
| `PRINT_OUTPUT_DIR` | nw600r, nw610r | Optional: unset = the code's default; remove the # to set it. |
| `READYZ_CACHE_TTL` | all | how long a readiness result is reused |
| `SCREEN_STATE_KEY` | nw100r, nw190r, nw200r, nw300r, nw400r, nw490r, nw500r, nw510r, nw520r, nw600r, nw610r | REQUIRED: base64 of 32 random bytes, the same value in every replica; changing it invalidates open screens. Generate it with: openssl rand -base64 32 (pkg/screenstate) |
| `SERVICE_TIME_ZONE` | all | REQUIRED: IANA zone of the source system (COBOL dates are local), e.g. Europe/Madrid; never UTC by default |
| `SHUTDOWN_TIMEOUT` | all | bound of the graceful stop |

### Build

```sh
make          # every binary of the tree
make test     # go test ./...
```

### Offline installation

`vendor/` holds every Go package the tree imports (`vendor/modules.txt` lists the modules; each was checked against `go.sum` when this tree was assembled, `go build` does not re-check the files), so building needs no network: the Dockerfiles and the Makefiles build with `GOFLAGS=-mod=vendor GOPROXY=off`. Outside Docker:

```sh
GOFLAGS=-mod=vendor GOPROXY=off go build ./...
```

The only external fetch is these images, by the digest the Dockerfiles and `docker-compose.yaml` pin:

- `gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab`
- `golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50`

On a host with registry access, pull them for the target platform (`linux/amd64` here, the Makefile's default; change it for another) and save them into one bundle; copy it with this tree to the air-gapped host, load it there and build without pulling:

```sh
docker pull --platform linux/amd64 gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
docker pull --platform linux/amd64 golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50
docker save -o images.tar gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50
# on the air-gapped host, next to docker-compose.yaml:
docker load -i images.tar
docker compose up --build --pull never
```

A loaded image keeps its digest only in the containerd image store (`docker info` lists `driver-type: io.containerd.snapshotter.v1`). With the classic store, push the images to a registry inside the site instead and point the `FROM` lines and `image:` keys at it, keeping the digests.

### Run with docker compose

```sh
docker compose up --build
```

| Container | Port on 127.0.0.1 |
| --- | --- |
| api-gateway | 8080 (HTTPS) |
| nw100r | 50051 |
| nw190r | 50052 |
| nw200r | 50053 |
| nw300r | 50054 |
| nw400r | 50055 |
| nw490r | 50056 |
| nw500r | 50057 |
| nw510r | 50058 |
| nw520r | 50059 |
| nw600r | 50060 |
| nw610r | 50061 |
| nw620r | 50062 |
| nw700r | 50063 |

`deploy/README.md` has the runtime settings, the network exposure and the metrics ports. Kubernetes manifests for every service are in `deploy/<service>/k8s/`; `deploy/README.md` lists the commands.

### Calling the api-gateway

Every request carries a bearer token from your token issuer: the services verify it with `AUTH_TOKEN_PUBLIC_KEY`, and its `aud` must name each service it calls. Request and response bodies are the proto messages in JSON; `docs/openapi.yaml` has their schemas.

```sh
TOKEN=...       # your bearer token
GATEWAY_CA=...  # PEM of the CA that signed the gateway certificate
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw100r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw190r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw200r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw300r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw400r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw490r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw500r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw510r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw520r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw600r
curl --cacert "$GATEWAY_CA" -H "Authorization: Bearer $TOKEN" https://localhost:8080/screens/nw610r
```

Routes (72):

| Method | Path | Operation |
| --- | --- | --- |
| GET | `/screens/nw100r` | `Nw100RScreen_DescribeScreen` |
| POST | `/screens/nw100r/_resume` | `Nw100RScreen_Resume` |
| POST | `/screens/nw100r/dltrec` | `Nw100RScreen_Dltrec` |
| POST | `/screens/nw100r/dtlrec` | `Nw100RScreen_Dtlrec` |
| POST | `/screens/nw100r/fmt01` | `Nw100RScreen_Fmt01` |
| POST | `/screens/nw100r/sflctl` | `Nw100RScreen_Sflctl` |
| POST | `/screens/nw100r/sflrec` | `Nw100RScreen_Sflrec` |
| GET | `/screens/nw190r` | `Nw190RScreen_DescribeScreen` |
| POST | `/screens/nw190r/w1ctl` | `Nw190RScreen_W1Ctl` |
| POST | `/screens/nw190r/w1sfl` | `Nw190RScreen_W1Sfl` |
| GET | `/screens/nw200r` | `Nw200RScreen_DescribeScreen` |
| POST | `/screens/nw200r/_resume` | `Nw200RScreen_Resume` |
| POST | `/screens/nw200r/dltrec` | `Nw200RScreen_Dltrec` |
| POST | `/screens/nw200r/dtlrec` | `Nw200RScreen_Dtlrec` |
| POST | `/screens/nw200r/fmt01` | `Nw200RScreen_Fmt01` |
| POST | `/screens/nw200r/notrec` | `Nw200RScreen_Notrec` |
| POST | `/screens/nw200r/sflctl` | `Nw200RScreen_Sflctl` |
| POST | `/screens/nw200r/sflrec` | `Nw200RScreen_Sflrec` |
| GET | `/screens/nw300r` | `Nw300RScreen_DescribeScreen` |
| POST | `/screens/nw300r/dltrec` | `Nw300RScreen_Dltrec` |
| POST | `/screens/nw300r/dtlrec` | `Nw300RScreen_Dtlrec` |
| POST | `/screens/nw300r/fmt01` | `Nw300RScreen_Fmt01` |
| POST | `/screens/nw300r/sflctl` | `Nw300RScreen_Sflctl` |
| POST | `/screens/nw300r/sflrec` | `Nw300RScreen_Sflrec` |
| GET | `/screens/nw400r` | `Nw400RScreen_DescribeScreen` |
| POST | `/screens/nw400r/dltrec` | `Nw400RScreen_Dltrec` |
| POST | `/screens/nw400r/dtlrec` | `Nw400RScreen_Dtlrec` |
| POST | `/screens/nw400r/fmt01` | `Nw400RScreen_Fmt01` |
| POST | `/screens/nw400r/sflctl` | `Nw400RScreen_Sflctl` |
| POST | `/screens/nw400r/sflrec` | `Nw400RScreen_Sflrec` |
| GET | `/screens/nw490r` | `Nw490RScreen_DescribeScreen` |
| POST | `/screens/nw490r/w1ctl` | `Nw490RScreen_W1Ctl` |
| POST | `/screens/nw490r/w1sfl` | `Nw490RScreen_W1Sfl` |
| GET | `/screens/nw500r` | `Nw500RScreen_DescribeScreen` |
| POST | `/screens/nw500r/dtlrec` | `Nw500RScreen_Dtlrec` |
| POST | `/screens/nw500r/fmt01` | `Nw500RScreen_Fmt01` |
| POST | `/screens/nw500r/sflctl` | `Nw500RScreen_Sflctl` |
| POST | `/screens/nw500r/sflrec` | `Nw500RScreen_Sflrec` |
| GET | `/screens/nw510r` | `Nw510RScreen_DescribeScreen` |
| POST | `/screens/nw510r/addrec` | `Nw510RScreen_Addrec` |
| POST | `/screens/nw510r/fmt01` | `Nw510RScreen_Fmt01` |
| POST | `/screens/nw510r/sflctl` | `Nw510RScreen_Sflctl` |
| POST | `/screens/nw510r/sflrec` | `Nw510RScreen_Sflrec` |
| GET | `/screens/nw520r` | `Nw520RScreen_DescribeScreen` |
| POST | `/screens/nw520r/addrec` | `Nw520RScreen_Addrec` |
| POST | `/screens/nw520r/fmt01` | `Nw520RScreen_Fmt01` |
| POST | `/screens/nw520r/sflctl` | `Nw520RScreen_Sflctl` |
| POST | `/screens/nw520r/sflrec` | `Nw520RScreen_Sflrec` |
| GET | `/screens/nw600r` | `Nw600RScreen_DescribeScreen` |
| POST | `/screens/nw600r/_resume` | `Nw600RScreen_Resume` |
| POST | `/screens/nw600r/hdrrec` | `Nw600RScreen_Hdrrec` |
| POST | `/screens/nw600r/linrec` | `Nw600RScreen_Linrec` |
| GET | `/screens/nw610r` | `Nw610RScreen_DescribeScreen` |
| POST | `/screens/nw610r/dspftr` | `Nw610RScreen_Dspftr` |
| POST | `/screens/nw610r/fmt01` | `Nw610RScreen_Fmt01` |
| POST | `/screens/nw610r/linctl` | `Nw610RScreen_Linctl` |
| POST | `/screens/nw610r/linsfl` | `Nw610RScreen_Linsfl` |
| POST | `/screens/nw610r/sflctl` | `Nw610RScreen_Sflctl` |
| POST | `/screens/nw610r/sflrec` | `Nw610RScreen_Sflrec` |
| POST | `/v1/nw100rs:nw100r` | `Nw100RService_Nw100R` |
| POST | `/v1/nw190rs:nw190r` | `Nw190RService_Nw190R` |
| POST | `/v1/nw200rs:nw200r` | `Nw200RService_Nw200R` |
| POST | `/v1/nw300rs:nw300r` | `Nw300RService_Nw300R` |
| POST | `/v1/nw400rs:nw400r` | `Nw400RService_Nw400R` |
| POST | `/v1/nw490rs:nw490r` | `Nw490RService_Nw490R` |
| POST | `/v1/nw500rs:nw500r` | `Nw500RService_Nw500R` |
| POST | `/v1/nw510rs:nw510r` | `Nw510RService_Nw510R` |
| POST | `/v1/nw520rs:nw520r` | `Nw520RService_Nw520R` |
| POST | `/v1/nw600rs:nw600r` | `Nw600RService_Nw600R` |
| POST | `/v1/nw610rs:nw610r` | `Nw610RService_Nw610R` |
| POST | `/v1/nw620rs:nw620r` | `Nw620RService_Nw620R` |
| POST | `/v1/nw700rs:nw700r` | `Nw700RService_Nw700R` |

### Tests

`go build ./...` + `go test ./...`

## Declared differences from the original

The generated code declares 18 `PORT-GAP` (behaviour of the original that the port does not reproduce) and 93 `PORT-NOTE` (a deliberate or verified difference); each comment at the place named explains it in full.

| Kind | Service | Summary | Where |
| --- | --- | --- | --- |
| PORT-NOTE | nw100r | Each key press is one call; the RPG loop is kept in the sealed state | `core/services/nw100r/application/service.go:30` |
| PORT-NOTE | nw100r | LR ends the program with next return | `core/services/nw100r/application/service.go:35` |
| PORT-GAP | nw100r | Subfile pages are read again from the file, not kept from the load | `core/services/nw100r/application/service.go:256` |
| PORT-NOTE | nw100r | FMT01 has no input to read | `core/services/nw100r/application/service.go:300` |
| PORT-NOTE | nw100r | MOVEL into D1MODE keeps the characters it does not reach | `core/services/nw100r/application/service.go:563` |
| PORT-NOTE | nw100r | The local data area travels in the request and the response | `core/services/nw100r/application/service.go:709` |
| PORT-NOTE | nw100r | UPDATE of a record read earlier is optimistic, with no lock held across the screen | `core/services/nw100r/application/service.go:811` |
| PORT-NOTE | nw100r | A WRITE that meets a duplicate key stops the RPG program; the port answers AlreadyExists | `core/services/nw100r/application/service.go:860` |
| PORT-NOTE | nw100r | DLTREC tests only F12 | `core/services/nw100r/application/service.go:901` |
| PORT-NOTE | nw100r | UDATE is MMDDYY because the control specification says DATEDIT(*MDY) | `core/services/nw100r/domain/customer.go:64` |
| PORT-NOTE | nw100r | Indicators 40 to 57 are static and outlive the screen that set them | `core/services/nw100r/domain/customer.go:97` |
| PORT-NOTE | nw100r | With several ERRMSG indicators on, the first field's message shows | `core/services/nw100r/domain/customer.go:116` |
| PORT-NOTE | nw100r | CHECK sets 54 and 57 when a character is outside VALID | `core/services/nw100r/domain/customer.go:141` |
| PORT-GAP | nw100r | The job user of the PSDS is the authenticated caller's subject | `core/services/nw100r/infrastructure/platform/user.go:14` |
| PORT-NOTE | nw100r | The logical file CUSMSTL1 is read as CUSMST ordered by name and arrival | `core/services/nw100r/infrastructure/repositories/db2_customer_repository.go:142` |
| PORT-NOTE | nw100r | The 'D' customers are filtered in the statement | `core/services/nw100r/infrastructure/repositories/db2_customer_repository.go:147` |
| PORT-NOTE | nw100r | A lock timeout is Aborted | `core/services/nw100r/infrastructure/repositories/db2_customer_repository.go:183` |
| PORT-GAP | nw190r | A called NW190R cannot wait for a user's choice | `core/services/nw190r/application/service.go:101` |
| PORT-GAP | nw190r | National characters cannot go through rpgops.Char | `core/services/nw190r/domain/domain.go:78` |
| PORT-NOTE | nw190r | CUSMSTL1 is read as CUSMST ordered by CMNAME and arrival | `core/services/nw190r/infrastructure/repositories/db2_customer_repository.go:68` |
| PORT-NOTE | nw200r | The subfile page is re-read by position and offset, not held between calls | `core/services/nw200r/application/service.go:20` |
| PORT-NOTE | nw200r | Equal last and first names keep arrival order of the physical file | `core/services/nw200r/application/service.go:27` |
| PORT-NOTE | nw200r | Edit codes and the header fields are the client's | `core/services/nw200r/application/service.go:31` |
| PORT-NOTE | nw200r | FMT01 is written, never read | `core/services/nw200r/application/service.go:36` |
| PORT-NOTE | nw200r | Nw200r answers INTERACTIVE | `core/services/nw200r/application/service.go:40` |
| PORT-NOTE | nw200r | Option 9 stops at the CALL for the client to run NW510R | `core/services/nw200r/application/service.go:43` |
| PORT-NOTE | nw200r | Indicators 50 to 58 persist across screens as in the RPG | `core/services/nw200r/application/service.go:46` |
| PORT-NOTE | nw200r | CAT with a blank count drops the trailing blanks of factor 1 | `core/services/nw200r/application/subroutines.go:346` |
| PORT-NOTE | nw200r | UPDATE is optimistic instead of holding the CHAIN lock across the screen | `core/services/nw200r/application/subroutines.go:409` |
| PORT-NOTE | nw200r | A number taken between the CHAIN and the WRITE shows the "already used" screen | `core/services/nw200r/application/subroutines.go:512` |
| PORT-NOTE | nw200r | CF03 on DLTREC is declared by the display file but never tested | `core/services/nw200r/application/subroutines.go:566` |
| PORT-NOTE | nw200r | A failed CHAIN to EMPMST2 leaves the name of the last employee read through it | `core/services/nw200r/application/subroutines.go:638` |
| PORT-NOTE | nw300r | The subfile is read again for each page instead of being held between calls | `core/services/nw300r/application/service.go:16` |
| PORT-NOTE | nw300r | Indicators 90, 91 and 92 are local outcomes of the file calls | `core/services/nw300r/application/service.go:18` |
| PORT-NOTE | nw300r | The DATE, USER and TIME fields of NW300D are not part of the contract | `core/services/nw300r/application/service.go:20` |
| PORT-NOTE | nw300r | A WRITE of a supplier number already on file is AlreadyExists | `core/services/nw300r/application/service.go:22` |
| PORT-NOTE | nw300r | The CHECK result indicator 54 is on when a character is outside VALID | `core/services/nw300r/application/service.go:24` |
| PORT-NOTE | nw300r | CF03 pressed in a detail screen ends only that screen | `core/services/nw300r/application/service.go:26` |
| PORT-NOTE | nw300r | A message set while rows are processed is shown on the next SFLCTL, and a later MOVEL replaces it | `core/services/nw300r/application/service.go:28` |
| PORT-NOTE | nw300r | The first ERRMSG in screen order is shown | `core/services/nw300r/application/service.go:213` |
| PORT-NOTE | nw300r | UPDATE is guarded by the image the screen showed | `core/services/nw300r/application/service.go:353` |
| PORT-NOTE | nw300r | A record deleted by another job ends the detail screen with MSG(1) | `core/services/nw300r/application/service.go:374` |
| PORT-NOTE | nw300r | DELETE is guarded by the image the screen showed | `core/services/nw300r/application/service.go:415` |
| PORT-GAP | nw300r | Logical file SUPMSTL1 is read as SUPMST ordered by name | `core/services/nw300r/infrastructure/repositories/db2_supplier_repository.go:150` |
| PORT-NOTE | nw400r | The next product number is read on the add screen and incremented only at the OUT site | `core/services/nw400r/application/service.go:20` |
| PORT-NOTE | nw400r | The change and delete screens write only when the record still equals the image shown | `core/services/nw400r/application/service.go:27` |
| PORT-NOTE | nw400r | The list is PRDMST read by PMNAME in arrival order for equal names | `core/services/nw400r/application/service.go:31` |
| PORT-NOTE | nw400r | Messages replace each other as in the program | `core/services/nw400r/application/service.go:36` |
| PORT-NOTE | nw400r | Character fields are returned without their trailing blanks | `core/services/nw400r/application/service.go:39` |
| PORT-NOTE | nw400r | A concurrent change shows the current record with the conflict message | `core/services/nw400r/application/service.go:790` |
| PORT-NOTE | nw400r | A concurrent change shows the current record with the conflict message | `core/services/nw400r/application/service.go:894` |
| PORT-NOTE | nw400r | The program's own source never calls a peer program | `core/services/nw400r/infrastructure/peers/peers.go:4` |
| PORT-GAP | nw490r | The window cannot be answered inside one program call | `core/services/nw490r/infrastructure/grpc_handlers/program_handler.go:27` |
| PORT-NOTE | nw490r | PRDMSTL1 is read as its physical file ordered by name then arrival | `core/services/nw490r/infrastructure/repositories/db2_product_repository.go:73` |
| PORT-NOTE | nw500r | Option rows are applied in the order READC returns them | `core/services/nw500r/application/service.go:76` |
| PORT-NOTE | nw500r | The response indicators 51, 55, 56 and 58 are off on every read of DTLREC | `core/services/nw500r/application/service.go:81` |
| PORT-NOTE | nw500r | Several ERRMSG indicators on at once show the first in descriptor order | `core/services/nw500r/application/service.go:86` |
| PORT-NOTE | nw500r | LR on ends the call with next=return | `core/services/nw500r/application/service.go:161` |
| PORT-NOTE | nw500r | Update is optimistic instead of holding the record lock across the screen | `core/services/nw500r/application/service.go:329` |
| PORT-NOTE | nw500r | A duplicate written between the check and the WRITE shows the exists error | `core/services/nw500r/application/service.go:378` |
| PORT-GAP | nw500r | The interactive program is driven through the screen API | `core/services/nw500r/infrastructure/grpc_handlers/program_handler.go:22` |
| PORT-GAP | nw510r | Non-ASCII characters are not single-byte fields | `core/services/nw510r/application/service.go:105` |
| PORT-NOTE | nw510r | A record added by another job in between shows as already assigned | `core/services/nw510r/application/service.go:383` |
| PORT-NOTE | nw510r | A page token past the end shows the last page with the system message | `core/services/nw510r/application/service.go:585` |
| PORT-NOTE | nw510r | The record lock of CHAIN is replaced by a keyed DELETE | `core/services/nw510r/infrastructure/repositories/db2_repository.go:208` |
| PORT-NOTE | nw510r | EMPMST and CODTBL are read through the shared Db2 tables, not through peer RPCs | `core/services/nw510r/wire.go:22` |
| PORT-NOTE | nw510r | Subfile rows are not cut at SFLSIZ(100) | `core/services/nw510r/wire.go:28` |
| PORT-GAP | nw510r | The program's LR setting ends the run but no job state persists | `core/services/nw510r/wire.go:32` |
| PORT-GAP | nw520r | Stored text outside 7-bit ASCII cannot be moved into a fixed field | `core/services/nw520r/application/service.go:32` |
| PORT-NOTE | nw520r | S1DESC keeps the tail of the previous description on a not-on-file row | `core/services/nw520r/application/service.go:153` |
| PORT-NOTE | nw520r | The subfile holds at most SFLSIZ rows | `core/services/nw520r/application/service.go:159` |
| PORT-NOTE | nw520r | CHAIN and DELETE of a CUSDEM record run as one delete | `core/services/nw520r/application/service.go:385` |
| PORT-NOTE | nw520r | ERRMSG indicators 51 and 52 do not survive the next input | `core/services/nw520r/application/service.go:405` |
| PORT-GAP | nw520r | A CF06 key on ADDREC is handled as Enter | `core/services/nw520r/application/service.go:431` |
| PORT-NOTE | nw520r | The program rpc performs the program's start and reports its status | `core/services/nw520r/infrastructure/grpc_handlers/program_handler.go:28` |
| PORT-NOTE | nw520r | No peer call is made: NW100R and NW500R own the files this service reads | `core/services/nw520r/wire.go:28` |
| PORT-NOTE | nw600r | Stock is updated optimistically, not under the 5250 record lock | `core/services/nw600r/application/service.go:578` |
| PORT-NOTE | nw600r | FEOD is the commit of the unit of work | `core/services/nw600r/application/service.go:626` |
| PORT-NOTE | nw600r | A failed print is swallowed like the CL's MONMSG | `core/services/nw600r/application/service.go:660` |
| PORT-NOTE | nw600r | unverified. OVRPRTF gives no | `core/services/nw600r/domain/invoice.go:17` |
| PORT-NOTE | nw600r | Invoice layout follows the O-specs; the printer model is unverified | `core/services/nw600r/domain/invoice.go:134` |
| PORT-GAP | nw600r | Character fields hold single-byte ASCII only | `core/services/nw600r/domain/rpg.go:162` |
| PORT-GAP | nw600r | DATCHK source is not available, so its rules are inferred | `core/services/nw600r/domain/rpg.go:200` |
| PORT-NOTE | nw600r | The program rpc starts the program; the work is in the screen service | `core/services/nw600r/infrastructure/grpc_handlers/program_handler.go:13` |
| PORT-NOTE | nw600r | Character fields are returned without their blank padding | `core/services/nw600r/infrastructure/grpc_handlers/screen_handler.go:23` |
| PORT-NOTE | nw600r | The spooled file is a file in the printer output directory | `core/services/nw600r/infrastructure/printer/file_printer.go:19` |
| PORT-GAP | nw600r | A full order number data area is refused instead of wrapping to zero | `core/services/nw600r/infrastructure/repositories/db2_repository.go:240` |
| PORT-NOTE | nw600r | Customer, employee and shipper data are read from the shared tables | `core/services/nw600r/wire.go:28` |
| PORT-GAP | nw600r | The job's user profile is replaced by the authenticated caller | `core/services/nw600r/wire.go:66` |
| PORT-NOTE | nw610r | The LDA filter is read from the first call only | `core/services/nw610r/application/service.go:285` |
| PORT-NOTE | nw610r | The subfile is re-read per page instead of held in server memory | `core/services/nw610r/application/service.go:312` |
| PORT-NOTE | nw610r | The screen says PRINTED even when nothing was printed | `core/services/nw610r/application/service.go:532` |
| PORT-NOTE | nw610r | The page shown after the options were run is the page of the request | `core/services/nw610r/application/service.go:845` |
| PORT-NOTE | nw610r | The program rpc reports readiness because the program has no parameters | `core/services/nw610r/infrastructure/grpc_handlers/program_handler.go:24` |
| PORT-NOTE | nw610r | Data area NWCOMP is read from the connection library | `core/services/nw610r/infrastructure/repositories/db2_repository.go:24` |
| PORT-NOTE | nw610r | The CANORD record lock is an optimistic update | `core/services/nw610r/infrastructure/repositories/db2_repository.go:259` |
| PORT-NOTE | nw610r | Overflow line 60 is the QSYSPRT default and unverified on this host | `core/services/nw610r/invoice/invoice.go:31` |
| PORT-NOTE | nw620r | Edit codes of the O-spec follow the %EDITC table | `core/services/nw620r/application/service.go:68` |
| PORT-NOTE | nw620r | LR is set at both exits of the program | `core/services/nw620r/application/service.go:69` |
| PORT-GAP | nw620r | Non-ASCII text cannot be printed | `core/services/nw620r/application/service.go:70` |
| PORT-GAP | nw620r | Overflow line and page counter are assumed, not measured | `core/services/nw620r/domain/spool.go:31` |
| PORT-GAP | nw620r | Spooled file is a text image, not an IBM i spool entry | `core/services/nw620r/domain/spool.go:32` |
| PORT-NOTE | nw620r | No peer client is dialled | `core/services/nw620r/wire.go:15` |
| PORT-NOTE | nw700r | UDATE is taken as MMDDYY from the business clock | `core/services/nw700r/application/program.go:52` |
| PORT-NOTE | nw700r | PAGE counts the headings printed, from 1 | `core/services/nw700r/application/program.go:166` |
| PORT-NOTE | nw700r | Edit code Y and Z of the O-spec follow the %EDITC table | `core/services/nw700r/application/program.go:176` |
| PORT-NOTE | nw700r | A report with no customer still prints headings and the total lines | `core/services/nw700r/application/service.go:32` |
| PORT-NOTE | nw700r | Page length 66 and overflow line 60 are the IBM i defaults, not read from the device file | `core/services/nw700r/domain/printer.go:11` |
| PORT-NOTE | nw700r | Overflow is set when a line prints on or after line 60 | `core/services/nw700r/domain/printer.go:91` |
| PORT-NOTE | nw700r | The physical file CUSMST is read with the keys of CUSMSTL2 | `core/services/nw700r/infrastructure/repositories/cusmstl2_repository.go:62` |
| PORT-NOTE | nw700r | No Select.Limit: the read is capped by the store's row cap | `core/services/nw700r/infrastructure/repositories/cusmstl2_repository.go:64` |

## Deploy & Run

Build gate: `go build ./...` + `go test ./...`

```sh
go build ./...
go test ./...
cp core/cmd/nw500r-services/.env.example core/cmd/nw500r-services/.env   # fill in the placeholders
set -a; . core/cmd/nw500r-services/.env; set +a
go run ./core/cmd/nw500r-services
```

### Configuration

| Variable | Description |
|---|---|
| `DB2_HOST` | IBM i host name |
| `DB2_PORT` | database host server port (9471 is TLS, the default) |
| `DB2_LIBRARY` | library (schema) of the tables; replaces the job's `*LIBL` |
| `DB2_USER` | IBM i user profile |
| `DB2_PASSWORD` | its password (a secret: Secret / `secret.env`, never in the ConfigMap) |
| `DB2_COMMIT_MODE` | commitment control, required: `*NONE`, `*CHG`, `*CS`, `*ALL` or `*RR` |
| `DB2_CCSID` | default CCSID of the IBM i job, required (273 on PUB400, 37 for US English); `0` = 7-bit ASCII only |
| `DB2_MIN_PASSWORD_LEVEL` | lowest QPWDLVL accepted: 2, 3 or 4 |
| `DB2_CA_FILE` | PEM of a private CA; empty = the system roots |
| `DB2_SERVER_NAME` | name the certificate carries, when it is not DB2_HOST |
| `DB2_MAX_OPEN_CONNS` | pool bound per instance: IBM i host jobs = replicas x this value (k8s: 2 replicas x 5) |

### Ports

- gRPC services listen on **50051, 50052, …** (`GRPC_PORT`, one per service).
- api-gateway (HTTPS, JSON) listens on port **8080**; every request carries `Authorization: Bearer <token>`, which the services verify.

### API description

`docs/openapi.yaml` describes the 72 HTTP routes of the services' protos, with their schemas.

## Assembly notes

The assembler could not establish these facts; each one is a degraded state, not a default:

- `db2-facts: service nw100r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw200r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw300r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw400r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw500r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw510r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw520r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw600r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `db2-facts: service nw610r: commit mode not derived from the source; DB2_COMMIT_MODE stays SET_ME until the operator chooses it`
- `time-zone: service nw100r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw190r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw200r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw300r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw400r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw490r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw500r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw510r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw520r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw600r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw610r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw620r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`
- `time-zone: service nw700r: the source system's time zone is not in the analysis facts; SERVICE_TIME_ZONE is empty and the service refuses to start until it is set`

---

_Generated deterministically at download time._
