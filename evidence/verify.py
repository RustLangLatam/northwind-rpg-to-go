# Checks the integrity of the published Milton Prism deliverable.
# Prints the SHA-256 of deliverable.zip and manifest.json and checks them against the values
# published in the README, then checks every manifest row
# (size and SHA-256) against the ZIP entries and against the files under generated/,
# with no file missing, extra or duplicated.
# Usage: python3 -I evidence/verify.py <evidence-dir> <generated-dir>
# Needs only the Python 3 standard library.
import hashlib, json, os, sys, zipfile

PUBLISHED = {
    "deliverable.zip": "048e6ede6be6f2130639afc00787c6a35707d61fb393f44e00fd9d81478ceaac",
    "manifest.json": "cd5eb5a7bb6ed3e181c9152f7271f02bd14f4206a13a81736a5d0711d36bc8f0",
}


def fail(msg):
    print("FAIL " + msg)
    sys.exit(1)


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 16), b""):
            h.update(chunk)
    return h.hexdigest()


def main(ev, tree):
    for name, want in PUBLISHED.items():
        got = sha256_file(os.path.join(ev, name))
        print("%s sha256 %s" % (name, got))
        if got != want:
            fail("%s digest differs from the published %s" % (name, want))
    zip_path = os.path.join(ev, "deliverable.zip")
    man_path = os.path.join(ev, "manifest.json")

    files = json.load(open(man_path))["files"]
    rows = {f["path"]: f for f in files}
    if len(rows) != len(files):
        fail("manifest has duplicate paths")

    with zipfile.ZipFile(zip_path) as z:
        names = z.namelist()
        if len(names) != len(set(names)) or set(names) != set(rows):
            fail("zip file set: missing %d, extra %d" % (len(set(rows) - set(names)), len(set(names) - set(rows))))
        for n in names:
            data = z.read(n)
            if len(data) != rows[n]["size"] or hashlib.sha256(data).hexdigest() != rows[n]["sha256"]:
                fail("zip file " + n)

    found = set()
    for root, _, fs in os.walk(tree):
        for f in fs:
            found.add(os.path.relpath(os.path.join(root, f), tree).replace(os.sep, "/"))
    if found != set(rows):
        fail("tree file set: missing %d, extra %d" % (len(set(rows) - found), len(found - set(rows))))
    for p, r in rows.items():
        full = os.path.join(tree, p)
        if os.path.getsize(full) != r["size"] or sha256_file(full) != r["sha256"]:
            fail("tree file " + p)

    print("files: %d in the manifest, %d in the ZIP and %d under %s, all match" % (len(rows), len(names), len(found), tree))
    print("OK")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        fail("usage: verify.py <evidence-dir> <generated-dir>")
    main(*sys.argv[1:3])
