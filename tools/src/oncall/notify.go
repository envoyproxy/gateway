// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

const repoURL = "https://github.com/envoyproxy/gateway"

// Searches the on-call starts from each week: issues nobody has triaged, PRs
// nobody has reviewed, and failed CI on main. New issues have no label or the
// triage label the issue templates add; newest first, since many old ones
// still carry it. The Actions page filters with
// "query" rather than "q".
var triageLinks = []struct{ name, path, param, query string }{
	{"Issues to triage", "/issues", "q", "is:issue is:open (no:label OR label:triage) sort:created-desc"},
	{"PRs waiting for a first review", "/pulls", "q", "is:pr is:open draft:false review:none -label:hold"},
	{"Failed CI on main", "/actions/workflows/build_and_test.yaml", "query", "branch:main is:failure"},
}

// checkSlackIDs fails for a login that is not a maintainer in OWNERS.
func checkSlackIDs(ids map[string]string, owners *Owners) []string {
	known := map[string]bool{}
	for _, s := range owners.Maintainers {
		known[strings.ToLower(s)] = true
	}
	var problems []string
	for login, id := range ids {
		if !known[strings.ToLower(login)] {
			problems = append(problems, fmt.Sprintf("slack id for %s, who is not a maintainer in OWNERS", login))
		}
		if id == "" {
			problems = append(problems, fmt.Sprintf("slack id for %s is empty", login))
		}
	}
	sort.Strings(problems)
	return problems
}

func mention(login string, ids map[string]string) string {
	for k, id := range ids {
		if strings.EqualFold(k, login) {
			return fmt.Sprintf("<@%s>", id)
		}
	}
	return fmt.Sprintf("<https://github.com/%s|@%s>", login, login)
}

// notifyMessage is the Slack chat.postMessage payload, less the channel, announcing the week
// starting at weekStart.
func notifyMessage(r *Rotation, ids map[string]string, weekStart time.Time) ([]byte, error) {
	end := weekStart.Add(week)
	// The headline names whoever has the whole week: the scheduled person, or
	// an override that covers all of it. Shorter overrides are listed below.
	who, err := r.scheduled(weekStart)
	if err != nil {
		return nil, err
	}
	var partial []Override
	for _, o := range r.Overrides {
		switch {
		case !o.start.After(weekStart) && !o.end().Before(end):
			who, partial = o.OnCall, partial[:0]
		case o.start.Before(end) && o.end().After(weekStart):
			partial = append(partial, o)
		}
	}
	next, err := r.Who(weekStart.Add(week))
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, ":pager: Envoy Gateway maintainer on-call for the week of %s: %s\n",
		weekStart.Format(dateLayout), mention(who, ids))
	for _, o := range partial {
		from, to := maxTime(o.start, weekStart), minTime(o.end(), end).Add(-day)
		fmt.Fprintf(&b, "%s covers %s to %s\n", mention(o.OnCall, ids),
			from.Format(dateLayout), to.Format(dateLayout))
	}
	fmt.Fprintf(&b, "Next week: %s\n\n", mention(next, ids))
	for _, l := range triageLinks {
		u := repoURL + l.path + "?" + l.param + "=" + url.QueryEscape(l.query)
		fmt.Fprintf(&b, "• <%s|%s>\n", u, l.name)
	}
	return json.Marshal(map[string]string{"text": strings.TrimSuffix(b.String(), "\n")})
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
