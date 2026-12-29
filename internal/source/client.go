// Package source imports songs from an external source the user runs. Sonora
// only knows the HTTP contract in docs/external-source.md: it ships no source
// and has no knowledge of where one gets its files.
package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	requestTimeout = 15 * time.Second
	maxJSONBytes   = 4 << 20
	maxFileBytes   = 2 << 30
)

var errFileTooLarge = errors.New("source: file is too large")

// Job states a source reports.
const (
	jobQueued  = "queued"
	jobRunning = "running"
	jobDone    = "done"
	jobFailed  = "failed"
)

type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

type result struct {
	ID       string `json:"id"`
	Artist   string `json:"artist"`
	Title    string `json:"title"`
	Album    string `json:"album"`
	Duration int    `json:"duration"`
	Format   string `json:"format"`
	BitRate  int    `json:"bitrate"`
	CoverURL string `json:"cover_url"`
}

type job struct {
	State string `json:"state"`
	Error string `json:"error"`
}

func NewClient(rawURL, token string) (*Client, error) {
	base, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("source: parsing URL: %w", err)
	}
	if (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, errors.New("source: URL must be absolute and use http or https")
	}
	return &Client{base: base, token: token, http: &http.Client{}}, nil
}

func (c *Client) search(ctx context.Context, text string) ([]result, error) {
	var body struct {
		Results []result `json:"results"`
	}
	if err := c.json(ctx, http.MethodGet, url.Values{"q": {text}}, nil, &body, "search"); err != nil {
		return nil, err
	}
	return body.Results, nil
}

func (c *Client) startJob(ctx context.Context, sourceID string) (string, error) {
	var body struct {
		JobID string `json:"job_id"`
	}
	if err := c.json(ctx, http.MethodPost, nil, map[string]string{"id": sourceID}, &body, "jobs"); err != nil {
		return "", err
	}
	if body.JobID == "" {
		return "", errors.New("source: response has no job_id")
	}
	return body.JobID, nil
}

func (c *Client) job(ctx context.Context, jobID string) (job, error) {
	var body job
	err := c.json(ctx, http.MethodGet, nil, nil, &body, "jobs", url.PathEscape(jobID))
	return body, err
}

// download copies the finished file of a job to w. It has no timeout of its
// own because size decides how long it takes; ctx bounds it.
func (c *Client) download(ctx context.Context, jobID string, w io.Writer) error {
	resp, err := c.do(ctx, http.MethodGet, nil, nil, "jobs", url.PathEscape(jobID), "file")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	written, err := io.Copy(w, io.LimitReader(resp.Body, maxFileBytes+1))
	if err != nil {
		return fmt.Errorf("source: downloading file: %w", err)
	}
	if written > maxFileBytes {
		return errFileTooLarge
	}
	return nil
}

func (c *Client) json(ctx context.Context, method string, params url.Values, in, out any, path ...string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	var body io.Reader
	if in != nil {
		encoded, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("source: encoding request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	resp, err := c.do(ctx, method, params, body, path...)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBytes)).Decode(out); err != nil {
		return fmt.Errorf("source: decoding response: %w", err)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method string, params url.Values, body io.Reader, path ...string) (*http.Response, error) {
	target := c.base.JoinPath(path...)
	if len(params) > 0 {
		target.RawQuery = params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("source: building request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("source: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("source: %s returned %s", target.Path, resp.Status)
	}
	return resp, nil
}
