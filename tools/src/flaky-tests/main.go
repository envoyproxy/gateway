// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

// Command flaky-tests reads the logs of failed CI jobs and prints a Markdown
// report of the tests that failed across different pull requests and pushes.
//
//	GH_TOKEN=$(gh auth token) go run ./src/flaky-tests -days 7
//
// The token only needs read access to actions.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"
)

// skippedJobs fail because of the change under test, or only repeat the result
// of other jobs, so their logs are not worth an API request.
var skippedJobs = map[string]bool{
	"changes":       true,
	"ci-checks":     true,
	"gen-check":     true,
	"license-check": true,
	"lint":          true,
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, time.Now().UTC()); err != nil {
		fmt.Fprintln(os.Stderr, "flaky-tests:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer, now time.Time) error {
	fs := flag.NewFlagSet("flaky-tests", flag.ContinueOnError)
	repo := fs.String("repo", "envoyproxy/gateway", "repository to read, as OWNER/NAME")
	workflow := fs.String("workflow", "build_and_test.yaml", "file name of the workflow to read")
	days := fs.Int("days", 7, "how many days of workflow runs to read")
	workers := fs.Int("workers", 8, "how many requests to send at the same time")
	apiURL := fs.String("api-url", "https://api.github.com", "GitHub API URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *days <= 0 || *workers <= 0 {
		return errors.New("-days and -workers must be positive")
	}
	token := os.Getenv("GH_TOKEN")
	if token == "" {
		return errors.New("GH_TOKEN is not set")
	}

	c := newClient(*apiURL, *repo, token)
	since := now.AddDate(0, 0, -*days)
	r, err := collect(ctx, c, *workflow, since, *workers)
	if err != nil {
		return err
	}
	r.since, r.until = since, now
	_, err = io.WriteString(out, r.markdown())
	return err
}

// collect reads the workflow runs created since the given time and the logs of
// their failed jobs.
func collect(ctx context.Context, c *client, workflow string, since time.Time, workers int) (*report, error) {
	runs, err := c.runs(ctx, workflow, since)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	r := &report{runs: len(runs)}
	fmt.Fprintf(os.Stderr, "reading the jobs of %d runs\n", len(runs))

	jobs := make([][]job, len(runs))
	errs := make([]error, len(runs))
	parallel(workers, len(runs), func(i int) {
		if runs[i].mayHaveFailures() {
			jobs[i], errs[i] = c.jobs(ctx, runs[i].ID)
		}
	})
	if err := errors.Join(errs...); err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}

	for i := range runs {
		for _, j := range jobs[i] {
			if j.Conclusion == "failure" && !skippedJobs[j.kind()] {
				r.failures = append(r.failures, newFailure(runs[i], j, jobs[i]))
			}
		}
	}
	fmt.Fprintf(os.Stderr, "reading the logs of %d failed jobs\n", len(r.failures))
	parallel(workers, len(r.failures), func(i int) {
		f := &r.failures[i]
		log, err := c.log(ctx, f.job.ID)
		if err != nil {
			// A log can be missing, e.g. when the runner died. The report says how many were.
			fmt.Fprintf(os.Stderr, "log of job %d: %v\n", f.job.ID, err)
			return
		}
		f.logRead = true
		f.tests = failedTests(log, suiteJobs[f.job.kind()])
		f.cause = failureCause(log)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if n := r.unread(); n > 0 && n == len(r.failures) {
		return nil, fmt.Errorf("none of the %d job logs could be read", n)
	}
	return r, nil
}

// parallel calls f for 0 to n-1, with at most the given number of calls at once.
func parallel(workers, n int, f func(int)) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, workers)
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			f(i)
		})
	}
	wg.Wait()
}

// kind is the job name without its matrix values.
func (j job) kind() string {
	kind, _, _ := strings.Cut(j.Name, " (")
	return kind
}
