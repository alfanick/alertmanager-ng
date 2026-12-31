# Alert sources and Grafana snapshots

When an alert comes from Prometheus, **Source** can open the original PromQL in Grafana Explore. Click a snapshot to inspect the same query and time range. Other alert senders keep their original HTTP or HTTPS links.

![Example alert groups with cached Grafana snapshots](site/screenshots/alerts-light.png)

## Set up links

For personal links, open **Settings → Grafana**, enter a Grafana base URL and the UID of the Prometheus data source, then save. Use the UID from the data source settings, which can differ from its name. Clear the URL to use Prometheus, or restore the server settings. These choices apply to this browser and Alertmanager path. They do not change notification templates.

To set defaults for everyone, create a separate `grafana.yml` and start Alertmanager NG with `--ng.grafana-config-file=/etc/alertmanager/grafana.yml`. Omit the flag for the original generator links.

```yaml
url: https://grafana.example.org
datasource_uid: prometheus
prometheus_url: https://prometheus.example.org
```

Use the base path if either service runs behind a path prefix. Use HTTPS except for loopback testing. Credentials, query strings and fragments are invalid in base URLs.

- `url` and `datasource_uid` together enable Explore links. Operators sign in to Grafana with their own permissions.
- `prometheus_url` is optional and can also be used alone. It replaces a container-only origin and prefix for Prometheus `/graph` and `/query` links with a single `g0.expr`. It preserves query parameters. Only configure this mapping when the alerts refer to the same Prometheus data.
- The default HTML email uses the server setting. Custom notification templates can use `{{ or .SourceURL .GeneratorURL }}`. The original generator URL stays available to integrations. Building a notification makes no Grafana requests.

Restart after changing the settings file. Personal settings can disable images or choose another Explore destination. They cannot change where the server sends requests.

## Add snapshots

Snapshots need [Grafana image rendering](https://grafana.com/docs/grafana/latest/setup-grafana/image-rendering/) with Explore support and a dedicated read-only Grafana service account. Grant it only the access needed to query the selected Prometheus data source, read alerting rules via the data source proxy and render Explore. **Anyone with access to this Alertmanager interface can see the returned plots.** Restrict the interface and the data source accordingly. Keep image rendering off if viewers have different access to the data.

Mount a token file readable only by the service, then add these fields to `grafana.yml`.

```yaml
token_file: /run/secrets/grafana-viewer
buffer: 5m
refresh_interval: 15m
```

The token file contains one service account token. Relative paths resolve beside the settings file. NG reads it on each upstream request, so it can be rotated in place. Never put a token in a URL, browser setting or repository. Without a token file the links still work and NG makes no Grafana requests.

### What the picture shows

1. NG looks up the current occurrence by its fingerprint and start time. It checks the alert name and original expression against the configured Prometheus alerting rules. A browser cannot submit a query or destination to the renderer.
2. The start of the picture precedes the alert by the rule's pending duration, one evaluation interval, the largest recognized PromQL range selector and the buffer. With `for: 2m`, a 15-second interval, `rate(...[5m])` and the default buffer, the graph begins 12 minutes and 15 seconds before the firing time.
3. The other end is the last observed update or explicit resolution plus the buffer. A firing alert's future expiration is a renewal deadline. The dashed edges mark the firing interval. Times are UTC. A graph may have empty space while the trailing buffer fills or when the alert expression filters out samples.
4. The group shows the first instance. Expand it to see each alert's own picture. Both appearances use the same image. A rule returning multiple series shows the full result of the original expression.

Without an available snapshot the Explore link uses the alert timestamps and buffers alone. Grafana sign-in, rule lookup or rendering failures do not block routing, silencing or delivery.

### Refresh and retention

Visible cards request pictures on demand. The browser shares requests and keeps up to 64 recent entries. The server coalesces requests, allows two concurrent renders and keeps up to 256 entries or 32 MiB in memory per instance. It reuses the last good image on errors and waits a minute before retrying. It never schedules a background render.

Continued observations can advance the picture once per refresh interval. Once the trailing buffer has filled, a later request can capture one final image for that occurrence while Alertmanager still has it. New occurrences have separate cache keys. Restarting, eviction or a change of instance can cause another render. This cache is intended for the current alert list, with no long-term alert archive.

`buffer` accepts 1 second to 24 hours and `refresh_interval` accepts 1 minute to 24 hours. The defaults are 5 and 15 minutes respectively.

### Check the installation

Open an alert from the selected Prometheus server. Confirm that **Source** opens the correct [Explore](https://grafana.com/docs/grafana/latest/visualizations/explore/get-started-with-explore/) query. Check the thumbnail's time range against the rule and the last update. A reload or a change of appearance should reuse the chart.

If a graph is unavailable, check the service account's access to `/api/datasources/proxy/uid/<uid>/api/v1/rules?type=alert` and `/render/explore`, the renderer and callback URL, and the exact rule name and expression. NG recognizes the time-series grid in the light Explore render and only caches the chart area. Empty panels and unsupported layouts can leave the graph unavailable. The UI never receives the service token or a raw renderer error page.
