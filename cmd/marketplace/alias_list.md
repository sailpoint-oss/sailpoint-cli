==Long==

# List Package Aliases

Lists the live aliases of a package you publish, newest first. Deleted aliases
are left out.

The table shows the alias id, the state of its constraints, and when it was
    10|created. An alias created with an install limit shows how many installs are
left of the number it was created with. An alias created without a limit shows
no constraints and can be installed any number of times.

`--package-id` defaults to the packageId in metadata.json when the command runs
inside a marketplace package directory.

Only the publishing tenant can list aliases. Any other tenant is told the
package was not found.

    20|====

==Example==
```bash
sail marketplace alias list

sail marketplace alias list --package-id 1f0c9b5e-2d4a-4f8b-9c31-77a1de0b4c22 --json
```
====
