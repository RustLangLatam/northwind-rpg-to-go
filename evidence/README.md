# Evidence

This folder holds the published integrity record of the code in [`../generated/`](../generated/) and a script that checks it.

## attestation-2026-12-25/

The files of this deliverable as Milton Prism froze them on 2026-12-25. Neither was edited.

| File | What it is |
|------|------------|
| `deliverable.zip` | The certified archive. SHA-256 `048e6ede6be6f2130639afc00787c6a35707d61fb393f44e00fd9d81478ceaac`. Unpacked, it is `../generated/`. |
| `manifest.json` | Every file of the archive with its path, size, SHA-256 and origin (2,539 files). SHA-256 `cd5eb5a7bb6ed3e181c9152f7271f02bd14f4206a13a81736a5d0711d36bc8f0`. |

## The certificate

Milton Prism certified this package with a signed attestation. Its two subjects are `deliverable.zip` and `manifest.json`, named by the SHA-256 values above. The full-plan policy passed. Claims C1 to C7 and C9 were measured. C8 was not measured; the signed reason is "not measured: sharedTables (the tree has a go.mod replace, a go.work, a vendor directory or a second go.mod, so the packages the build reads are not only the ones whose source is in the tree)". Here the cause is `vendor/`.

The signed attestation itself is not published here, because it carries internal run identifiers. It is available on request by email.

What this repository lets anyone check is integrity: every file of the archive and of `generated/` against the published manifest, and the archive and manifest against the two hashes above.

## How to verify

### With the script

`verify.py` needs only Python 3. Run it from the repository root:

```sh
python3 -I evidence/verify.py evidence/attestation-2026-12-25 generated
```

It checks, in order:

1. The SHA-256 of `deliverable.zip` and of `manifest.json`, printed and compared with the two values above.
2. Every ZIP entry against its manifest row (size and SHA-256), with no entry missing, extra or duplicated.
3. Every file under `generated/` against its manifest row (size and SHA-256), with no file missing or extra.

It ends with `OK` and exit code 0. Any failed check prints `FAIL <reason>` and exits 1. Output of the run for this commit:

```
deliverable.zip sha256 048e6ede6be6f2130639afc00787c6a35707d61fb393f44e00fd9d81478ceaac
manifest.json sha256 cd5eb5a7bb6ed3e181c9152f7271f02bd14f4206a13a81736a5d0711d36bc8f0
files: 2539 in the manifest, 2539 in the ZIP and 2539 under generated, all match
OK
```

### By hand

The same checks with `sha256sum`, `unzip` and `jq`, from the repository root:

```sh
E=evidence/attestation-2026-12-25
sha256sum $E/deliverable.zip $E/manifest.json      # must equal the two values above
diff <(unzip -Z1 $E/deliverable.zip | sort) <(jq -r '.files[].path' $E/manifest.json | sort)
cd generated
jq -r '.files[] | "\(.sha256)  \(.path)"' ../$E/manifest.json | sha256sum -c --quiet
diff <(find . -type f | sed 's|^\./||' | sort) <(jq -r '.files[].path' ../$E/manifest.json | sort)
```

`sha256sum -c --quiet` and both `diff` commands must print nothing.

## What a valid result proves

`deliverable.zip`, `manifest.json` and `generated/` are the bytes Milton Prism certified, file by file. It does not prove who signed them; for that, ask for the signed attestation. The claims record what Milton Prism measured on those bytes. In the record's own words: "Issued by Milton Prism about its own output. It records what was measured; it is not a third-party certification, and it does not assert conformity to the migration plan, functional equivalence or fitness for production." The tests counted in C4 were written by the generating agent.
