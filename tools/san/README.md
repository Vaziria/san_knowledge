# san

San Knowledge's repo tool, built to `bin/san.exe` (Windows) and `bin/san`
(Linux) by `build.ps1` / `build.sh`. Its first job is the heavy browser e2e
suites: `san test e2e run` runs them on this machine, or wholly on another PC
over SSH, as the gitignored `development.yaml` at the repo root says. Its
second is San Tower's releases: `san release <tag>` builds, packages and
checks them from GitHub's main on this computer, and `--publish` puts them on
GitHub. See [docs/readme.md](docs/readme.md) for the design, the file, the
defaults and the CLI.

```sh
cp development.example.yaml development.yaml   # once; fill in the password
bin/san.exe test e2e list
bin/san.exe test e2e run --dry-run
bin/san.exe test e2e run [suite ...] [--local]
bin/san.exe release v1.10.0                    # build and check; tags here
bin/san.exe release v1.10.0 --publish          # push the tag, make the GitHub release
```
