==Long==

# List Marketplace Packages

Lists every package this tenant may see: its own packages in every publication
status, hidden or not, plus published, visible packages from every tenant.

`--visibility PUBLIC` lists packages whose selected version is public, including
other tenants. `--visibility PRIVATE` lists only this tenant's packages whose
selected version is not public. The value is case-insensitive. Omitting
`--visibility` lists both.

The table shows ID, name, latest version, publisher, and the status and
visibility of that latest version. The publisher is the publishing tenant's
display name. It is blank for a package whose publisher has no display name on
record, or when the catalog could not look the name up.

`--json` includes description, created, and modified as well. It names the
publisher only by `publisherRef` (`publisherType`, `id`, and `name` when known),
which is left out for a package that has none.

Paging uses `--limit` (default 50, maximum 250) and `--offset`. The command
always requests the matching total (`count=true`). After the table it prints
`Showing <page> of <total>`. `--json` prints only the package array.

====

==Example==
```bash
sail marketplace list packages

sail marketplace list packages --visibility PUBLIC

sail marketplace list packages --visibility PRIVATE

sail marketplace list packages --json --limit 25
```
====
