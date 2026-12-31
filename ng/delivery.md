# Operating delivery chains

Use a single Alertmanager NG instance with `--cluster.listen-address=` for chains and managed backoff. Standard receivers without either option keep the upstream pipeline, including clustering. [Start with the configuration examples](../README.md).

## What gets sent

Alertmanager still groups alerts, applies inhibition, checks time intervals and filters silences before delivery. Use separate routes for alarms that need acknowledgement and those that do not. `group_wait` controls the first batch. A provider attempt takes additional time, so allow for each step's timeout (5 seconds by default).

NG identifies each occurrence by logical receiver, aggregation group, alert fingerprint and start time. A new alert in a group can page without repeating its already delivered neighbours. A new start time creates a fresh occurrence.

| Event | Action |
| --- | --- |
| New firing batch | Try the named steps in order. Skip blocked or cooling destinations. Stop at first acceptance. |
| Timeout or rejection | Start the next eligible step immediately. Each destination maintains its own retry deadline. |
| No acceptance | Leave the batch pending. Request a dispatch at the earliest eligible retry, even if `group_interval` is longer. |
| Ordinary chain delivery | Send once per occurrence. A recovered primary does not replay a message accepted by a backup. |
| Acknowledgement required | Repeat at the accepting destination until acknowledged or resolved. The default reminder interval is one hour. If a renewal fails, later steps can take over. |
| Resolution | If `send_resolved` is enabled, send only to the accepting destination and retry failed resolutions. A firing alert that never reached any destination needs no resolution message. |
| Standalone receiver with managed backoff | Keep fan-out and the route's `repeat_interval`. Track each integration independently. |

Acceptance means the integration reported success. SMTP acceptance cannot guarantee inbox delivery. A lost response or a crash between remote acceptance and local commit can cause duplicate notifications.

## Retries and provider limits

`delivery_backoff` is enabled by default for chain steps. Global, chain and destination settings apply in that order, with more specific values taking precedence. Standalone receivers opt in explicitly or inherit the global setting.

- Defaults are `initial_interval: 30s`, `multiplier: 2`, `max_interval: 1h`, `jitter: 0.1` and `respect_retry_after: true`. With zero jitter the successive waits are 30 seconds, 1 minute, 2 minutes and so on, capped at one hour.
- The local cap applies after jitter. A respected provider delay can extend the wait beyond the cap. A successful submission resets consecutive failures. An authentication or configuration block requires corrected configuration or operator recovery.
- One destination gate serializes concurrent groups. During recovery one group probes first. If it fails again, other groups observe its new deadline without sending.
- Pushover retries wait at least 5 seconds. Explicit quota exhaustion suspends submissions through the reported reset, even when the final allowed request succeeded or `respect_retry_after` is false. Static application tokens share this quota across differently named destinations. If the provider omits a usable reset time, NG uses the start of the next month in US Central time.

## Acknowledgement and emergency receipts

Set `--ng.ack-base-url` to the private HTTPS base URL, including any external route prefix. Restrict ingress to trusted users on a private network or authenticated proxy. The flag sets link generation and origin checks. It does not provide access control.

The built-in HTML email includes a confirmation link for acknowledgement-required messages. Custom templates can render `{{ .AckURL }}` when present. Treat the link as a secret. Its random token travels in the URL fragment, is removed from browser history by the page, and is submitted to the same origin in a POST body. Disable request-body logging. Opening the page previews the count. Only pressing **Acknowledge** confirms the still-active occurrences in that delivery. Links expire after seven days. Acknowledgement does not silence new alarms.

For emergency pushes use priority 2, a static application token and the desired Pushover `retry` and `expire` intervals. Set the retry period to one hour for hourly provider reminders. While a receipt is active, Pushover owns reminders. NG polls the receipt about once a minute, backs off on poll failures and requests cancellation when all covered occurrences have resolved or been acknowledged. A failed poll does not trigger email. Confirmed expiry without acknowledgement enables renewal. Cancellation failures are retried until success or the configured expiry.

### Acknowledge from a trusted device

A device with buttons can confirm an alert without a personal link. Start the server with `--ng.ack-token-file` pointing to a private random value of at least 32 characters. It must differ from the recovery token. Send the alert's `fingerprint` from the webhook message:

```sh
curl --fail -H @/run/secrets/ng-acknowledge-header -H 'Content-Type: application/json' \
  -d '{"fingerprint":"00ff00000000abcd"}' https://alerts.example.org/ng/api/ack-alert
```

The header file contains one line, `X-NG-Acknowledge:` followed by the token. The answer `{"acknowledged":1}` counts the confirmed occurrences. Zero means that nothing waits for an acknowledgement. This happens if the alert has resolved, was already confirmed, belongs to an ordinary chain or has not reached any destination yet. Only that alert is confirmed. It asks again if it resolves and starts anew. The token cannot create silences or recover a destination. Browser requests are rejected.

## Status and recovery

Inspect `/ng/delivery` or `GET /ng/api/status` under the configured route prefix. Receiver names, failure categories, timestamps, pending occurrence counts and up to 100 recent events are visible to readers. Use names safe for display. Keep the endpoints private.

```sh
amtool --alertmanager.url=https://alerts.example.org delivery status
amtool --alertmanager.url=https://alerts.example.org delivery history
amtool --alertmanager.url=https://alerts.example.org delivery recover --token-file=/run/secrets/ng-recovery smtp
```

Recovery is disabled unless the server starts with `--ng.admin-token-file` pointing to a private random value of at least 32 characters. Use it only after confirming the provider can accept traffic. It clears the named destination's block and retry state. The next dispatch checks pending work normally. It does not resend successful batches. Avoid overriding a live quota reset.

## Persistence and restart

Single-instance mode opens `ng-delivery.sqlite` in `--storage.path`. Mount durable private storage with write permission for the server. The database uses SQLite WAL and full synchronization. For a file-level backup, stop the instance and copy the storage directory including any SQLite sidecars. Never share the file between replicas.

| Table | Contents |
| --- | --- |
| `destination` | Destination name, configuration and quota digests, failure count, category, block, last success and retry deadline |
| `occurrence` | Opaque group and occurrence identifiers, accepting destination, delivery, resolution, reminder and receipt state |
| `confirmation` | SHA-256 token digests and the exact occurrences each can acknowledge |
| `history` | Last 500 redacted delivery events |

Provider receipt IDs are private operational data. NG does not store rendered messages, recipient addresses or raw confirmation tokens in this journal. It prunes occurrences unseen for seven days and confirmation records older than seven days during dispatch.

On restart the journal preserves ownership, acknowledgement and cooldowns. Prometheus or another sender must replay the alerts. The journal has no alert payload queue and cannot recreate an unseen resolution by itself. Keep names, grouping and start times stable. Removing an accepting destination before outstanding work clears can strand its reminders or resolutions. Reintroduce the destination to finish that work.

## Metrics and checks

Scrape the normal `/metrics` endpoint. The following PromQL expressions distinguish a failing primary from a complete delivery outage.

```promql
# Destination attempts, failure categories and backup acceptances in 15 minutes
sum by (receiver) (increase(alertmanager_ng_delivery_attempts_total[15m]))
sum by (receiver, reason) (increase(alertmanager_ng_delivery_failures_total[15m]))
sum by (receiver) (increase(alertmanager_ng_delivery_fallbacks_total[15m]))

# Current destination blocks and remaining scheduled delay in seconds
alertmanager_ng_receiver_cooldown == 1
clamp_min(alertmanager_ng_receiver_next_retry_timestamp_seconds - time(), 0)

# Undelivered occurrences versus accepted occurrences awaiting confirmation
alertmanager_ng_pending_notifications > 0
alertmanager_ng_pending_acknowledgements > 0

# The journal could not be read during this scrape
alertmanager_ng_delivery_store_up == 0
```

`alertmanager_ng_receiver_consecutive_failures` and `alertmanager_ng_receiver_backoff_seconds` show the last computed destination state. `alertmanager_ng_build_info` includes NG and upstream versions. Monitor scrape availability separately and use a sustained pending count for delivery alerts.

Run `go test -race -count=1 ./notify/chain` to exercise restart, quota sharing, concurrency, bounded backoff, failover, scoped acknowledgement and emergency receipts with simulated providers and temporary databases.
