# CA of the services' certificates

The gateway calls every service over TLS and verifies its certificate. Put the PEM of the
CA that signed the services' tls.crt here as ca.crt. docker compose mounts this directory
read-only at /etc/api-gateway/upstream-ca. Each service certificate must carry its compose
hostname (the service name, for example nwc100) as a DNS name.
