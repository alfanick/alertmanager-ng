// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/alecthomas/kingpin/v2"
	promconfig "github.com/prometheus/common/config"
)

func configureDeliveryCmd(app *kingpin.Application) {
	c := app.Command("delivery", "Inspect the Alertmanager NG delivery journal or clear a receiver cooldown.")
	for _, op := range []string{"status", "history", "recover"} {
		cmd := c.Command(op, map[string]string{"status": "Show pending work and receiver status.", "history": "Show recent delivery events.", "recover": "Clear a receiver cooldown with an operator token."}[op]).PreAction(requireAlertManagerURL)
		var receiver, tokenFile string
		if op == "recover" {
			cmd.Flag("token-file", "Path to the configured NG recovery token.").Required().StringVar(&tokenFile)
			cmd.Arg("receiver", "Name of the destination.").Required().StringVar(&receiver)
		}
		cmd.Action(execWithTimeout(func(ctx context.Context, _ *kingpin.ParseContext) error {
			return deliveryRequest(ctx, op, receiver, tokenFile)
		}))
	}
}

func deliveryRequest(ctx context.Context, op, receiver, tokenFile string) error {
	cfg := promconfig.DefaultHTTPClientConfig
	if httpConfigFile != "" {
		if alertmanagerURL.User != nil {
			return errors.New("basic authentication and http.config.file are mutually exclusive")
		}
		parsed, _, err := promconfig.LoadHTTPConfigFile(httpConfigFile)
		if err != nil {
			return fmt.Errorf("load HTTP config: %w", err)
		}
		cfg = *parsed
	}
	client, err := promconfig.NewClientFromConfig(cfg, "amtool")
	if err != nil {
		return fmt.Errorf("create HTTP client: %w", err)
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	method, endpoint := http.MethodGet, "status"
	var body []byte
	var key string
	if op == "recover" {
		endpoint, method = "recover", http.MethodPost
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return fmt.Errorf("read operator token: %w", err)
		}
		key = strings.TrimSpace(string(b))
		body, _ = json.Marshal(map[string]string{"receiver": receiver})
	}
	u := alertmanagerURL.JoinPath("ng", "api", endpoint)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	if op == "recover" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-NG-Recovery", key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch delivery data: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("delivery API: %s", resp.Status)
	}
	var result map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&result); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if op == "history" {
		return enc.Encode(result["history"])
	}
	delete(result, "history")
	return enc.Encode(result)
}
