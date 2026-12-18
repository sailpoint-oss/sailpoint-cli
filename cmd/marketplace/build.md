==Long==

# Build

Build a zip artifact from a marketplace package directory created by `sail marketplace init`.

The artifact is always written as `package.zip`, so renaming the listing does not change it (version is taken from `metadata.json`, not the filename). The command reconciles `manifest.lock.json` against `assets/` (paths, SHA-256 hashes, and `sourceSrn` values), zips `metadata.json`, `manifest.lock.json`, `README.md`, `CHANGELOG.md`, everything under `assets/`, and `install/questions.json` when present. It computes a SHA-256 digest of the zip file and writes that digest back into your `metadata.json` under `integrity.digest` and the lockfile's package-level `sha256` (empty inside the zip).

Publisher parameter declarations under `.sailpoint/` are workspace configuration and are never included in the package zip.

====

==Example==
```bash
sail marketplace build employee-lifecycle/

sail marketplace build employee-lifecycle/ --output-dir ./dist
```
====
