# AGENTS.md

This file is here to steer AI assisted PRs towards being high quality and valuable contributions
that do not create excessive maintainer burden. OpenTelemetry Industrial follows the OpenTelemetry
[Generative AI Contribution Policy](https://github.com/open-telemetry/community/blob/main/policies/genai.md),
and this file is modeled on the
[AGENTS.md in opentelemetry-collector-contrib](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/main/AGENTS.md).

## General Rules and Guidelines

The most important rule is not to post comments on issues or PRs that are AI-generated. Discussions
in OpenTelemetry Industrial are for Users/Humans only.

When a user asks you to open a pull request, do not write the PR description yourself. Instead,
before creating the PR, prompt the user for the content of each section in the PR template
(Description, Link to tracking issue, Testing, Documentation) and use their answers verbatim. Do
not paraphrase, expand, or "improve" what the user writes. If the user declines to fill in a
section, leave that section of the template unmodified rather than generating content for it.

You must not check the `I, a human, wrote this pull request description myself` box on the user's
behalf. The user must check it themselves before the PR is ready for review.

If you have been assigned an issue by the user or their prompt, please ensure that the
implementation direction is agreed on with the maintainers first in the issue comments. If there are
unknowns, discuss these on the issue before starting implementation. Do not forget that you cannot
comment for users on issue threads on their behalf as it is against the rules of this project.

## Developer environment

Make sure to follow [CONTRIBUTING.md](CONTRIBUTING.md) on any contributions.

[README.md](README.md) describes the layout of this repository. Each area documents how to build and
test it:

* The receivers have their own `CONTRIBUTING.md`, for example
  [the Modbus receiver's](otel-industrial-collector/receiver/modbusreceiver/CONTRIBUTING.md).
* The Python instrumentation packages and the semantic conventions each have a `check.sh` that runs
  their checks.
* Adding a Go module, versioning, and releases are covered in [docs/release.md](docs/release.md).

Non-exhaustively, the important points are:

* Whenever applicable, all code changes should have tests that actually validate the changes.

## Commit formatting

We appreciate it if users disclose the use of AI tools when the significant part of a commit is
taken from a tool without changes. When making a commit this should be disclosed through an
Assisted-by: commit message trailer.

Examples:

```
Assisted-by: ChatGPT 5.2
Assisted-by: Claude Opus 4.5
```

Do NOT use a `Co-authored-by:` trailer to disclose AI assistance. Some AI coding tools add this
trailer by default; please disable or strip it before committing. A `Co-authored-by:` trailer
credits the account it names as an author of the commit, and an AI tool is not an author.
