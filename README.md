[![Alertmanager NG — Ordered failover for Prometheus alerts](ng/site/social.png)](https://alfanick.github.io/alertmanager-ng/)

[![CI and release](https://github.com/alfanick/alertmanager-ng/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/alfanick/alertmanager-ng/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/alfanick/alertmanager-ng?color=087663)](https://github.com/alfanick/alertmanager-ng/releases/latest)
[![License](https://img.shields.io/badge/license-Apache%202.0-0c2733)](LICENSE)

**[Interactive demo](https://alfanick.github.io/alertmanager-ng/) · [Example configuration](ng/examples/push-email.yml) · [Operator guide](ng/delivery.md) · [Signed downloads](ng/verification.md) · [Maintenance](ng/maintenance.md)**

# Alertmanager NG

Run a primary notification channel and a backup in one Alertmanager process. If Pushover accepts an emergency, it handles the reminders. If it rejects the request or times out, email takes over. A private confirmation page lets the recipient stop reminders for the delivered alerts. New alerts can still page.

NG is an independent Apache-2.0 distribution of [Prometheus Alertmanager](https://github.com/prometheus/alertmanager). It keeps the upstream API, grouping, silences, inhibition, web interfaces and `amtool`. Prometheus and Grafana keep their existing Alertmanager endpoints.

| Need | How it works |
| --- | --- |
| One successful channel | Reference any single-integration receivers in order. Stop on acceptance. |
| All channels unavailable | Retry pending alerts with persistent, per-destination exponential backoff. |
| Rate limits | Respect provider deadlines and share Pushover application quota across receivers. |
| Critical alerts | Track emergency receipts or request an explicit acknowledgement from a private link. |
| Visibility | Open **Delivery**, query the normal metrics endpoint or use `amtool delivery status`. |

## Operator view

Search alert groups, expand an instance and select **Source** to open its query. In **Settings**, choose System, Light or Dark and optionally set your Grafana URL and Prometheus data source UID. [Server defaults and cached snapshots](ng/grafana.md) are optional. The screenshots use synthetic alerts.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="ng/site/screenshots/alerts-dark.png">
  <img src="ng/site/screenshots/alerts-light.png" alt="Four alert groups with severity, threshold readings and Grafana charts">
</picture>

[Light screenshot](ng/site/screenshots/alerts-light.png) · [Dark screenshot](ng/site/screenshots/alerts-dark.png)

## Quickstart

1. [Download and verify](ng/verification.md) the Linux binaries or multi-platform image. Releases include amd64 and arm64 binaries, Docker archives, SPDX inventories, source, signatures and an image manifest.
2. Copy [the complete example](ng/examples/push-email.yml). Supply your SMTP settings, recipient, Pushover token and user key using private mounts. Adjust the grouping labels and timeouts for your service.
3. Validate the file, then run a single instance behind a private HTTPS reverse proxy. Set the acknowledgement URL to the externally visible base, including any path prefix.

```sh
amtool check-config alertmanager.yml
alertmanager --config.file=alertmanager.yml --storage.path=./data \
  --cluster.listen-address= --web.listen-address=127.0.0.1:9093 \
  --web.external-url=https://alerts.example.org \
  --ng.ack-base-url=https://alerts.example.org
```

For a container, set `IMAGE` to the verified `ghcr.io/alfanick/alertmanager-ng@sha256:…` digest. Give UID 65534 read access to the config and secret mounts. The named volume holds silences, the notification log and the delivery journal.

```sh
docker run --name alertmanager-ng --restart unless-stopped \
  -p 127.0.0.1:9093:9093 -v alertmanager-data:/alertmanager \
  -v "$PWD/alertmanager.yml:/etc/alertmanager/alertmanager.yml:ro" \
  -v "$PWD/secrets:/run/secrets:ro" "${IMAGE:?select a verified image}" \
  --config.file=/etc/alertmanager/alertmanager.yml --storage.path=/alertmanager \
  --cluster.listen-address= --web.external-url=https://alerts.example.org \
  --ng.ack-base-url=https://alerts.example.org
```

Check `/-/ready`, `/api/v2/status`, `/metrics` and `/ng/delivery`. The upstream build version remains available through API v2. `alertmanager_ng_build_info` reports both versions. Keep the **entire interface private**. A configured URL alone does not protect it.

## How a chain works

The following excerpt references two existing receivers. Each must contain exactly one integration, with the same `send_resolved` value. Chains cannot nest.

```yaml
receivers:
  - name: on-call
    chain:
      steps:
        - receiver: push
          timeout: 4s
        - receiver: mail
          timeout: 6s
      acknowledgement:
        required: true
        repeat_interval: 1h
```

- Route critical alerts to this chain. Use a separate chain without acknowledgement for ordinary alerts. They send once per occurrence by default. Set `chain.repeat_ordinary: true` to use the route's repeat interval for ordinary alerts.
- The first batch waits for `group_wait`. The example uses 20 seconds and reserves another 10 seconds for the two attempts. Evaluation, scheduling and provider latency can add time. Grouping uses fixed windows, so alerts straddling a boundary can arrive separately.
- For retry control alone, try [standalone backoff](ng/examples/backoff.yml). Global, chain and receiver policies can override the defaults. Provider deadlines can exceed the local cap.
- Success means provider acceptance. A lost response can cause duplicate delivery. An SMTP acceptance cannot prove that a message reached an inbox.

## Migrate and roll back

Keep the previous image digest, config, flags and a consistent copy of the stopped instance's storage. First run NG with the original configuration. Standard configurations retain upstream clustering. Enable chains or managed backoff only with clustering disabled and exclusive durable storage. Replayed active alerts can notify on first migration. Check private acknowledgement links and provider outcomes with a test receiver before routing production traffic.

For rollback, stop NG, preserve its current storage and restore the previous image, flags and upstream-compatible config. Preserve current silences and notification logs where formats are compatible. Upstream ignores the NG journal. Review outstanding confirmations and emergency receipts before switching. [Delivery semantics and recovery](ng/delivery.md) covers restart behaviour, expiration, recovery tokens and useful PromQL.

## Development and provenance

[Upstream pin](ng/UPSTREAM) · [NG version](ng/VERSION) · [Build and release workflow](ng/maintenance.md) · [Report vulnerabilities privately](SECURITY.md)

The daily tracker replays the NG changes on the latest stable upstream source. Passing patch updates qualify for automated merge and release. Larger upgrades and conflicts go through review. CI builds both architectures, tests Linux images, checks Prometheus and Grafana interoperability, and rehearses signing before publishing.

The Prometheus Authors retain copyright in upstream work. See the [original README](README.upstream.md), [LICENSE](LICENSE), [NOTICE](NOTICE), [copyrights](COPYRIGHT.txt) and [dependency notices](ng/licenses/). NG modifications, original artwork and documentation are licensed under Apache 2.0. Alertmanager NG is independently maintained and has no affiliation with or endorsement from the Prometheus project or CNCF.

## Container health

The NG image checks `/-/healthy` with a static HTTP client. For deployments using a custom port or route prefix, override the probe URL in the service definition. Check notification delivery independently.
