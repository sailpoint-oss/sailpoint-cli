==Long==

# Create a Package Alias

Creates an alternate id for a package you publish and prints it. Share that id
with the tenant that should install the package, and it installs with
`sail marketplace install --package-id <alias-id>`.

    10|`--install-count` limits how many installs the alias permits. The catalogue
starts the alias with that budget and counts down as installs are recorded.
Leaving the flag out creates an alias with no limit.

Constraints are set when the alias is created. To change the budget, create a
second alias with the budget you want.

`--package-id` defaults to the packageId in metadata.json when the command runs
inside a marketplace package directory.

    20|Only the publishing tenant can create aliases. Any other tenant is told the
package was not found.

====

==Example==
```bash
sail marketplace alias create --install-count 5

sail marketplace alias create --package-id 1f0c9b5e-2d4a-4f8b-9c31-77a1de0b4c22
```
    30|====
