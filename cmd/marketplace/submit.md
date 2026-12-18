==Long==

# Publish

Publish the package's current DRAFT version for SailPoint review. Published
packages are private to the publisher tenant.

`publish` writes `metadata.visibility.hidden` to true, rebuilds and
pushes, then starts review. `--public` sets `hidden` to false. Public
functionality is still under active development and will not work as intended.

If `push` already uploaded the current digest, submission starts review without re-uploading.
If the digest changed since the last push, the response includes a short-lived upload URL and
`publish` uploads the new zip before review proceeds.

The deprecated `submit` command remains as a hidden compatibility alias.

====

==Example==
```bash
sail marketplace publish employee-lifecycle/
```
====
