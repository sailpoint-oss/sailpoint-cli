==Long==

# Push

Push local marketplace package changes to private storage for testing by the publisher tenant. The command creates the package when
`metadata.json` has no `packageId`. Later pushes update the same listing and DRAFT version.

`push` validates `manifest.lock.json` (asset list, per-asset SHA-256, and `sourceSrn`) before
calling the API, builds a deterministic zip, sends its SHA-256 with the package metadata, and
uploads only when the backend returns an `uploadUrl`. If that digest is already present, no
bytes are uploaded. On first push, the returned `packageId` is written into `metadata.json`.

The listing name is not stored in `metadata.json`, because it can be changed on the catalogue
without changing the package. On first push the listing is created with `--name` when given,
otherwise with a `name` left in `metadata.json` by an older CLI, otherwise with the package
directory name. That `name` is removed from `metadata.json` once the listing exists. Later
pushes ignore `--name`.

`push` always writes `metadata.visibility.hidden` to true, rebuilds the zip, and
sends `hidden:true` on the catalog upsert. Created packages are private to the
publisher tenant. `--public` on `publish` requests a public listing. Public
functionality is still under active development and will not work as intended.

====

==Example==
```bash
sail marketplace push employee-lifecycle/

sail marketplace push employee-lifecycle/ --name "Employee Lifecycle"

cd employee-lifecycle/ && sail marketplace push
```
====
