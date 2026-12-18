==Long==

# Init

Initialize a new marketplace package project. Creates `metadata.json`, `manifest.lock.json`,
`README.md`, `CHANGELOG.md`, and an empty `assets/` directory.

Pass a new folder name to create that folder, or pass `.` to initialize the current directory.
An existing folder is allowed when init would not overwrite those scaffold files. An empty
`assets/` directory may already be present. Version-control files and folders such as `.git`,
`.gitignore`, `CVS`, and `.svn` do not block initialization, but any existing file or folder,
including hidden ones, makes init ask before it writes. The question prints the absolute path
so an accidental `init /`, `init /var`, or `init .` from the wrong directory can be declined.
An empty directory does not ask. A blank answer declines.

The app development platform requires the `idn:app-development-platform` product license to be
provisioned for this tenant.

====

==Example==
```bash
sail marketplace init employee-lifecycle

mkdir employee-lifecycle && cd employee-lifecycle
git init
sail marketplace init .
```
====
