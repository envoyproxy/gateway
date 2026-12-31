// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	maxAttempts = 4
	// maxRuns is how many runs GitHub returns for one search, whatever the paging.
	maxRuns = 1000
)

type workflowRun struct {
	ID             int64  `json:"id"`
	Event          string `json:"event"`
	HeadBranch     string `json:"head_branch"`
	Conclusion     string `json:"conclusion"`
	RunAttempt     int    `json:"run_attempt"`
	HeadRepository struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
}

// mayHaveFailures is false for runs that passed, or never started, at the first
// attempt. A later attempt can hide failures behind a passing run.
func (r workflowRun) mayHaveFailures() bool {
	if r.RunAttempt > 1 {
		return true
	}
	switch r.Conclusion {
	case "", "success", "skipped", "action_required":
		return false
	}
	return true
}

type job struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	Conclusion string    `json:"conclusion"`
	RunAttempt int       `json:"run_attempt"`
	StartedAt  time.Time `json:"started_at"`
	HTMLURL    string    `json:"html_url"`
}

// statusError is a response other than 200 OK.
type statusError struct {
	code int
	wait time.Duration // how long GitHub asked to wait, if it did
}

func (e *statusError) Error() string {
	return fmt.Sprintf("GitHub answered %d %s", e.code, http.StatusText(e.code))
}

func (e *statusError) temporary() bool {
	return e.code >= 500 || e.code == http.StatusTooManyRequests || e.wait > 0
}

type client struct {
	base    string
	token   string
	http    *http.Client
	backoff time.Duration
}

func newClient(apiURL, repo, token string) *client {
	return &client{
		base:    apiURL + "/repos/" + repo + "/actions",
		token:   token,
		http:    &http.Client{Timeout: 2 * time.Minute},
		backoff: 2 * time.Second,
	}
}

func (c *client) runs(ctx context.Context, workflow string, since time.Time) ([]workflowRun, error) {
	var all []workflowRun
	seen := map[int64]bool{}
	for page := 1; ; page++ {
		var res struct {
			TotalCount int           `json:"total_count"`
			Runs       []workflowRun `json:"workflow_runs"`
		}
		q := url.Values{
			"created":  {">=" + since.Format(time.RFC3339)},
			"per_page": {"100"},
			"page":     {strconv.Itoa(page)},
		}
		if err := c.getJSON(ctx, "/workflows/"+url.PathEscape(workflow)+"/runs?"+q.Encode(), &res); err != nil {
			return nil, err
		}
		if res.TotalCount > maxRuns {
			return nil, fmt.Errorf("%d runs, but GitHub returns at most %d: use fewer days", res.TotalCount, maxRuns)
		}
		for _, r := range res.Runs {
			// Runs created while paging move older ones to the next page.
			if !seen[r.ID] {
				seen[r.ID] = true
				all = append(all, r)
			}
		}
		if len(res.Runs) < 100 {
			return all, nil
		}
	}
}

// jobs returns the jobs of every attempt of a run.
func (c *client) jobs(ctx context.Context, runID int64) ([]job, error) {
	all, err := c.jobPages(ctx, runID, 100)
	// GitHub times out on large pages of runs with several attempts.
	var status *statusError
	if errors.As(err, &status) && status.code >= 500 {
		all, err = c.jobPages(ctx, runID, 30)
	}
	if err != nil {
		return nil, fmt.Errorf("run %d: %w", runID, err)
	}
	return all, nil
}

func (c *client) jobPages(ctx context.Context, runID int64, perPage int) ([]job, error) {
	var all []job
	for page := 1; ; page++ {
		var res struct {
			Jobs []job `json:"jobs"`
		}
		path := fmt.Sprintf("/runs/%d/jobs?filter=all&per_page=%d&page=%d", runID, perPage, page)
		if err := c.getJSON(ctx, path, &res); err != nil {
			return nil, err
		}
		all = append(all, res.Jobs...)
		if len(res.Jobs) < perPage {
			return all, nil
		}
	}
}

func (c *client) log(ctx context.Context, jobID int64) ([]byte, error) {
	return c.get(ctx, fmt.Sprintf("/jobs/%d/logs", jobID))
}

func (c *client) getJSON(ctx context.Context, path string, v any) error {
	body, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

// get retries network errors, server errors and rate limits.
func (c *client) get(ctx context.Context, path string) ([]byte, error) {
	for attempt := 1; ; attempt++ {
		body, err := c.getOnce(ctx, path)
		if err == nil {
			return body, nil
		}
		wait := c.backoff << (attempt - 1)
		var status *statusError
		if errors.As(err, &status) {
			if !status.temporary() {
				return nil, err
			}
			wait = max(wait, status.wait)
		}
		if attempt == maxAttempts {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
}

func (c *client) getOnce(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	// Logs redirect to another host; net/http does not send it this header.
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{code: resp.StatusCode, wait: retryAfter(resp.Header, time.Now())}
	}
	return io.ReadAll(resp.Body)
}

// retryAfter reads how long to wait from the rate limit headers.
func retryAfter(h http.Header, now time.Time) time.Duration {
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil {
		return time.Duration(s) * time.Second
	}
	if h.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return max(time.Unix(reset, 0).Sub(now), 0) + time.Second
		}
	}
	return 0
}
