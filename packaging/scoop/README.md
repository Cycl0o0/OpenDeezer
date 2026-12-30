# Scoop

The manifest installs the 64-bit Windows terminal client as `opendeezer.exe`
and adds the `opendeezer` command to the user's path.

Install it from the project's bucket,
[`Cycl0o0/scoop-bucket`](https://github.com/Cycl0o0/scoop-bucket):

```powershell
scoop bucket add cycl0o0 https://github.com/Cycl0o0/scoop-bucket
scoop install opendeezer
```

Or install the manifest directly from this repository:

```powershell
scoop install https://raw.githubusercontent.com/Cycl0o0/OpenDeezer/main/packaging/scoop/opendeezer.json
```

The manifest tracks stable GitHub releases and includes an autoupdate template
that reads the Windows binary's checksum from `SHA256SUMS.txt`.

## Publishing a release

Copy this file to `bucket/opendeezer.json` in the bucket repository. A future submission to `ScoopInstaller/Main` should follow
its package-request and pull-request process; Main currently expects command-line
projects to meet its popularity criteria before inclusion.
