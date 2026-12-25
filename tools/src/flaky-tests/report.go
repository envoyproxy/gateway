// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxRows  = 30
	maxLinks = 3
)

var (
	// Logs of pull requests are untrusted, so only match the characters that test
	// and make target names need. None of them can break out of a code span.
	failedTestRE = regexp.MustCompile(`--- FAIL: (Test\w{0,100})((?:/[\w.,:=+#%-]{1,100})*)`)
	makeErrorRE  = regexp.MustCompile(`\*\*\* \[(?:[^\]\s]+:\d+: )?([\w./%-]{1,100})\] Error`)

	// suiteJobs run their test cases as subtests of one test.
	suiteJobs = map[string]bool{
		"benchmark-test":   true,
		"conformance-test": true,
		"e2e-test":         true,
		"resilience-test":  true,
	}
)

// failure is one failed job.
type failure struct {
	job    job
	push   bool
	source string // the pull request branch or the pushed branch
	rerun  bool   // the job ran again on the same commit
	passed bool   // and passed

	logRead bool
	tests   []string
	cause   string // when no test failed
}

func newFailure(r workflowRun, j job, all []job) failure {
	f := failure{
		job:  j,
		push: r.Event == "push",
		// Pull requests from forks don't always carry their number.
		source: r.Event + ":" + r.HeadRepository.FullName + ":" + r.HeadBranch,
	}
	for _, o := range all {
		if o.Name != j.Name || o.RunAttempt <= j.RunAttempt {
			continue
		}
		switch o.Conclusion {
		case "success":
			f.rerun, f.passed = true, true
		case "failure":
			f.rerun = true
		}
	}
	return f
}

// failedTests returns the top-level tests that failed. With subtests, it returns
// their direct subtests instead, and only the tests that failed outside of those.
func failedTests(log []byte, subtests bool) []string {
	names, parents := map[string]bool{}, map[string]bool{}
	matches := failedTestRE.FindAllSubmatch(log, -1)
	for _, m := range matches {
		name, sub := string(m[1]), string(m[2])
		if subtests && sub != "" {
			parents[name] = true
			name += "/" + strings.SplitN(sub, "/", 3)[1]
		}
		names[name] = true
	}
	for p := range parents {
		delete(names, p)
	}
	return slices.Sorted(maps.Keys(names))
}

// failureCause returns the first make target that failed.
func failureCause(log []byte) string {
	if m := makeErrorRE.FindSubmatch(log); m != nil {
		return "make " + string(m[1])
	}
	return "unknown"
}

type report struct {
	since, until time.Time
	runs         int
	failures     []failure
}

func (r *report) unread() int {
	n := 0
	for _, f := range r.failures {
		if !f.logRead {
			n++
		}
	}
	return n
}

// row sums up the failures of one test, or of one cause.
type row struct {
	name           string
	failures       []failure
	prs, pushes    int // distinct pull requests, and failed jobs on pushes
	reruns, passed int
}

func newRow(name string, failures []failure) row {
	w := row{name: name, failures: failures}
	prs := map[string]bool{}
	for _, f := range failures {
		if f.push {
			w.pushes++
		} else {
			prs[f.source] = true
		}
		if f.rerun {
			w.reruns++
		}
		if f.passed {
			w.passed++
		}
	}
	w.prs = len(prs)
	slices.SortStableFunc(w.failures, func(a, b failure) int { return b.job.StartedAt.Compare(a.job.StartedAt) })
	return w
}

// shared is false when only one pull request had the failure and no rerun
// passed: that change most likely broke the test.
func (w row) shared() bool {
	return w.prs > 1 || w.pushes > 0 || w.passed > 0
}

func (r *report) rows() (tests, causes []row) {
	byTest, byCause := map[string][]failure{}, map[string][]failure{}
	for _, f := range r.failures {
		if !f.logRead {
			continue
		}
		for _, t := range f.tests {
			byTest[t] = append(byTest[t], f)
		}
		if len(f.tests) == 0 {
			key := f.job.kind() + ": " + f.cause
			byCause[key] = append(byCause[key], f)
		}
	}
	return sortedRows(byTest), sortedRows(byCause)
}

func sortedRows(m map[string][]failure) []row {
	var rows []row
	for name, failures := range m {
		rows = append(rows, newRow(name, failures))
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(
			// One pull request can fail many jobs, so count pull requests first.
			cmp.Compare(b.prs+b.pushes, a.prs+a.pushes),
			cmp.Compare(len(b.failures), len(a.failures)),
			cmp.Compare(a.name, b.name),
		)
	})
	return rows
}

func (r *report) markdown() string {
	var b strings.Builder
	tests, causes := r.rows()

	fmt.Fprintf(&b, "Test failures in CI from %s to %s: %d workflow runs, %d failed jobs.\n\n",
		r.since.Format(time.DateOnly), r.until.Format(time.DateOnly), r.runs, len(r.failures))
	b.WriteString("## Failed tests\n\n")
	single := writeTable(&b, "Test", tests)
	b.WriteString("## Failed jobs without a failed test\n\n")
	single += writeTable(&b, "Job and cause", causes)

	b.WriteString("## How to read this\n\n")
	b.WriteString("- **Passed on rerun** counts the failed jobs that were run again on the same commit, and how many of those passed. " +
		"A test that passes on rerun is flaky. One that never does, across several pull requests, is more likely broken.\n")
	b.WriteString("- **Pushes** are failed jobs on `main` and the release branches, where no open pull request is to blame.\n")
	b.WriteString("- The e2e suite stops at its first failure, so tests that run later are undercounted.\n")
	fmt.Fprintf(&b, "- Left out: %d tests or causes that failed on only one pull request and never passed on rerun. That change probably caused them.\n", single)
	if n := r.unread(); n > 0 {
		fmt.Fprintf(&b, "- The logs of %d failed jobs could not be read and are not counted in the tables.\n", n)
	}
	return b.String()
}

// writeTable writes the shared rows and returns how many it left out as not shared.
func writeTable(b *strings.Builder, title string, rows []row) int {
	shared := slices.DeleteFunc(slices.Clone(rows), func(w row) bool { return !w.shared() })
	left := len(rows) - len(shared)
	if len(shared) == 0 {
		b.WriteString("None.\n\n")
		return left
	}
	fmt.Fprintf(b, "| %s | Failed jobs | Pull requests | Pushes | Passed on rerun | Most affected job | Last seen | Latest failures |\n", title)
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, w := range shared[:min(len(shared), maxRows)] {
		reruns := "not rerun"
		if w.reruns > 0 {
			reruns = fmt.Sprintf("%d of %d", w.passed, w.reruns)
		}
		var links []string
		for i, f := range w.failures[:min(len(w.failures), maxLinks)] {
			links = append(links, fmt.Sprintf("[%d](%s)", i+1, f.job.HTMLURL))
		}
		name, n := w.topJob()
		fmt.Fprintf(b, "| %s | %d | %d | %d | %s | %s: %d | %s | %s |\n",
			code(w.name), len(w.failures), w.prs, w.pushes, reruns, code(name), n,
			w.failures[0].job.StartedAt.Format(time.DateOnly), strings.Join(links, ", "))
	}
	if n := len(shared) - maxRows; n > 0 {
		fmt.Fprintf(b, "\n%d more not shown.\n", n)
	}
	b.WriteString("\n")
	return left
}

// topJob returns the job, with its matrix values, that failed most often.
func (w row) topJob() (string, int) {
	count := map[string]int{}
	for _, f := range w.failures {
		count[f.job.Name]++
	}
	names := slices.Sorted(maps.Keys(count))
	top := slices.MaxFunc(names, func(a, b string) int { return cmp.Compare(count[a], count[b]) })
	return top, count[top]
}

// code formats s as a code span in a table cell. A pull request can change the
// job names, so drop what could end the span or the cell.
func code(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == '`' || r == '|' {
			return -1
		}
		return r
	}, s)
	if len(s) > 150 {
		s = strings.ToValidUTF8(s[:150], "") + "..."
	}
	return "`" + s + "`"
}
