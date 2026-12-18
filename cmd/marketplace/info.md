==Long==

# Info

Look up a published marketplace package in the current tenant.

The command reads package metadata from the catalogue. Pass `--version` to inspect one version;
omit it to read the package record and its latest version. Pass `--contents` to also fetch the
asset inventory for the selected version. When `--version` is omitted, contents use the package's
latest version.

If `--package-id` is omitted inside a package directory, the command uses `packageId` from
`metadata.json`.

Pass `--json` for one JSON document. With `--contents`, the document includes a `contents` field
with `packageId`, `version`, and `contents`.

====

==Example==
```bash
sail marketplace info --package-id <published-package-id>

sail marketplace info --package-id <published-package-id> --version 1.0.0

sail marketplace info --package-id <published-package-id> --contents

sail marketplace info --package-id <published-package-id> --contents --json
```
====
