// SPDX-License-Identifier: Apache-2.0

// Command healthcheck checks the local Alertmanager NG HTTP server.
package main

import (
	"io"
	"net/http"
	"os"
	"time"
)

func healthy(url string) bool {
	c := http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := c.Get(url)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 16))
	return err == nil && res.StatusCode == http.StatusOK && string(data) == "OK"
}

func main() {
	if len(os.Args) != 2 || !healthy(os.Args[1]) {
		os.Exit(1)
	}
}
