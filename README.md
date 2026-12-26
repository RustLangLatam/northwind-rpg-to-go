# northwind-rpg-to-go

The 13 RPG programs of the [Northwind IBM i RPG legacy application](https://github.com/ZodandSons/northwind-ibmi-rpg-legacy-application) (commit `00c0fb86c4fdcb44dc30fe2bf9895d193c233e67`, GPL-3.0) migrated by Milton Prism to 13 Go gRPC microservices and an HTTP/JSON api-gateway, over the existing Db2 for i schema. The deliverable in [`generated/`](generated/) is byte-identical to the archive that Milton Prism froze on 2026-12-25 and certified with a signed attestation.

Milton Prism's own verdict on it: "Builds and passes the tests that ran; functional equivalence not checked."

![Milton Prism file viewer on the generated nw600r application service](docs/images/file-viewer.png)

The frozen deliverable in the Milton Prism file viewer: 2,539 files, each marked with its origin (2,135 assembled, 294 generated, 91 skeleton, 18 changed, 1 pipeline). Open here is the generated application service of `nw600r`, the order entry program, in the service's hexagonal layout (`application`, `domain`, `infrastructure`, `ports`). It imports `cobolnum-go` for decimal arithmetic and the platform package `rpgops` for RPG operations. The bottom bar shows the tree verification passed and the recorded vulnerability scan found nothing.

## What this is

- **Source.** 13 RPG programs (12 ILE RPG, 1 RPG III), with the `DATCHK` copy member, their DDS files and CL programs. Milton Prism measured 100.0% of the RPG, DDS and CL source: 4,674 of 4,674 lines (RPGLE 2,609 in 13 files, DDS 1,500 in 29 files, CL 523 in 4 files, RPG 42 in 1 file). The SQL script `qsqlsrc/nwlconv.sql` is not counted. It classified the 13 programs as 11 interactive and 2 batch.
- **Target.** One Go gRPC service per program (`nw100r`, `nw190r`, `nw200r`, `nw300r`, `nw400r`, `nw490r`, `nw500r`, `nw510r`, `nw520r`, `nw600r`, `nw610r`, `nw620r`, `nw700r`), fronted by an api-gateway that transcodes HTTP/JSON to gRPC. [`generated/docs/openapi.yaml`](generated/docs/openapi.yaml) describes 72 REST operations, each with a unique operationId.
- **Database.** The customer's existing Db2 for i schema, used as it is: no DDL, no migrations, no seed data and no database container.
- **How it was made.** An LLM-based agent wrote the service code, one service at a time. Milton Prism accepted each service only after its gates passed, then built, vetted, tested and scanned the whole tree, froze it and signed the result.

| Measured fact | Figure |
|---------------|--------|
| Services generated | 13 of 13 planned |
| Tests (whole tree, `go test -json -count=1 ./...`) | 675 passed, 0 failed, 0 skipped |
| Methods with no declared gap | 315 of 333 |
| Declared gaps (`PORT-GAP`) | 18 |
| Declared deviations (`PORT-NOTE`) | 92 (see [Known limits](#known-limits) for the 93rd row of the package README) |
| `go build`, `go vet`, `go mod verify`, `govulncheck` | all exited 0 (go1.27.5) |
| Dependencies | 62 components, 0 known vulnerabilities in the local OSV store dated 2026-12-24 |
| Secret scan | no delivered file matched the secret rule set |
| Files in the deliverable | 2,539, all matching the signed manifest |
| Archive SHA-256 | `048e6ede6be6f2130639afc00787c6a35707d61fb393f44e00fd9d81478ceaac` |

The figures come from Milton Prism's signed record of this package and from the panel screenshots below. The published manifest and archive are in [`evidence/attestation-2026-12-25/`](evidence/attestation-2026-12-25/).

## Screenshots

All screenshots come from the Milton Prism web panel.

![Analysis Flow with three selected nodes](docs/images/analysis-flow.png)

**Analysis, Flow.** The dependency graph draws 45 of 47 nodes: 16 of 18 programs and CL members, 29 of 29 DDS files. Three nodes are selected (`NW600R`, `NW200R` and the CL program `NW000C`), so only their edges stay lit. The side panel lists the 8 programs `NW000C` runs in its job, each with its file and line in `qclsrc/nw000c.clp`.

![Analysis overview](docs/images/analysis-overview.png)

**Analysis, Verdict.** Measured coverage is 100.0%, per language. The structural score is withheld ("No score and no band"), because the calculation is not calibrated for RPGLE. The inventory counts 14 programs: 11 interactive, 2 batch and 1 unclassified. This screen is still shaped for COBOL: the inventory card is headed "COBOL programs", the control-flow counters are COBOL ones (GO TO, ALTER, PERFORM) and read 0, and cyclomatic complexity was measured in 0 of 14 programs.

![Migration plan](docs/images/migration-plan.png)

**Migration plan.** 13 services, with their owned resources, dependencies and complexity. There are 0 foreign keys between services, 15 dependencies between services and 33 operational couplings. Graph modularity is Q 0.453, and the plan's low-modularity flag asks for a review. Total complexity is 288.81 points.

![Generation results](docs/images/migration-generation.png)

**Generation.** All 13 services done and verified, on attempt 1, 2 or 3. The Run card times only the last generation run (16 min 40 s), the one the freeze comes from; the Duration column gives each service's own time, from 15 min 28 s (`nw190r`) to 1 h 05 min (`nw500r`). The "No declared gap" column counts the methods per service with no `PORT-GAP`. The lower panel shows the one gap of `nw500r` and the agent's note on it.

![Migration verdict](docs/images/migration-verdict.png)

**Migration verdict.** Ready: "Builds and passes the tests that ran; functional equivalence not checked." 13 of 13 services generated and verified, 315 of 333 methods with no declared gap, 18 declared gaps, 92 declared deviations, 675 tests passed and 0 failed, no secrets in the freeze. Source RPGLE on Db2, target Go on Db2 for i, existing schema unchanged.

![Migration attestation](docs/images/certificate.png)

**Migration attestation.** The full-plan policy passed. Claims C1 to C7 are measured and C8 is not; C9 is below the image. The panel words the C8 reason differently from the signed record; the signed reason is quoted under [Known limits](#known-limits).

## What is in generated/

| Path | Contents |
|------|----------|
| `core/services/<name>/` | The 13 services, each in `domain`, `application`, `ports` and `infrastructure` (gRPC handlers, Db2 repositories), with their tests; the interactive ones carry their screen descriptor in `screens/` |
| `core/cmd/<name>-services/` | One entry point per service, with its `.env.example` |
| `core/shared/` | Code shared by the services |
| `api-gateway/cmd/gateway/` | The HTTP/JSON to gRPC gateway |
| `pkg/` | Platform packages: `db2access` (the Db2 for i adapter), `rpgops` (RPG operation semantics), `screenstate` (sealed screen state for interactive programs), `gateway`, `config`, `log`, generated protobuf code |
| `protobuf/` | The `.proto` contracts and `buf` configuration |
| `docs/openapi.yaml` | The REST API of the gateway (72 operations) |
| `deploy/` | Per service: a Dockerfile, Kubernetes manifests and secret templates. For the gateway: a Dockerfile and the TLS folders; [`deploy/README.md`](generated/deploy/README.md) |
| `docker-compose.yaml`, `Makefile` | Compose file for the 13 services and the gateway; build targets |
| `vendor/` | All Go dependencies, so the images build offline |
| `README.md` | The package's own guide: services, configuration, ports, every declared difference from the original with its file and line |

## Quick install

The full procedure is in [`generated/README.md`](generated/README.md) (section "Install and run") and [`generated/deploy/README.md`](generated/deploy/README.md). In short, from `generated/`:

1. **Secrets per service.** For each of the 13 services, `cp deploy/<service>/secret.env.example deploy/<service>/secret.env` and set `DB2_PASSWORD` in it. Put `tls.crt` and `tls.key` in `deploy/<service>/tls/` and a metrics bearer token in `deploy/<service>/metrics/token`. A private CA of the IBM i host goes in `deploy/<service>/db2-ca/`. The gateway needs its own `tls.crt` and `tls.key` and the services' CA as `deploy/api-gateway/upstream-ca/ca.crt`.
2. **Screen state key.** The 11 interactive services sign the screen state they hand to the client with `SCREEN_STATE_KEY`. Compose reads it from a `.env` file next to `docker-compose.yaml`:
   ```sh
   umask 077
   echo "SCREEN_STATE_KEY=$(openssl rand -base64 32)" >> .env
   ```
   Every service of one deployment must use the same value.
3. **Values only the operator knows.** The services refuse to start until these are set in `docker-compose.yaml` (or the Kubernetes ConfigMaps):
   - `SERVICE_TIME_ZONE`: the IANA zone of the source system, for example `Europe/Madrid`. It is empty in all 13 services, because the analysis did not state it.
   - `DB2_COMMIT_MODE`: `SET_ME` in 9 services (`nw190r`, `nw490r`, `nw620r` and `nw700r` ship `*NONE`). Any mode above `*NONE` needs every file the service writes to be journaled.
   - `DB2_CCSID`: `SET_ME` in all 13; the default CCSID of your IBM i job.
   - `AUTH_TOKEN_PUBLIC_KEY`: the Ed25519 public key (64 hex characters, not a secret) of your token issuer. Every service runs with `GRPC_AUTH_MODE: "token"` and ships this value empty; `GRPC_AUTH_MODE=mtls` replaces tokens with client certificates (see `generated/deploy/README.md`).
   - `DB2_HOST`, `DB2_USER`, `DB2_LIBRARY` and the TLS settings of your IBM i database host server (port 9471 by default).
4. **Run.** `docker compose up --build`.

Building and testing outside Docker needs Go 1.27 or newer: `go build ./... && go test ./...`. The tree also builds offline from `vendor/`: `GOFLAGS=-mod=vendor GOPROXY=off CGO_ENABLED=0 go build ./...`.

## Known limits

- **Functional equivalence was not checked.** In the certified run the code built and passed its 675 tests, and the generating agent wrote those tests. No comparison with the output of the original RPG programs was run for this release.
- **One flaky test package.** `core/services/nw400r/infrastructure/grpc_handlers/wire_test.go` (lines 101 and 105) derives its ports from the process id; when the metrics port computes above 65535 (about one run in five) its 5 tests fail with "connection refused". Running the package again passes.
- **18 declared gaps.** Behaviour of the original that the port does not reproduce, each explained at its line:

  | Service | Gap | Where |
  |---------|-----|-------|
  | nw100r | Subfile pages are read again from the file, not kept from the load | `core/services/nw100r/application/service.go:256` |
  | nw100r | The job user of the PSDS is the authenticated caller's subject | `core/services/nw100r/infrastructure/platform/user.go:14` |
  | nw190r | A called NW190R cannot wait for a user's choice | `core/services/nw190r/application/service.go:101` |
  | nw190r | National characters cannot go through rpgops.Char | `core/services/nw190r/domain/domain.go:78` |
  | nw300r | Logical file SUPMSTL1 is read as SUPMST ordered by name | `core/services/nw300r/infrastructure/repositories/db2_supplier_repository.go:150` |
  | nw490r | The window cannot be answered inside one program call | `core/services/nw490r/infrastructure/grpc_handlers/program_handler.go:27` |
  | nw500r | The interactive program is driven through the screen API | `core/services/nw500r/infrastructure/grpc_handlers/program_handler.go:22` |
  | nw510r | Non-ASCII characters are not single-byte fields | `core/services/nw510r/application/service.go:105` |
  | nw510r | The program's LR setting ends the run but no job state persists | `core/services/nw510r/wire.go:32` |
  | nw520r | Stored text outside 7-bit ASCII cannot be moved into a fixed field | `core/services/nw520r/application/service.go:32` |
  | nw520r | A CF06 key on ADDREC is handled as Enter | `core/services/nw520r/application/service.go:431` |
  | nw600r | Character fields hold single-byte ASCII only | `core/services/nw600r/domain/rpg.go:162` |
  | nw600r | DATCHK source is not available, so its rules are inferred | `core/services/nw600r/domain/rpg.go:200` |
  | nw600r | A full order number data area is refused instead of wrapping to zero | `core/services/nw600r/infrastructure/repositories/db2_repository.go:240` |
  | nw600r | The job's user profile is replaced by the authenticated caller | `core/services/nw600r/wire.go:66` |
  | nw620r | Non-ASCII text cannot be printed | `core/services/nw620r/application/service.go:70` |
  | nw620r | Overflow line and page counter are assumed, not measured | `core/services/nw620r/domain/spool.go:31` |
  | nw620r | Spooled file is a text image, not an IBM i spool entry | `core/services/nw620r/domain/spool.go:32` |

  The `DATCHK` gap deserves a note: the copy member `qrpglesrc/datchk.rpgle` is in the upstream repository at the source commit, and the analysis counted it, but it was not in the workspace the agent generated `nw600r` from. The port infers the date rules and says so at the line.

  The declared deviations (`PORT-NOTE`) are listed in [`generated/README.md`](generated/README.md), section "Declared differences from the original". One applies to every interactive service: one call is one key press, and the program's state travels between calls in a sealed screen state. Record locks held across a screen in the original are replaced by optimistic updates in several services.
- **92 or 93 deviations.** The panel counts 92 `PORT-NOTE`. The package README lists 93 rows: the extra one, at `core/services/nw600r/domain/invoice.go:17`, is a `PORT-NOTE` written without its bracketed summary, so its row reads "unverified. OVRPRTF gives no". The comment goes on to say that OVRPRTF gives no overflow line, so the default of 60 is assumed.
- **Claim C8 was not measured.** C8 is the structural shape of the delivered code, from a re-analysis of the frozen tree: services, inter-service edges, cycles and shared `db2access` table declarations. The re-analysis found 13 services, 0 inter-service edges and 0 cycles, but the shared-table part did not run. The signed reason: "not measured: sharedTables (the tree has a go.mod replace, a go.work, a vendor directory or a second go.mod, so the packages the build reads are not only the ones whose source is in the tree)". Here the cause is `vendor/`.
- **No run against a real IBM i in this release.** The 675 tests ran in the build container with no IBM i host. The services have not been run against a Db2 for i host for this release.
- **Configuration is required before start.** See step 3 of the quick install.
- **Wording left inside the signed package.** These are kept as they are, because the files are inside the signed package and editing them would break the manifest match. The OpenAPI title and three strings in `core/shared/mailer/` carry an older product name; that mailer is shared platform code included in the package. The package README says `SERVICE_TIME_ZONE` matters because "COBOL dates are local" (it applies to the RPG `UDATE` all the same), and suggests `GOTOOLCHAIN=go1.27.4` for the exact patch, while the gate ran go1.27.5. Milton Prism fixed the product name for later packages.
- **Module path.** The Go module is named `milton_prism` (see `generated/go.mod`). It was not renamed, for the same reason.

## Certificate and verification

Milton Prism certified this package with a signed attestation over `deliverable.zip` and `manifest.json`. The full-plan policy passed. Claims C1 to C7 and C9 were measured; C8 was not (see [Known limits](#known-limits)). The signed attestation itself is not published here, because it carries internal run identifiers. It is available on request by email.

This repository lets anyone verify the integrity of every file against the published manifest and archive hashes:

| File | SHA-256 |
|------|---------|
| `deliverable.zip` | `048e6ede6be6f2130639afc00787c6a35707d61fb393f44e00fd9d81478ceaac` |
| `manifest.json` | `cd5eb5a7bb6ed3e181c9152f7271f02bd14f4206a13a81736a5d0711d36bc8f0` |

From the repository root, with Python 3 and nothing else:

```sh
python3 -I evidence/verify.py evidence/attestation-2026-12-25 generated
```

The script prints both hashes and checks them against the values above, then checks every file of the archive and of `generated/` against its manifest row (size and SHA-256), with no file missing or extra. It prints `OK`, or `FAIL <reason>` and exits 1. [`evidence/README.md`](evidence/README.md) gives the same checks with `sha256sum` and `jq`.

What the claims state:

| Claim | Statement | Status |
|-------|-----------|--------|
| C1 | The ZIP holds exactly the files of `manifest.json`, with those SHA-256 values and origins | measured |
| C2 | The freeze comes from the named generation run, plan digest and analysis digest at the source commit | measured |
| C3 | `go build`, `go vet`, `go test`, `go mod verify` and `govulncheck` exited 0 on these bytes, in the named image, with go1.27.5 | measured |
| C4 | 675 tests passed, 0 failed, 0 skipped | measured |
| C5 | No delivered file matched the secret rule set | measured |
| C6 | 62 dependency components, 0 known vulnerabilities at the OSV store date 2026-12-24 | measured |
| C7 | 13 of 13 plan services generated, each covered by the C3 gate | measured |
| C8 | Structural shape of the result, from a re-analysis of the frozen tree | not measured (see Known limits) |
| C9 | The generation provenance the agent reported, with the tokens reported for every run of each service | measured |

The record is issued by Milton Prism about its own output: "it is not a third-party certification, and it does not assert conformity to the migration plan, functional equivalence or fitness for production."

## Related repositories

- Source: [ZodandSons/northwind-ibmi-rpg-legacy-application](https://github.com/ZodandSons/northwind-ibmi-rpg-legacy-application), commit `00c0fb86c4fdcb44dc30fe2bf9895d193c233e67`.
- [RustLangLatam/northwind-cobol-to-go](https://github.com/RustLangLatam/northwind-cobol-to-go): the COBOL version of the same Northwind application, migrated and certified the same way.
- [RustLangLatam/cobolnum-go](https://github.com/RustLangLatam/cobolnum-go): fixed-point decimal arithmetic for Go, a dependency of the generated code (v0.1.0).
- [RustLangLatam/i400](https://github.com/RustLangLatam/i400): the IBM i host-server driver the Db2 adapter uses (v0.1.3).

## Licence

This repository is licensed under the GNU General Public License v3.0 (see [`LICENSE`](LICENSE)). The generated code is derived from the Northwind IBM i RPG application, which is GPL-3.0. The original RPG programs, DDS sources, copy member and CL programs are the work of the upstream author, at the commit named above.
