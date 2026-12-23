# Releasing

The Go modules in this repo are versioned in lockstep, the same way as
[opentelemetry-collector](https://github.com/open-telemetry/opentelemetry-collector)
and [opentelemetry-collector-contrib](https://github.com/open-telemetry/opentelemetry-collector-contrib).
Every module in the `industrial` set in [`versions.yaml`](../versions.yaml) is
tagged with the same version on every release, whether or not it changed.
The repo-level tag (`v0.2.0`) then builds the distributions in
`otel-industrial-collector/manifests`, whose in-repo receivers carry that same
version.

The tooling is [multimod](https://github.com/open-telemetry/opentelemetry-go-build-tools/tree/main/multimod),
pinned in `internal/tools/go.mod` and run through the root `Makefile`.

## Adding a module

Add its module path to the `industrial` set in `versions.yaml`. Modules in
this repo require each other at the set version and keep a `replace` to the
local path. Every receiver, processor, exporter, extension, or connector
module must be in at least one manifest, pinned at the set version, and every
manifest's `dist.version` is the set version. CI enforces all of this with
`multimod verify` and `.github/scripts/check-release-coverage.sh`, and
`excluded-modules` is limited to the modules that script allows.

The manifests pin the in-repo modules by tag, with no `replaces:`, so they
build on their own outside this repo. CI builds them with `make LOCAL=1`, which
adds replaces for every in-repo module, so a PR builds against the code in the
checkout.

## Preparing a release

Run these in a fresh, regular clone. multimod cannot read the git state of a
linked worktree, and it stops with "working tree not clean" if there are
untracked files, including ones ignored only by your global gitignore (such
as `.DS_Store`).

1. Bump the OTel collector core and contrib modules to the upstream release
   you are building against:

   ```sh
   make update-otel OTEL_VERSION=0.164.0 OTEL_STABLE_VERSION=1.70.0 OTEL_CONTRIB_VERSION=0.164.1
   ```

   This clones `opentelemetry-collector` at the release tag into a temporary
   directory, syncs the in-repo `go.mod` files with `multimod sync` (as
   contrib does), moves the contrib requires in `go.mod` files with
   `go get`, bumps the manifests, builder configs, OCB version, and docs,
   refreshes `otel-industrial-collector/internal/scraperinttest` from
   contrib, and regenerates the mdatagen code. It commits each step and runs
   `.github/scripts/check-otel-versions.sh`, which also fails if the
   `scraperinttest` copy differs from contrib's. It needs a clean tree and network
   access, and a failed or interrupted run resets the branch to where it
   started. Move the receivers
   from outside OTel to their latest commit with `make update-opcua` and
   `make update-sparkplug`, or pin one with `VERSION=<tag, branch, or commit>`.
   `make update-deps` runs all three, taking the same `OTEL_*` variables as
   `update-otel`. It always moves OPC UA and Sparkplug to their latest commits,
   so use the single targets to pin either one.
   `prepare-release` only changes this repo's version.
2. Create a branch and run, with the current version from `versions.yaml` as
   `PREVIOUS_VERSION`:

   ```sh
   make prepare-release PREVIOUS_VERSION=0.1.0 RELEASE_CANDIDATE=0.2.0
   ```

   `versions.yaml` starts at `0.0.1`, so the first release is
   `PREVIOUS_VERSION=0.0.1 RELEASE_CANDIDATE=0.1.0`.

   This updates `versions.yaml`, the `dist.version` and receiver versions in
   the manifests, the release links in the READMEs listed in
   `RELEASE_READMES` in the `Makefile`, and every intra-repo `require` in the
   `go.mod` files, and commits the result.

   The "Latest release" lines in `README.md` and
   `otel-industrial-collector/README.md` also describe what's in the
   release, so check their text in the release PR. `make
   check-readme-versions`, run in CI, fails if a README points to another
   release.
3. Open a PR and merge it once CI passes. The PR changes `versions.yaml`,
   so the `build` workflow's `package` job builds every distribution for
   linux/amd64 and linux/arm64 from the PR, packages and checks each one,
   and generates its SBOM, as the `release` workflow does on the tag. Tag
   only once it passes.

## Tagging

From an up-to-date `main` at the merged release commit:

```sh
make push-tags COMMIT=<release commit>
git tag -a v0.2.0 <release commit> -m v0.2.0
git push <remote> v0.2.0
```

`REMOTE` defaults to the SSH URL of this repo; over HTTPS, pass
`REMOTE=https://github.com/otel-industrial/otel-industrial-resources.git`, or
`REMOTE=origin` if `origin` is this repo rather than a fork. Push the repo tag
to the same remote.

`push-tags` tags every module in the set (for example
`otel-industrial-collector/receiver/modbusreceiver/v0.2.0`) and pushes them in
one atomic push. If `COMMIT` is not checked out, it offers to check it out and
returns you to your branch afterwards; without a terminal it stops instead. It
stops before tagging if any of the tags already exist on the remote. If the
push fails or is interrupted, it deletes the tags it created, so you can fix
the problem and run it again. Push the module tags before the repo tag. The repo tag starts the `release` workflow, which builds the
distributions from the module tags, as anyone using the manifests would, and
creates a draft GitHub release. Review the draft and publish it.

## What a release ships

For each distribution and platform, the draft release carries two assets:

- `<name>_<version>_<goos>_<goarch>.tar.gz`, holding:
  - the collector binary;
  - `LICENSE`, this repo's license, which covers the in-repo modules;
  - `THIRD_PARTY_NOTICES/`, with the license and NOTICE files of every
    third-party module linked into that binary, copied verbatim into
    `<module>@<version>/`, and Go's `LICENSE` and `PATENTS` in
    `go@<version>/`, since the Go runtime and standard library are linked in
    too. `index.txt` lists each entry's module, version, licenses, and where
    the source of that version can be obtained (the module's
    proxy.golang.org zip), which section 3.2 of MPL-2.0 and of EPL-2.0
    requires for code under them.
- `<tarball>.sbom.spdx.json`, an SPDX JSON SBOM of the tarball generated by
  [syft](https://github.com/anchore/syft). `sbom.sh` fails if an SBOM lists
  no Go module besides the standard library. The SBOMs are not signed.

The notices follow CNCF's
[attribution guidance](https://github.com/cncf/foundation/blob/main/policies-guidance/recommendations-for-attribution.md)
for build-time dependencies: a built artifact must meet the attribution
requirements of the code it contains. This diverges from upstream
[opentelemetry-collector-releases](https://github.com/open-telemetry/opentelemetry-collector-releases),
whose tarballs carry no third-party notices. Its SBOMs are the model for
ours.

The set of modules is what the build links: `go list -deps` on each
distribution's generated source, with the release's `GOOS`, `GOARCH`,
`CGO_ENABLED=0` and build tags, rather than the larger `go.mod` graph. For
every linked package, the files are the license and notice files in its
directory and each parent directory up to its module root, plus every file
of a `LICENSES/` directory there (the [REUSE](https://reuse.software/)
layout), so third-party code vendored inside a module brings its own license
too. The tool is `internal/tools/thirdpartynotices`, which identifies
licenses with [licensecheck](https://github.com/google/licensecheck).

### Why a custom tool

We tried [go-licenses](https://github.com/google/go-licenses) v2 first. It
has two gaps:

- It copies one license file per library. For `go.yaml.in/yaml/v2`, it ships
  `LICENSE` and `NOTICE` but drops `LICENSE.libyaml`, the MIT license of the
  code ported from libyaml.
- Its check classifies only that one file, so a second license file under a
  license we don't allow goes unchecked.

Once upstream OpenTelemetry has tooling in place for third-party notices, we
will likely switch to it.

### License gate

CI fails if any third-party module linked into a distribution:

- has no license file;
- has a license file that cannot be identified;
- has a license file with text beyond the license, its title and copyright
  lines, such as a clause that restricts commercial use appended to an MIT
  or Apache-2.0 text, which can still match most of the license. A
  copyright line is "Copyright", "(c)" or "©" with years, holders, emails
  and URLs, and optionally a trailing "All rights reserved"; one that also
  states terms ("licensed for non-commercial use only") is not. Before the
  check, non-breaking and other Unicode spaces become plain spaces, and
  zero-width characters (U+200B, U+200C, U+200D, U+2060, U+FEFF) are
  removed. Text that licensecheck matched is checked too, since a license's
  copyright slot matches any text:
  - At the start of each match, every word before the first word the
    license needs (without it, the license no longer matches all of its
    text) is slot text. It is checked a paragraph at a time, split at each
    copyright statement, and must be copyright lines, titles, or words that
    appear in a row in licensecheck's pattern for the license, or two such
    parts in a row ("Copyright 2024 Acme. Apache License").
  - Anywhere in a match, each copyright statement is checked the same way.
    A statement starts at a copyright form at a word boundary: "Copyright"
    in any case ("Copyright", "COPYRIGHT", "copyright"), "(c)", "(C)" or
    "©". "Copyright (c)", "Copyright (C)" and "Copyright ©" are one form,
    so their "(c)" or "©" does not start a new statement. A lowercase
    "copyright" that "holder", "holders", "owner" or "owners" follows is
    license wording ("Neither the name of the copyright holder nor ..."),
    not a statement (`TestNameSlotCopyrightHolder`). The statement runs,
    across line breaks and paragraphs, to the first word the license needs
    or the next statement. License text such as "COPYRIGHT HOLDERS AND
    CONTRIBUTORS" in a BSD disclaimer is needed, so it gives a short
    statement with no terms. This covers the copyright slot after a title
    the license needs, such as "ISC License".

  `TestCopyrightMatrix` proves this. It crosses MIT, ISC, BSD-2-Clause and
  BSD-3-Clause, each with and without a title line, and Apache-2.0, with
  each placement of a statement (its own line before the license text, the
  same line as the first sentence, wrapped onto the next line, its second
  line as a paragraph of its own, after a title on one line, its own
  paragraph, and BSD-3-Clause's name slot) and each form ("Copyright",
  "COPYRIGHT", "copyright 2024", "copyright acme", "(c)", "(C)", "©",
  "Copyright (c)", "Copyright (C)", "Copyright ©", "COPYRIGHT (C)",
  "copyright (c) 2024", bullets "•", "-" and "*", and non-breaking space
  and zero-width variants). Every cell with "for non-commercial use only"
  fails, and every harmless cell passes, except a harmless statement in a
  name slot, which is flagged (see the limits below);
- has a NOTICE, PATENTS, COPYRIGHT, EULA or TERMS file whose text, outside
  any license licensecheck recognizes in it, has a restrictive term such as
  "non-commercial", "commercial use", "prohibited", "not permitted", "may
  not be used", "field of use" or "evaluation only". These files are copied
  into the notices but not classified;
- has a license outside the allow-list.

The allow-list is the
[CNCF allow-list](https://github.com/cncf/foundation/blob/main/policies-guidance/allowed-third-party-license-policy.md)
plus Apache-2.0. Anything else needs a per-module exception, which says why
in a comment. Both are in
[`internal/tools/thirdpartynotices/allowlist.go`](../internal/tools/thirdpartynotices/allowlist.go):

- MPL-2.0 is allowed only for the modules CNCF approved as license
  exceptions for all CNCF projects, each citing its approval:
  `github.com/hashicorp/go-version` and `github.com/hashicorp/golang-lru`.
  `github.com/hashicorp/golang-lru/v2` is allowed under the golang-lru
  exception. CNCF lists only the v1 path, but /v2 is the same repo, author
  and license, under the Go major-version module path.
- License files with extra text a person has reviewed, such as "these files
  are under MIT, the rest under Apache-2.0" lines, and notice files whose
  restrictive-term match a person has reviewed, are allowed by the SHA-256
  of the reviewed content, so a changed file needs a new review.
- **Sparkplug, temporary.** `github.com/jmacd/opentelemetry-mqtt-sparkplug`
  has no license file. It ships under an exception pinned to its current
  version, so moving the pin fails the gate until it is reviewed again. Its
  notices carry the license headers of the two files that have them
  (`sparkplug/proto/sparkplug_3.pb.go`, EPL-2.0, Cirrus Link Solutions;
  `sparkplug/topic.go`, Apache-2.0, Caspar Water Company), the full EPL-2.0
  and Apache-2.0 texts, and a note that the other files carry no license.
  The goal is to remove this exception once upstream adds a license.

The gate has these limits:

- It classifies license files only. It does not read the per-file license
  headers (`SPDX-License-Identifier` comments) in source files, so a file
  under another license inside a module whose license file is allowed is
  not caught. The Sparkplug EPL-2.0 file was found by reading its source.
- licensecheck's license patterns have wildcard slots for names, and text
  inserted there counts as matched. For example, BSD-3-Clause's "Neither
  the name of the copyright holder, no commercial use allowed, nor the
  names of its contributors" passes. Text in the copyright slot at the start
  of a license is covered, as above. In a slot later in a license, only
  text that starts with a copyright statement form is checked, so other
  inserted text passes. That includes text after "the copyright holder" in
  a name slot, since that wording is not a statement form.
- A copyright statement in a name slot, even a harmless one ("Neither the
  name of Google LLC, Copyright 2024 Acme, nor the names of its
  contributors"), fails and needs a reviewed-text exception. The slot can
  absorb the license words after it, so the statement runs into them and
  cannot be told apart from one with terms. Failing is the safe direction.
- The restrictive-term scan of notice files is a word list, so a
  restriction phrased in other words passes.

The wildcard-slot and word-list limits are tracked in
[#103](https://github.com/otel-industrial/otel-industrial-resources/issues/103).

The gate runs in the `build` workflow for every distribution a PR builds,
for linux/amd64 and linux/arm64. Packaging runs it too, in the `build`
workflow's `package` job on a release PR or a PR that changes the
packaging scripts or `release.yml`, and in the `release` workflow on the
tag, and then checks each tarball with
`.github/scripts/check-dist-tarball.sh`. The check requires the tarball to
hold exactly the binary, `LICENSE` and `THIRD_PARTY_NOTICES/`, and
`THIRD_PARTY_NOTICES/` to be exactly what the tool writes for the source,
compared with `diff -r`: every file byte for byte, including the license
and source columns of `index.txt`, with nothing missing or extra.
Independently of the tool, it finds the expected license and notice files
and compares each one with its source: the module's copy, or for Go,
`LICENSE` and `PATENTS` in `$(go env GOROOT)`. `index.txt` must also have
exactly one entry for Go and for each linked module, from `go list`, and
no others.
Files an exception generates, such as Sparkplug's extracted headers,
license texts and note, are listed with their SHA-256 in
`THIRD_PARTY_NOTICES/generated.sha256`. The check requires that list to be
exactly what `thirdpartynotices -generated` derives from the source, since
the tool holds the exceptions, and checks each file against its SHA-256. It
also fails any linked module that has neither a license file of its own nor
generated files. It hashes with `sha256sum`, or with `openssl dgst` where
`sha256sum` is missing (macOS, the BSDs); `NOTICES_SHA256` forces either.

To fix a failure, update or replace the dependency, or, if the license is
acceptable, add an exception with a comment saying why.

### Checking locally

The gate needs an official Go build, from <https://go.dev/dl> or
`golang.org/dl`, as CI installs with `actions/setup-go`. It reads Go's
`LICENSE` and `PATENTS` from `$(go env GOROOT)`. Homebrew's Go keeps them
outside `GOROOT`, so with it every distribution fails with "no license
file".

Generate the distributions' source, then run the gate. `--skip-compilation`
skips the build, so this only needs the module downloads. Use the builder
version the release uses, `OCB_VERSION` in the manifests `Makefile`, since
another version generates different source that links a different set of
modules. Install the builder for the host, with no `GOOS` or `GOARCH` set,
so it still runs when you later set them for another platform:

```sh
cd otel-industrial-collector/manifests
ocb=$(sed -n 's/^OCB_VERSION *?= *//p' Makefile)
bin=$(mktemp -d)
GOBIN="$bin" go install "go.opentelemetry.io/collector/cmd/builder@v$ocb"
for f in *.yaml; do
  "$bin/builder" --config "$f" --skip-compilation
done
PLATFORMS="linux/amd64 linux/arm64" sh ../../.github/scripts/license-check.sh
```

Pass manifest names (`modbus-edge-gateway`) to check only those. To build
the tarballs, build the distributions and package them, with the same
`GOOS` and `GOARCH` for both. Pass the host builder as `OCB`, as the
release workflow does with `OCB=builder`. The Makefile's default `OCB` is
`go run`, which with `GOOS` and `GOARCH` set builds the builder itself for
the target, so on another platform it fails with "exec format error":

```sh
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 make OCB="$bin/builder"
GOOS=linux GOARCH=arm64 sh ../../.github/scripts/package-dists.sh v0.2.0
sh ../../.github/scripts/sbom.sh dist/*.tar.gz   # needs syft on PATH
```

The tarballs land in `otel-industrial-collector/manifests/dist/`. The
scripts build the tool from `internal/tools` on each run. Set
`THIRD_PARTY_NOTICES_TOOL` to a prebuilt binary to skip that.
