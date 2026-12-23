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
	seen := map[string]bool{}
	for login, id := range ids {
		// Logins match case-insensitively, so two spellings would make the mention ambiguous.
		if seen[strings.ToLower(login)] {
			problems = append(problems, fmt.Sprintf("slack id for %s is listed more than once", strings.ToLower(login)))
		}
		seen[strings.ToLower(login)] = true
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

// coverage is who is on-call over the week starting at weekStart, as runs of
// consecutive days, so overlapping overrides resolve as Who does, and the lead
// to name for the week.
type span struct {
	who      string
	from, to time.Time
}

func coverage(r *Rotation, weekStart time.Time) (lead string, runs []span, err error) {
	for d := weekStart; d.Before(weekStart.Add(week)); d = d.Add(day) {
		who, err := r.Who(d)
		if err != nil {
			return "", nil, err
		}
		if n := len(runs); n > 0 && runs[n-1].who == who {
			runs[n-1].to = d
		} else {
			runs = append(runs, span{who, d, d})
		}
	}
	if lead, err = r.scheduled(weekStart); err != nil {
		return "", nil, err
	}
	// Keep the scheduled person as lead if they still have a day; otherwise
	// lead with whoever has the most days (the earliest on a tie).
	days := map[string]int{}
	for _, s := range runs {
		days[s.who] += int(s.to.Sub(s.from)/day) + 1
	}
	if days[lead] == 0 {
		for _, s := range runs {
			if days[s.who] > days[lead] {
				lead = s.who
			}
		}
	}
	return lead, runs, nil
}

// notifyMessage is the Slack chat.postMessage payload, less the channel, announcing the week
// starting at weekStart: its lead, anyone covering part of it, and next week's lead.
func notifyMessage(r *Rotation, ids map[string]string, weekStart time.Time) ([]byte, error) {
	lead, runs, err := coverage(r, weekStart)
	if err != nil {
		return nil, err
	}
	next, _, err := coverage(r, weekStart.Add(week))
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, ":pager: Envoy Gateway maintainer on-call for the week of %s: %s\n",
		weekStart.Format(dateLayout), mention(lead, ids))
	for _, ru := range runs {
		if ru.who != lead {
			fmt.Fprintf(&b, "%s covers %s to %s\n", mention(ru.who, ids),
				ru.from.Format(dateLayout), ru.to.Format(dateLayout))
		}
	}
	fmt.Fprintf(&b, "Next week: %s\n\n", mention(next, ids))
	for _, l := range triageLinks {
		u := repoURL + l.path + "?" + l.param + "=" + url.QueryEscape(l.query)
		fmt.Fprintf(&b, "• <%s|%s>\n", u, l.name)
	}
	return json.Marshal(map[string]string{"text": strings.TrimSuffix(b.String(), "\n")})
}
