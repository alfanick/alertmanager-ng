// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package template

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

func TestDefaultHTMLNotification(t *testing.T) {
	t.Parallel()
	tmpl, err := FromGlobs(nil)
	require.NoError(t, err)
	const (
		base    = "https://am.example.org/prefix"
		ack     = base + "/ng/ack#example"
		source  = "https://prom.example.org/graph?expr=up&tab=1"
		message = `{{ template "email.default.html" . }}`
	)
	start := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	data := Data{
		ExternalURL: base, AckURL: ack, Receiver: "ops", Status: "firing",
		GroupLabels:  KV{"alertname": "DiskSpaceLow", "region": "west"},
		CommonLabels: KV{"severity": "warning"},
		Alerts: Alerts{
			{
				Status: "firing", StartsAt: start, GeneratorURL: source,
				Labels:      KV{"instance": `store "one"+2`, "nonstandard name": "label"},
				Annotations: KV{"summary": `<img src="unexpected">`},
			},
			{Status: "resolved", EndsAt: start.Add(time.Hour), Labels: KV{"instance": "store-02"}},
		},
	}
	body, err := tmpl.ExecuteHTMLString(message, &data)
	require.NoError(t, err)
	require.Contains(t, body, "2 alerts for DiskSpaceLow")
	require.Contains(t, body, "region=west")
	require.Contains(t, body, "Firing · 1")
	require.Contains(t, body, "Resolved · 1")
	require.Contains(t, body, "Since 2026-01-02 15:04:05 UTC")
	require.Contains(t, body, "Resolved 2026-01-02 16:04:05 UTC")
	require.Contains(t, body, "prefers-color-scheme: dark")
	require.Contains(t, body, "&lt;img")
	require.Contains(t, body, "nonstandard name")
	require.Equal(t, 1, strings.Count(body, ack))

	doc, err := html.Parse(strings.NewReader(body))
	require.NoError(t, err)
	var links []string
	for node := range doc.Descendants() {
		if node.Type != html.ElementNode {
			continue
		}
		require.NotContains(t, []string{"script", "img", "link"}, node.Data)
		for _, attr := range node.Attr {
			if attr.Key == "href" {
				link, err := url.PathUnescape(attr.Val)
				require.NoError(t, err)
				links = append(links, link)
			}
		}
	}
	require.ElementsMatch(t, []string{
		ack, source, base, base + "/#/alerts?receiver=ops",
		base + `/#/alerts?filter={instance="store \"one\"+2"}`,
		base + `/#/alerts?filter={instance="store-02"}`,
	}, links)

	data.Alerts = data.Alerts[1:]
	data.Status = "resolved"
	data.AckURL = ""
	body, err = tmpl.ExecuteHTMLString(message, &data)
	require.NoError(t, err)
	require.Contains(t, body, "1 alert for DiskSpaceLow")
	require.Contains(t, body, "Resolved · 1")
	require.NotContains(t, body, "Firing ·")
	require.NotContains(t, body, "Acknowledge")
	require.NotContains(t, body, ack)
}
