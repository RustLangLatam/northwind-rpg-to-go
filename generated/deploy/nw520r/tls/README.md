# TLS for the gRPC server

The service refuses to start without a certificate: TLS is required.

Put the server certificate and key here as tls.crt and tls.key (and, for mutual TLS,
the client CA as ca.crt, then set GRPC_TLS_CLIENT_CA_FILE=/etc/nw520r/tls/ca.crt).
docker compose mounts this directory read-only at /etc/nw520r/tls. On Kubernetes, create the
Secret nw520r-tls (see deploy/nw520r/tls.secret.example.yaml). Key files here are git- and docker-ignored.
