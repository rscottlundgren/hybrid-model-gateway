# ADR-0001: Keep the gateway in its own repository, private until graded

- **Status:** Superseded by ADR-0006 (the repository goes public for submission)
- **Date:** 2026-11-17
- **Related:** CSCI E-90 final project proposal (in the private
  `academic-coursework` repository)

## Context

The project starts as the CSCI E-90 final project, but it is meant to outlive
the course: as a daily coding endpoint, and as a public portfolio piece for
platform, SRE and observability work.

Coursework lives in the private `academic-coursework` repository, which holds
write-ups, handouts and graded copies for several courses. The course asks
for a separate zip of all source code, configuration and scripts with the
final submission.

The E-90 syllabus says students must never copy other students' coursework,
"nor may you provide work for other students to use."[^syllabus] A public
repository of a final project during the term could be read as doing that.

Whatever is committed now will become public later, and Git history keeps
everything.

## Decision

The gateway lives in its own repository, `rscottlundgren/hybrid-model-gateway`.
It is **private until the course's final grades are posted, then public.**

`academic-coursework` keeps the course artifacts (proposal, write-up, video
links) and links here. The source zip for the course is built from a tagged
release of this repository.

From the first commit, the repository is written as if it were already
public: no AWS account IDs, no home IP address, no WireGuard or API keys, no
Terraform state.

## Consequences

- Two repositories to keep in step; the course write-up must name the tag it
  describes.
- Secrets hygiene is required from day one, because history cannot be made
  public selectively. The `.gitignore` excludes state, variables files, keys
  and local environment files; real values come from the environment, AWS
  Secrets Manager or untracked files.
- Before making it public: choose a license, review the full history for
  anything sensitive, and turn on secret scanning and push protection.
- The project's status as a proof of concept is signalled by the README
  badge, the repository description and topics, and `v0.x` tags, not by its
  name, so the name survives the project growing up.

## Alternatives considered

- **A folder inside `academic-coursework`.** Rejected: that repository is
  private for good reasons (graded work, course handouts) and will stay so,
  which would keep the project private forever and mix course administration
  with the product.
- **Public from the start.** Rejected for now because of the syllabus clause
  above. Waiting a few weeks costs little; an integrity question costs a lot.
- **A `-poc` suffix in the name.** Rejected: the suffix would need a rename
  if the project matures, and the same signal is carried by the badge,
  description, topics and version numbers.
- **The `studioelif` organization.** Rejected: this is a personal portfolio
  project, not studio work.

[^syllabus]: CSCI E-90 syllabus, Fall 2026, "Writing Code."
