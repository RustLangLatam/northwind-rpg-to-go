# HTTPS certificate of the api-gateway

The gateway refuses to start without a certificate: bearer tokens must not travel in
plaintext. Put the certificate and key here as tls.crt and tls.key. docker compose mounts
this directory read-only at /etc/api-gateway/tls. Key files here are git- and docker-ignored.
GATEWAY_ALLOW_PLAINTEXT=true is for a gateway behind your own TLS terminator only.
