package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

// Client speaks to a runtime's admin socket.
type Client struct {
	http *http.Client
}

// Dial is a client of the socket at path. Nothing connects until a call,
// and a call connects only to a socket of this user's in a directory that
// the user alone may use (CheckDir): in a shared directory such as /tmp,
// another user could have made it first.
func Dial(path string) *Client {
	return &Client{http: &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if err := checkSocket(path); err != nil {
				return nil, err
			}
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}}
}

// Info is what runs.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var info Info
	return info, c.get(ctx, "/v1/info", &info)
}

// Stats is the PHP threads now.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	return s, c.get(ctx, "/v1/stats", &s)
}

// Config is where the settings come from.
func (c *Client) Config(ctx context.Context) (Config, error) {
	var cfg Config
	return cfg, c.get(ctx, "/v1/config", &cfg)
}

// Reload gives the server the code on disk now.
func (c *Client) Reload(ctx context.Context) error { return c.post(ctx, "/v1/reload") }

// Drain has the readiness endpoint answer 503 while the server goes on.
func (c *Client) Drain(ctx context.Context) error { return c.post(ctx, "/v1/drain") }

// Stop stops the server as a SIGTERM does.
func (c *Client) Stop(ctx context.Context) error { return c.post(ctx, "/v1/stop") }

// Logs writes the server's recent log lines to w, and with follow the new
// ones as they come, until ctx ends.
func (c *Client) Logs(ctx context.Context, follow bool, w io.Writer) error {
	url := "http://cairo/v1/logs"
	if follow {
		url += "?follow=1"
	}
	resp, err := c.do(ctx, http.MethodGet, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(w, resp.Body)
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	return err
}

func (c *Client) get(ctx context.Context, path string, v any) error {
	resp, err := c.do(ctx, http.MethodGet, "http://cairo"+path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

func (c *Client) post(ctx context.Context, path string) error {
	resp, err := c.do(ctx, http.MethodPost, "http://cairo"+path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var a Answer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&a); err != nil {
		return err
	}
	if !a.Done {
		return errors.New(a.Error)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusConflict {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("%s %s: %s: %s", method, strings.TrimPrefix(url, "http://cairo"), resp.Status, strings.TrimSpace(string(b)))
	}
	return resp, nil
}
