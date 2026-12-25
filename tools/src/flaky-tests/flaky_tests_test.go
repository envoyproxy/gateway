// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFailedTests(t *testing.T) {
	suiteLog := `2026-12-11T02:37:06.3760097Z     timing.go:72: FAIL ZoneAwareRouting (1m41.575s)
2026-12-11T02:37:06.3971129Z --- FAIL: TestE2E (1946.17s)
2026-12-11T02:37:06.4704086Z     --- FAIL: TestE2E/ZoneAwareRouting (103.29s)
2026-12-11T02:37:06.4704825Z         --- FAIL: TestE2E/ZoneAwareRouting/only_local_zone (41.42s)
2026-12-11T02:37:06.4704825Z     --- PASS: TestE2E/WeightedRoute (1.42s)
2026-12-11T02:37:06.4709429Z FAIL
`
	for _, tc := range []struct {
		name     string
		log      string
		subtests bool
		want     []string
	}{
		{"suite", suiteLog, true, []string{"TestE2E/ZoneAwareRouting"}},
		{"unit tests", suiteLog, false, []string{"TestE2E"}},
		{"suite setup", "--- FAIL: TestE2E (3.17s)\n", true, []string{"TestE2E"}},
		{"colored", "\x1b[31m--- FAIL: TestTranslate (0.1s)\x1b[0m\n", false, []string{"TestTranslate"}},
		{"no failure", "--- PASS: TestE2E (3.17s)\n", true, nil},
		{"markdown in the name", "--- FAIL: TestE2E/x`|@someone[a](b) (1s)\n", true, []string{"TestE2E/x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := failedTests([]byte(tc.log), tc.subtests); !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFailureCause(t *testing.T) {
	for _, tc := range []struct{ log, want string }{
		{"make[1]: *** [tools/make/kube.mk:423: create-cluster] Error 1\nmake: *** [Makefile:18: _run] Error 2\n", "make create-cluster"},
		{"The runner has received a shutdown signal.\n", "unknown"},
	} {
		if got := failureCause([]byte(tc.log)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestCode(t *testing.T) {
	if got, want := code("a`|\n@b"), "`a@b`"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, tc := range []struct {
		name   string
		header map[string]string
		want   time.Duration
	}{
		{"none", nil, 0},
		{"asked to wait", map[string]string{"Retry-After": "7"}, 7 * time.Second},
		{"limit reached", map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1060"}, 61 * time.Second},
		{"limit not reached", map[string]string{"X-RateLimit-Remaining": "5", "X-RateLimit-Reset": "1060"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			for k, v := range tc.header {
				h.Set(k, v)
			}
			if got := retryAfter(h, now); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// fakeGitHub serves four runs: two pull requests and a push where TestE2E/Flaky
// failed, one of them passing on rerun, and a run that passed at once.
func fakeGitHub(t *testing.T) *httptest.Server {
	t.Helper()
	run := func(id int, event, branch, conclusion string, attempt int) string {
		return fmt.Sprintf(`{"id":%d,"event":%q,"head_branch":%q,"conclusion":%q,"run_attempt":%d,"head_repository":{"full_name":"o/r"}}`,
			id, event, branch, conclusion, attempt)
	}
	job := func(id int, name, conclusion string, attempt int) string {
		return fmt.Sprintf(`{"id":%d,"name":%q,"conclusion":%q,"run_attempt":%d,"started_at":"2026-12-24T0%d:00:00Z","html_url":"https://example.com/%d"}`,
			id, name, conclusion, attempt, attempt, id)
	}
	jobs := map[string][]string{
		"1": {
			job(11, "e2e-test (v1.37.0, ipv4)", "failure", 1),
			job(12, "e2e-test (v1.37.0, ipv4)", "success", 2),
			job(13, "ci-checks", "failure", 1),
		},
		"2": {job(21, "e2e-test (v1.37.0, ipv4)", "failure", 1), job(22, "coverage-test", "failure", 1)},
		"3": {job(31, "e2e-test (v1.36.4, ipv6)", "failure", 1), job(32, "conformance-test", "failure", 1)},
	}
	logs := map[string]string{
		"11": "--- FAIL: TestE2E (1s)\n    --- FAIL: TestE2E/Flaky (1s)\n",
		"21": "    --- FAIL: TestE2E/Flaky (1s)\n",
		"22": "--- FAIL: TestBrokenByThisPR (1s)\n",
		"31": "    --- FAIL: TestE2E/Flaky (1s)\n",
		"32": "make[1]: *** [tools/make/kube.mk:423: create-cluster] Error 1\n",
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/o/r/actions/workflows/ci.yaml/runs", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"total_count":4,"workflow_runs":[%s]}`, strings.Join([]string{
			run(1, "pull_request", "a", "success", 2),
			run(2, "pull_request", "b", "failure", 1),
			run(3, "push", "main", "failure", 1),
			run(4, "pull_request", "c", "success", 1),
		}, ","))
	})
	mux.HandleFunc("GET /repos/o/r/actions/runs/{id}/jobs", func(w http.ResponseWriter, r *http.Request) {
		// Run 1 is too large for GitHub to list in pages of 100.
		if r.PathValue("id") == "1" && r.FormValue("per_page") == "100" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		list, ok := jobs[r.PathValue("id")]
		if !ok {
			t.Errorf("listed the jobs of run %s", r.PathValue("id"))
		}
		fmt.Fprintf(w, `{"jobs":[%s]}`, strings.Join(list, ","))
	})
	mux.HandleFunc("GET /repos/o/r/actions/jobs/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		log, ok := logs[r.PathValue("id")]
		if !ok {
			t.Errorf("read the log of job %s", r.PathValue("id"))
		}
		fmt.Fprint(w, log)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestReport(t *testing.T) {
	c := newClient(fakeGitHub(t).URL, "o/r", "token")
	c.backoff = time.Millisecond
	r, err := collect(context.Background(), c, "ci.yaml", time.Time{}, 2)
	if err != nil {
		t.Fatal(err)
	}
	got := r.markdown()
	for _, want := range []string{
		"4 workflow runs, 5 failed jobs",
		"| `TestE2E/Flaky` | 3 | 2 | 1 | 1 of 1 | `e2e-test (v1.37.0, ipv4)`: 2 | 2026-12-24 | [1](https://example.com/11), [2](https://example.com/21), [3](https://example.com/31) |",
		"| `conformance-test: make create-cluster` | 1 | 0 | 1 | not rerun |",
		"Left out: 1 tests or causes",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report does not contain %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "TestBrokenByThisPR") {
		t.Errorf("report contains a test that failed on one pull request only:\n%s", got)
	}
}

func TestReportUnreadLogs(t *testing.T) {
	r := &report{failures: []failure{{logRead: true}, {}}}
	if want := "The logs of 1 failed jobs could not be read"; !strings.Contains(r.markdown(), want) {
		t.Errorf("report does not contain %q", want)
	}
}

func TestGetRetries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		codes []int
		calls int32
		ok    bool
	}{
		{"server error", []int{502, 200}, 2, true},
		{"secondary rate limit", []int{429, 200}, 2, true},
		{"not found", []int{404}, 1, false},
		{"gives up", []int{500, 500, 500, 500}, maxAttempts, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.codes[calls.Add(1)-1])
			}))
			defer srv.Close()
			c := newClient(srv.URL, "o/r", "token")
			c.backoff = time.Millisecond
			_, err := c.get(context.Background(), "/x")
			if (err == nil) != tc.ok || calls.Load() != tc.calls {
				t.Errorf("got %d calls and error %v, want %d calls and success %s", calls.Load(), err, tc.calls, strconv.FormatBool(tc.ok))
			}
		})
	}
}

func TestRunArguments(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	for _, args := range [][]string{{"-days", "0"}, {"-workers", "0"}, nil} {
		if err := run(context.Background(), args, &bytes.Buffer{}, time.Now()); err == nil {
			t.Errorf("run(%q) did not fail", args)
		}
	}
}
