# nw300r service — Go. Images pinned by digest; see ADR-0069 to update them.
FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
ENV CGO_ENABLED=0 GOFLAGS=-mod=vendor GOPROXY=off GOTOOLCHAIN=local
WORKDIR /src
COPY . .
RUN go build -mod=vendor -trimpath -ldflags "-s -w" -o /out/nw300r_service ./core/cmd/nw300r-services
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/nw300r_service /usr/local/bin/nw300r_service
USER 65532:65532
EXPOSE 50054 9103
ENTRYPOINT ["/usr/local/bin/nw300r_service"]
