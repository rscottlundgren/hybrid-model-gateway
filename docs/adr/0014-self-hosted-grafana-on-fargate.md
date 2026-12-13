# ADR-0014: Self-host Grafana on the gateway's Fargate cluster, configured as code

- **Status:** Accepted
- **Date:** 2026-12-12
- **Related:** issue #7; ADR-0008 (the data it shows); ADRs 0009 to 0012 (the Athena history); ADR-0002 (the load balancer it shares)

## Context

The gateway's telemetry lives in three AWS services: CloudWatch (metrics,
alarms, Logs Insights), Athena (the request history) and X-Ray (traces).
The CloudWatch dashboard (ADR-0008) covers the first, but not the history
or the traces, and it can't be shown to someone without AWS access. The
proposal named a self-hosted Grafana; the course wants the system's parts
explained rather than shown as black boxes.

Amazon Managed Grafana exists, but needs IAM Identity Center (or SAML) for
sign-in and charges per active user. Grafana OSS runs anywhere, and its
Athena and X-Ray data sources are plugins. Grafana can load data sources
and dashboards from files at startup ("provisioning"), keeps users and
shared-dashboard links in its own database, and offers "shared
dashboards": public links that run only their own panels' queries.

## Decision

- **Grafana OSS runs on the gateway's ECS cluster** (one Fargate task,
  0.25 vCPU, 1 GB, arm64) behind the gateway's load balancer, on
  `grafana.hmg.studioelif.dev` (a host-name rule; the wildcard certificate
  covers it).
- **Everything is code.** A small image (`grafana/`) bakes in the Athena
  and X-Ray plugins (outside `/var/lib/grafana`) and provisions three data
  sources and two dashboards, read-only in the UI. Changing a dashboard
  means changing the file and redeploying.
- **Only Grafana's own state is on disk:** its SQLite database on an
  encrypted EFS volume through an access point, so users and shared links
  survive restarts. Deployments never run two tasks at once.
- **Access:** sign-up and anonymous access are off; the admin password is
  generated as an ephemeral value and written write-only to Secrets
  Manager, so it never enters Terraform state. Public viewing is through
  shared dashboards only (`scripts/grafana-share`).
- **Data access is the task's IAM role, read-only** and scoped to this
  project wherever IAM allows; its only write is Athena query results.

## Consequences

- One page shows the live gateway and its whole history, at a Studio Elif
  address, for about $9 a month (the Fargate task) plus cents for EFS.
- Grafana is another internet-facing login. Mitigations: a 32-character
  random password, no sign-up, no anonymous role, and a public surface
  limited to the shared dashboards. Checked: anonymous requests for an
  arbitrary query, the dashboard list, the data sources and a dashboard's
  definition are refused (401), while the 13 public panels load.
- Shared-dashboard links live in Grafana's database, not in git; after a
  rebuild, `scripts/grafana-share` recreates them (with new tokens).
- Metric and trace reads can't be scoped to a namespace or service in IAM,
  so the role can read those account-wide. Acceptable in an account used
  only for this project.
- Grafana reads the admin password only when it creates its database;
  rotating it means `grafana cli admin reset-admin-password` in the task.
- Plugin and Grafana upgrades are image rebuilds: pinned (13.0.2, Athena
  3.4.3, X-Ray 2.17.9), so nothing changes underneath.

## Alternatives considered

- **Amazon Managed Grafana.** No server to run, but sign-in needs IAM
  Identity Center or SAML, it costs per active user, and it isn't
  "self-hosted on Studio Elif".
- **Grafana locally only.** Free and simple, but nobody else can see it,
  and the video would show localhost.
- **Installing plugins at startup** (`GF_INSTALL_PLUGINS`). Smaller image,
  but every start depends on grafana.com and on the plugin versions it
  serves that day.
- **Anonymous viewer access** instead of shared dashboards. Simpler, but an
  anonymous viewer can make Grafana run any query against its data
  sources; shared dashboards run only their saved panels.
- **No persistent storage.** With everything provisioned, Grafana could be
  stateless, but the admin login's database and the shared links would
  reset on every restart.
