// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package pushover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Monthly quota reset follows US Central time, including in minimal images.

	"github.com/prometheus/alertmanager/notify"
)

// The provider asks clients to limit concurrent API requests to two.
// The gate covers the complete response, across managed receivers.
var (
	pushoverSlots = make(chan struct{}, 2)
	receiptID     = regexp.MustCompile("^[a-zA-Z0-9_-]{1,256}$")
)

type apiResponse struct {
	Status       int      `json:"status"`
	Receipt      string   `json:"receipt"`
	Acknowledged int      `json:"acknowledged"`
	Expired      int      `json:"expired"`
	Errors       []string `json:"errors"`
}

func request(ctx context.Context, client *http.Client, method, endpoint string, params url.Values) (apiResponse, int, http.Header, error) {
	var reply apiResponse
	select {
	case pushoverSlots <- struct{}{}:
		defer func() { <-pushoverSlots }()
	case <-ctx.Done():
		return reply, 0, nil, ctx.Err()
	}
	var body io.Reader
	if method == http.MethodGet {
		endpoint += "?" + params.Encode()
	} else {
		body = strings.NewReader(params.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return reply, 0, nil, errors.New("invalid Pushover endpoint")
	}
	req.Header.Set("User-Agent", notify.UserAgentHeader)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	restricted := *client
	restricted.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := restricted.Do(req)
	if err != nil {
		return reply, 0, nil, errors.New("failed to send Pushover request")
	}
	defer resp.Body.Close()
	// Never propagate response text, URLs or JSON parser errors to tracing.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil || json.Unmarshal(raw, &reply) != nil {
		return apiResponse{}, resp.StatusCode, resp.Header, errors.New("invalid Pushover response")
	}
	return reply, resp.StatusCode, resp.Header, nil
}

func quotaReset(h http.Header, messages []string, now time.Time) time.Time {
	exhausted := h.Get("X-Limit-App-Remaining") == "0"
	for _, message := range messages {
		msg := strings.ToLower(message)
		if strings.Contains(msg, "quota") || (strings.Contains(msg, "month") && strings.Contains(msg, "limit")) {
			exhausted = true
		}
	}
	if !exhausted {
		return time.Time{}
	}
	if reset, err := strconv.ParseInt(h.Get("X-Limit-App-Reset"), 10, 64); err == nil && reset > now.Unix() && reset <= now.Add(32*24*time.Hour).Unix() {
		return time.Unix(reset, 0)
	}
	central, err := time.LoadLocation("America/Chicago")
	if err != nil {
		return time.Time{}
	}
	t := now.In(central)
	return time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, central)
}

func (n *Notifier) sendDelivery(ctx context.Context, d *notify.Delivery, parameters url.Values) notify.NotifyVerdict {
	reply, status, h, err := request(ctx, n.client, http.MethodPost, n.apiURL, parameters)
	if status == http.StatusTooManyRequests || h.Get("X-Limit-App-Remaining") == "0" {
		if reset := quotaReset(h, reply.Errors, time.Now()); !reset.IsZero() {
			d.Quota = true
			if reset.After(d.RetryAt) {
				d.RetryAt = reset
			}
		}
	}
	if status != 0 && status != http.StatusOK {
		reason := notify.GetFailureReasonFromStatusCode(status)
		err := fmt.Errorf("unexpected Pushover HTTP status %d", status)
		if status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500 {
			return notify.Retry(5*time.Second, err, reason)
		}
		if status == http.StatusBadRequest {
			reason = notify.ConfigErrorReason
		}
		return notify.Unrecoverable(err, reason)
	}
	if err != nil {
		return notify.Retry(5*time.Second, err, notify.RequestErrorReason)
	}
	if reply.Status != 1 {
		return notify.Unrecoverable(errors.New("notification rejected by Pushover"), notify.ConfigErrorReason)
	}
	// A provider acceptance is final, even if its optional metadata is absent.
	if receiptID.MatchString(reply.Receipt) {
		d.Receipt = reply.Receipt
		d.ReceiptExpiresAt = time.Now().Add(time.Duration(n.conf.Expire))
	}
	return notify.Success()
}

// Receipt polls for acknowledgement or cancels provider-side retries for a
// resolved emergency. Use the live token file, never a journalled credential.
func (n *Notifier) Receipt(ctx context.Context, id string, cancel bool) (acked, expired bool, err error) {
	if !receiptID.MatchString(id) {
		return false, false, errors.New("invalid Pushover receipt")
	}
	token := string(n.conf.Token)
	if token == "" {
		b, err := os.ReadFile(n.conf.TokenFile)
		if err != nil {
			return false, false, errors.New("cannot read Pushover token file")
		}
		token = strings.TrimSpace(string(b))
	}
	if token == "" || strings.Contains(token, "{{") {
		return false, false, errors.New("cannot check Pushover receipts without a static app token")
	}
	client, err := n.receiptClient()
	if err != nil {
		return false, false, errors.New("cannot initialize Pushover receipt client")
	}
	method := http.MethodGet
	suffix := id + ".json"
	if cancel {
		method = http.MethodPost
		suffix = id + "/cancel.json"
	}
	endpoint, err := url.JoinPath(n.apiURL, "..", "receipts", suffix)
	if err != nil {
		return false, false, errors.New("invalid Pushover endpoint")
	}
	reply, status, _, err := request(ctx, client, method, endpoint, url.Values{"token": {token}})
	if err != nil {
		return false, false, err
	}
	if status != http.StatusOK || reply.Status != 1 {
		return false, false, fmt.Errorf("receipt rejected by Pushover (HTTP %d)", status)
	}
	return reply.Acknowledged == 1, reply.Expired == 1 || cancel, nil
}
