# ADR-0006: Make the repository public for submission, under the MIT license

- **Status:** Accepted
- **Date:** 2026-12-11
- **Related:** supersedes ADR-0001's "private until graded"; CSCI E-90 final
  project submission (Dec 15, 2026)

## Context

ADR-0001 kept this repository private until the course was graded, because
the syllabus says students may not "provide work for other students to
use", and a public final project during the term could be read that way.

The course staff have since answered that question directly: the final
project's repository **must be public**, so that any student in the course
can see it. The write-up must still be self-contained, and the source zip is
still required, but a GitHub link is allowed alongside them.

ADR-0001 also set the conditions for going public, whenever that happened:
choose a license, review the full history for anything sensitive, and turn on
secret scanning and push protection. The repository has been written as if
public since its first commit (no AWS account IDs, home IP address, keys or
Terraform state), so the review is a check, not a clean-up.

## Decision

The repository goes public before the final project is submitted, under the
MIT license. Before the switch:

1. The full history is scanned for AWS account IDs, ARNs, the home IP
   address, API and WireGuard keys, Terraform state and backend settings, and
   public Grafana link tokens.
2. GitHub secret scanning and push protection are turned on.
3. The README's "private until graded" line points here instead.

The rest of ADR-0001 stands: the gateway keeps its own repository, the course
artifacts stay in the private coursework repository, and the source zip is
built from a tagged release.

## Consequences

- The project is visible during the term, as the staff require. It remains
  my own work for this course; the MIT license lets others reuse it, but the
  course's rules on copying apply to them, not to the license.
- Anything sensitive that reached history would now be public, which is why
  the scan comes first. A finding there means rewriting history before the
  switch, not after.
- The infrastructure is described in full, but not its identity: the account
  ID, the backend bucket and the Grafana link tokens live outside git, so the
  code alone doesn't point at the running account.
- The public endpoints (`api.` and `grafana.hmg.studioelif.dev`) were already
  reachable; publishing the code makes their behavior easier to study. Every
  chat request needs a key, refusals are logged, and the request explorer
  stays behind a login.

## Alternatives considered

- **Stay private until grades are posted (ADR-0001 as written).** Rejected:
  the staff require a public repository.
- **Publish only a snapshot (a new repository with squashed history).**
  Rejected: the commit history is part of the record of how the project was
  built, and the history scan is cheaper than maintaining two repositories.
- **Apache 2.0.** A reasonable choice with an explicit patent grant; MIT was
  picked as the shortest and most familiar license for a portfolio project
  with no contributors yet.
