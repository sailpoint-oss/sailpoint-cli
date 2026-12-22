==Long==

# Package Aliases

An alias is an alternate id for a package you publish. You hand the alias to one
tenant so it can install a package that is not listed in the marketplace, without
that package becoming visible to anyone else.

An alias can limit how many times it is installed. The limit is set when the
    10|alias is created and the catalogue counts down as installs are recorded.

Aliases are only visible to the tenant that publishes the package. Running these
commands against a package published by another tenant reports that the package
was not found.

A tenant holding an alias can only install the package once its version is
published. An alias opens a published version that is hidden from the listing.
It does not open a version that is still in draft or in review.

    20|====

==Example==
```bash
sail marketplace alias list --package-id 1f0c9b5e-2d4a-4f8b-9c31-77a1de0b4c22

sail marketplace alias create --package-id 1f0c9b5e-2d4a-4f8b-9c31-77a1de0b4c22 --install-count 5

sail marketplace alias delete \
  --package-id 1f0c9b5e-2d4a-4f8b-9c31-77a1de0b4c22 \
  --alias-id 94b896ea-a604-4fb7-a37e-996f90880976
```
====
