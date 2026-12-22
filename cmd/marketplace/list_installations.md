==Long==

# List Published Package Installations

Lists how many times packages published by this tenant have been installed
in the region this command is talking to. Each row is one package version
and managed state. Installations in this tenant itself are not included.
Installations recorded before publisher tenant attribution was stored
are excluded, including older completed installations that are reused.

By default the count is completed installations only. There is no Status
column, because every row is COMPLETE. `--status` counts a different status
instead, for example `--status FAILED`. The value is case-insensitive.
`--group-by-status` counts each status separately, including failed and
in-progress installations, and adds a Status column. Combining it with
`--status` still counts only that status.

A tenant that installed two versions is counted under each version. An
upgrade or a forced reinstall adds another installation record and keeps
the earlier completed record, so both are counted.

The service returns one page of package ids at a time. This command follows
that cursor until every matching package has been read. `--package-id` selects
one package id, which is always a single page.

The table columns are Package ID, Version, Managed, and Installed. Status is
added when `--group-by-status` is set. After the table it prints
`Showing <packages on this list> of <matching packages>`. `--json` prints only
the package array.

====

==Example==
```bash
sail marketplace list installations

sail marketplace list installations --package-id pkg-A

sail marketplace list installations --status FAILED

sail marketplace list installations --group-by-status

sail marketplace list installations --json
```
====
