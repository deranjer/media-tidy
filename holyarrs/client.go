// Package holyarrs is a small client for the HolyArrs plugin hook API.
package holyarrs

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
	"time"
)

// Client talks to HolyArrs as the plugin.
type Client struct {
	Target string // e.g. http://127.0.0.1:6262
	Token  string
	HTTP   *http.Client
}

var ErrNoTarget = errors.New("HOLYARRS_PLUGIN_TARGET or HOLYARRS_PLUGIN_TOKEN is not set")

// FromEnv reads the address and token HolyArrs starts the plugin with.
func FromEnv() (*Client, error) {
	t, k := os.Getenv("HOLYARRS_PLUGIN_TARGET"), os.Getenv("HOLYARRS_PLUGIN_TOKEN")
	if t == "" || k == "" {
		return nil, ErrNoTarget
	}
	return &Client{Target: strings.TrimRight(t, "/"), Token: k, HTTP: &http.Client{Timeout: 60 * time.Second}}, nil
}

// StatusError is a non-2xx answer.
type StatusError struct {
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("holyarrs answered %d: %s", e.Status, e.Body)
}

// Job is one piece of work handed out by a hook.
type Job struct {
	ID      string          `json:"id"`
	Op      string          `json:"op"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

func (c *Client) call(ctx context.Context, method, path string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Target+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, &StatusError{resp.StatusCode, strings.TrimSpace(string(b))}
	}
	if out != nil && resp.StatusCode == http.StatusOK && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, fmt.Errorf("reading the answer: %w", err)
		}
	}
	return resp.StatusCode, nil
}

// Poll waits up to about 25 seconds for a job on hook. It returns nil, nil
// when none came.
func (c *Client) Poll(ctx context.Context, hook string) (*Job, error) {
	var j Job
	status, err := c.call(ctx, http.MethodGet, "/api/v1/plugin-hooks/"+hook, nil, &j)
	if err != nil || status == http.StatusNoContent || j.ID == "" {
		return nil, err
	}
	return &j, nil
}

// Answer sends the result of a job.
func (c *Client) Answer(ctx context.Context, hook, job string, data any) error {
	_, err := c.call(ctx, http.MethodPost, "/api/v1/plugin-hooks/"+hook, map[string]any{"job": job, "data": data}, nil)
	return err
}

// Fail tells HolyArrs the job could not be done.
func (c *Client) Fail(ctx context.Context, hook, job, why string) error {
	_, err := c.call(ctx, http.MethodPost, "/api/v1/plugin-hooks/"+hook, map[string]any{"job": job, "error": why}, nil)
	return err
}

// Get calls a GET route and decodes the JSON answer into out.
func (c *Client) Get(ctx context.Context, path string, out any) error {
	_, err := c.call(ctx, http.MethodGet, path, nil, out)
	return err
}

// Picture reads a picture HolyArrs keeps. path must be one of its artwork
// addresses, so nothing else is ever asked for with it.
func (c *Client) Picture(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/api/v1/artwork/") || strings.Contains(path, "..") {
		return nil, fmt.Errorf("not one of HolyArrs' pictures: %s", path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Target+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{resp.StatusCode, "reading a picture"}
	}
	return b, nil
}

// Send calls a route with a JSON body and returns the status.
func (c *Client) Send(ctx context.Context, method, path string, in, out any) (int, error) {
	return c.call(ctx, method, path, in, out)
}

// Page is one plugin page (pages.add).
type Page struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	File     string   `json:"file"`
	OnTitles []string `json:"on_titles,omitempty"`
	Sidebar  *Sidebar `json:"sidebar,omitempty"`
}

// Sidebar suggests where a page goes once the owner turns on its "In the
// sidebar" switch.
type Sidebar struct {
	Section string `json:"section"`
	Weight  int    `json:"weight"`
}

// DeclarePages sends the plugin's pages. HolyArrs before 1.4.1 refuses
// sidebar and before 1.4.0 on_titles, so it tries again without them.
func (c *Client) DeclarePages(ctx context.Context, pages []Page) error {
	send := func() (int, error) {
		return c.call(ctx, http.MethodPut, "/api/v1/plugin-hooks/pages", pages, nil)
	}
	status, err := send()
	if status == http.StatusBadRequest {
		pages = append([]Page(nil), pages...)
		for i := range pages {
			pages[i].Sidebar = nil
		}
		status, err = send()
	}
	if status == http.StatusBadRequest {
		for i := range pages {
			pages[i].OnTitles = nil
		}
		_, err = send()
	}
	return err
}

// Patient is the same client with a longer wait, for calls that may copy a
// whole video.
func (c *Client) Patient(d time.Duration) *Client {
	return &Client{Target: c.Target, Token: c.Token, HTTP: &http.Client{Timeout: d, Transport: c.HTTP.Transport}}
}

// FileAnswer answers a page "file" job. Body goes as base64.
type FileAnswer struct {
	Status int    `json:"status"`
	Type   string `json:"type,omitempty"`
	Body   []byte `json:"body,omitempty"`
}
