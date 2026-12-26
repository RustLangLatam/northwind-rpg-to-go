# Deployment

Deterministically generated deployment artifacts for this deliverable.

- Transport: **gRPC**
- Database: **Db2 for i (existing schema)** (your own, not part of this deployment)

## Database

This deliverable keeps the customer's EXISTING Db2 for i schema: it creates no database container, no tables, no migrations and no seed data. Set the `DB2_*` values (host, library, user, password, commit mode, CCSID, CA) from your own IBM i; the password is a placeholder and belongs in a secret store. The connection is TLS (port 9471) with a verified certificate; a plaintext connection needs an explicit `DB2_ALLOW_PLAINTEXT=true`.

## docker compose

Fill in the secret values first, then build and run from the archive root (the database is yours; set the connection values in `docker-compose.yaml`):

```sh
cp deploy/nw100r/secret.env.example deploy/nw100r/secret.env   # then edit it
cp deploy/nw190r/secret.env.example deploy/nw190r/secret.env   # then edit it
cp deploy/nw200r/secret.env.example deploy/nw200r/secret.env   # then edit it
cp deploy/nw300r/secret.env.example deploy/nw300r/secret.env   # then edit it
cp deploy/nw400r/secret.env.example deploy/nw400r/secret.env   # then edit it
cp deploy/nw490r/secret.env.example deploy/nw490r/secret.env   # then edit it
cp deploy/nw500r/secret.env.example deploy/nw500r/secret.env   # then edit it
cp deploy/nw510r/secret.env.example deploy/nw510r/secret.env   # then edit it
cp deploy/nw520r/secret.env.example deploy/nw520r/secret.env   # then edit it
cp deploy/nw600r/secret.env.example deploy/nw600r/secret.env   # then edit it
cp deploy/nw610r/secret.env.example deploy/nw610r/secret.env   # then edit it
cp deploy/nw620r/secret.env.example deploy/nw620r/secret.env   # then edit it
cp deploy/nw700r/secret.env.example deploy/nw700r/secret.env   # then edit it
docker compose up --build
```

Compose interpolates `SCREEN_STATE_KEY` from the shell or from a `.env` file next to `docker-compose.yaml`, not from `deploy/<service>/secret.env` (that file only feeds the container's environment, after interpolation). `docker compose up` stops while one is unset or empty. It accepts any non-empty value, a placeholder included, so generate a real one (`openssl rand -hex 32`); keep it out of version control (`.env` is ignored).

### Runtime configuration (gRPC services)

Every gRPC service reads its runtime configuration from the environment (`.env.example` lists each variable with its default; the ConfigMap and compose set them). These have no default that could run, so the service refuses to start until you set them:

- **TLS is required.** Put `tls.crt` and `tls.key` in `deploy/<service>/tls/` (compose) or create the Secret `<service>-tls` from `deploy/<service>/tls.secret.example.yaml` (Kubernetes). Plaintext needs `GRPC_ALLOW_PLAINTEXT=true`, for local development only.
- **Token authentication.** `AUTH_TOKEN_PUBLIC_KEY` is the Ed25519 public key (64 hex characters, not a secret) of your token issuer; `AUTH_TOKEN_AUDIENCE` defaults to the service name and `AUTH_TOKEN_ISSUER` is optional. `GRPC_AUTH_MODE=mtls` replaces tokens with client certificates.
- **Metrics token.** `/metrics` requires the bearer token in `deploy/<service>/metrics/token` (compose) or the Secret `<service>-metrics` (Kubernetes, from `deploy/<service>/metrics.secret.example.yaml`); your scraper sends it as `Authorization: Bearer <token>`. `/health` and `/readyz` stay open, so the probes need no credential.
- **Mutual TLS.** `GRPC_AUTH_MODE=mtls` needs `GRPC_TLS_CLIENT_CA_FILE` and `GRPC_MTLS_ALLOWED_CLIENTS` as `dns:NAME` or `uri:URI` entries (`cn:NAME` is deprecated). Tokens older than `AUTH_TOKEN_MAX_LIFETIME` (24h) are refused; raise it only to your issuer's access token lifetime.
- **Time zone.** `SERVICE_TIME_ZONE` is the IANA zone of the source system (its dates are local dates). It is empty when the analysis did not state it; the README lists it under Assembly notes.

Each service's gRPC port is published on `127.0.0.1` only, and its metrics port is not published. To reach a service from another host, change its `ports:` entry to `"0.0.0.0:<port>:<port>"` deliberately, behind your own TLS and authentication.

## Kubernetes

Build and push each image, create each service's Secret from your secret store (the template `deploy/<service>/secret.example.yaml` is not in `k8s/` and is never applied as it is), then apply the manifests:

```sh
docker build -f deploy/nw100r/Dockerfile -t nw100r:1.0.0-dev .
docker build -f deploy/nw190r/Dockerfile -t nw190r:1.0.0-dev .
docker build -f deploy/nw200r/Dockerfile -t nw200r:1.0.0-dev .
docker build -f deploy/nw300r/Dockerfile -t nw300r:1.0.0-dev .
docker build -f deploy/nw400r/Dockerfile -t nw400r:1.0.0-dev .
docker build -f deploy/nw490r/Dockerfile -t nw490r:1.0.0-dev .
docker build -f deploy/nw500r/Dockerfile -t nw500r:1.0.0-dev .
docker build -f deploy/nw510r/Dockerfile -t nw510r:1.0.0-dev .
docker build -f deploy/nw520r/Dockerfile -t nw520r:1.0.0-dev .
docker build -f deploy/nw600r/Dockerfile -t nw600r:1.0.0-dev .
docker build -f deploy/nw610r/Dockerfile -t nw610r:1.0.0-dev .
docker build -f deploy/nw620r/Dockerfile -t nw620r:1.0.0-dev .
docker build -f deploy/nw700r/Dockerfile -t nw700r:1.0.0-dev .
kubectl create secret generic nw100r-secret --from-literal=...  # the keys of deploy/nw100r/secret.example.yaml
kubectl create secret generic nw190r-secret --from-literal=...  # the keys of deploy/nw190r/secret.example.yaml
kubectl create secret generic nw200r-secret --from-literal=...  # the keys of deploy/nw200r/secret.example.yaml
kubectl create secret generic nw300r-secret --from-literal=...  # the keys of deploy/nw300r/secret.example.yaml
kubectl create secret generic nw400r-secret --from-literal=...  # the keys of deploy/nw400r/secret.example.yaml
kubectl create secret generic nw490r-secret --from-literal=...  # the keys of deploy/nw490r/secret.example.yaml
kubectl create secret generic nw500r-secret --from-literal=...  # the keys of deploy/nw500r/secret.example.yaml
kubectl create secret generic nw510r-secret --from-literal=...  # the keys of deploy/nw510r/secret.example.yaml
kubectl create secret generic nw520r-secret --from-literal=...  # the keys of deploy/nw520r/secret.example.yaml
kubectl create secret generic nw600r-secret --from-literal=...  # the keys of deploy/nw600r/secret.example.yaml
kubectl create secret generic nw610r-secret --from-literal=...  # the keys of deploy/nw610r/secret.example.yaml
kubectl create secret generic nw620r-secret --from-literal=...  # the keys of deploy/nw620r/secret.example.yaml
kubectl create secret generic nw700r-secret --from-literal=...  # the keys of deploy/nw700r/secret.example.yaml
kubectl apply -f deploy/nw100r/k8s/
kubectl apply -f deploy/nw190r/k8s/
kubectl apply -f deploy/nw200r/k8s/
kubectl apply -f deploy/nw300r/k8s/
kubectl apply -f deploy/nw400r/k8s/
kubectl apply -f deploy/nw490r/k8s/
kubectl apply -f deploy/nw500r/k8s/
kubectl apply -f deploy/nw510r/k8s/
kubectl apply -f deploy/nw520r/k8s/
kubectl apply -f deploy/nw600r/k8s/
kubectl apply -f deploy/nw610r/k8s/
kubectl apply -f deploy/nw620r/k8s/
kubectl apply -f deploy/nw700r/k8s/
```

Each Deployment runs two replicas under a PodDisruptionBudget with requests and limits, its own ServiceAccount without an API token, and a NetworkPolicy that admits the app port from the namespace and the metrics port only from pods labelled `metrics-scraper: "true"` in the `monitoring` namespace, and lets egress go only to DNS, the datastore port and OTLP (every `cidr` marked `NARROW ME` is open to any address on its port: set it to your database and collector addresses, or regenerate with the network-policy options; an ingress controller in another namespace needs the commented rule in `networkpolicy.yaml`, and NodeLocal DNS (169.254.20.10) is already allowed). Ephemeral volumes and ephemeral storage are size-limited. Go containers run as uid 65532 on a read-only root filesystem, with no capability, no privilege escalation and the RuntimeDefault seccomp profile; `/tmp` and every `*_DIR` the service writes are `emptyDir` volumes, so their content does not survive the pod: mount a PersistentVolumeClaim there for output you keep.

## Ports

| Service | gRPC | Metrics | Health | Readiness |
| --- | --- | --- | --- | --- |
| nw100r | 50051 | 9100 | `/health` | `/readyz` |
| nw190r | 50052 | 9101 | `/health` | `/readyz` |
| nw200r | 50053 | 9102 | `/health` | `/readyz` |
| nw300r | 50054 | 9103 | `/health` | `/readyz` |
| nw400r | 50055 | 9104 | `/health` | `/readyz` |
| nw490r | 50056 | 9105 | `/health` | `/readyz` |
| nw500r | 50057 | 9106 | `/health` | `/readyz` |
| nw510r | 50058 | 9107 | `/health` | `/readyz` |
| nw520r | 50059 | 9108 | `/health` | `/readyz` |
| nw600r | 50060 | 9109 | `/health` | `/readyz` |
| nw610r | 50061 | 9110 | `/health` | `/readyz` |
| nw620r | 50062 | 9111 | `/health` | `/readyz` |
| nw700r | 50063 | 9112 | `/health` | `/readyz` |

Metrics are scraped from `/metrics` on the metrics port, directly on the pod (the Service exposes the app port only).

## api-gateway

`api-gateway` is the HTTP/JSON entry point (port 8080, HTTPS) of the services whose protos declare routes; `docs/openapi.yaml` lists every route. docker compose builds it from `deploy/api-gateway/Dockerfile` and starts it after those services. Before `docker compose up`:

- Put its certificate and key in `deploy/api-gateway/tls/` as `tls.crt` and `tls.key`.
- Put the PEM of the CA that signed the services' certificates in `deploy/api-gateway/upstream-ca/ca.crt`. Each service certificate must carry its compose hostname as a DNS name.
- Every request needs `Authorization: Bearer <token>`. The gateway forwards it and each service verifies it, so the token's `aud` must name every service it calls (a JWT `aud` array), and the services must run with `GRPC_AUTH_MODE=token`: the gateway presents no client certificate.

| Variable | Value in compose | Meaning |
| --- | --- | --- |
| `GATEWAY_HOST` | `0.0.0.0` | listen address |
| `GATEWAY_PORT` | `8080` | listen port |
| `GATEWAY_TLS_CERT_FILE` | `/etc/api-gateway/tls/tls.crt` | HTTPS certificate |
| `GATEWAY_TLS_KEY_FILE` | `/etc/api-gateway/tls/tls.key` | its key |
| `GATEWAY_ALLOW_PLAINTEXT` | `false` | true only behind your own TLS terminator |
| `GATEWAY_MAX_BODY_BYTES` | `1048576` | request body cap |
| `UPSTREAM_TLS_CA_FILE` | `/etc/api-gateway/upstream-ca/ca.crt` | CA of the services' certificates (empty: system roots) |
| `UPSTREAM_ALLOW_PLAINTEXT` | `false` | true only when the services run with GRPC_ALLOW_PLAINTEXT=true |
| `NW100R_GRPC_ADDR` | `nw100r:50051` | address of the service |
| `NW190R_GRPC_ADDR` | `nw190r:50052` | address of the service |
| `NW200R_GRPC_ADDR` | `nw200r:50053` | address of the service |
| `NW300R_GRPC_ADDR` | `nw300r:50054` | address of the service |
| `NW400R_GRPC_ADDR` | `nw400r:50055` | address of the service |
| `NW490R_GRPC_ADDR` | `nw490r:50056` | address of the service |
| `NW500R_GRPC_ADDR` | `nw500r:50057` | address of the service |
| `NW510R_GRPC_ADDR` | `nw510r:50058` | address of the service |
| `NW520R_GRPC_ADDR` | `nw520r:50059` | address of the service |
| `NW600R_GRPC_ADDR` | `nw600r:50060` | address of the service |
| `NW610R_GRPC_ADDR` | `nw610r:50061` | address of the service |
| `NW620R_GRPC_ADDR` | `nw620r:50062` | address of the service |
| `NW700R_GRPC_ADDR` | `nw700r:50063` | address of the service |

The gateway has no Kubernetes manifest in this deliverable: run its image behind your ingress with the same variables.
