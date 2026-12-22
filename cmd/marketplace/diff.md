==Long==

# Diff

Compare the contents of two marketplace package versions and show what was added, removed, or changed.

Run inside a package folder with no arguments to compare the **latest published version against your current workspace** — added (`+`), removed (`-`), and changed (`*`) are shown relative to your local, not-yet-pushed contents. With one argument, the workspace is compared against that reference instead. With two arguments, the comparison is exactly the references you pass.

Each reference is one of:

- `local` (or `.`, or a path to a package directory) — the current workspace contents, read from the files under `assets/`, including edits not yet pushed.
- a published version (e.g. `1.2.0`).

Changes are grouped by object type and then by asset path. For UI plugins, file-level differences are shown. Comparison is based on each version's asset paths and SHA-256 digests: a path only in `<to>` is added (`+`), a path only in `<from>` is removed (`-`), and a path in both with a different digest is changed (`*`).

Pass `--local` to treat both references as local package directories. If `--package-id` is omitted, it is inferred from the current workspace's `metadata.json`.

Comparing a published version requires access to the configured environment (see `sail env`); `--local` compares two local package directories without one.

====

==Example==
```bash
# From inside a package folder: latest published version vs your current workspace
sail marketplace diff

# Your workspace vs a specific published version
sail marketplace diff 1.0.0

sail marketplace diff 1.1.0 1.0.0

sail marketplace diff local 1.0.0 --package-id 9f96f65c-37e1-43c2-a7bb-5d331622c9bc

sail marketplace diff ./pkg-v2 ./pkg-v1 --local --output json
```
====
