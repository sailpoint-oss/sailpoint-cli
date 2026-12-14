==Long==

# Delete a Package Alias

Deletes an alias from a package you publish. The alias stops resolving as soon
as the catalogue accepts the request.

`--package-id` defaults to the packageId in metadata.json when the command runs
inside a marketplace package directory. `--alias-id` is always required.

Only the publishing tenant can delete an alias. An unknown alias, an alias from
another package, and an alias that was already deleted are reported as not
found.

====

==Example==
```bash
sail marketplace alias delete --alias-id 94b896ea-a604-4fb7-a37e-996f90880976

sail marketplace alias delete \
  --package-id 1f0c9b5e-2d4a-4f8b-9c31-77a1de0b4c22 \
  --alias-id 94b896ea-a604-4fb7-a37e-996f90880976
```
====
