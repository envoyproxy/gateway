// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

const repoURL = "https://github.com/envoyproxy/gateway"

// Searches the on-call starts from each week: issues nobody has triaged, PRs
// nobody has reviewed, and failed CI on main. The Actions page filters with
// "query" rather than "q".
var triageLinks = []struct{ name, path, param, query string }{
	{"Issues to triage", "/issues", "q", "is:issue is:open no:label"},
	{"Issues labeled triage", "/issues", "q", "is:issue is:open label:triage"},
	{"PRs waiting for a first review", "/pulls", "q", "is:pr is:open draft:false review:none -label:hold"},
	{"Failed CI on main", "/actions/workflows/build_and_test.yaml", "query", "branch:main is:failure"},
}

// loadSlackIDs reads tools/oncall/slack.yaml. A missing file means no IDs.
func loadSlackIDs(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	if err := yaml.UnmarshalStrict(data, &ids); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return ids, nil
}

// checkSlackIDs fails for a login that is not a maintainer or reviewer in OWNERS.
func checkSlackIDs(ids map[string]string, owners *Owners) []string {
	known := map[string]bool{}
	for _, s := range append(append([]string{}, owners.Maintainers...), owners.Reviewers...) {
		known[strings.ToLower(s)] = true
	}
	var problems []string
	for login, id := range ids {
		if !known[strings.ToLower(login)] {
			problems = append(problems, fmt.Sprintf("slack id for %s, who is not a maintainer or reviewer in OWNERS", login))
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
	who, err := r.Who(weekStart)
	if err != nil {
		return nil, err
	}
	next, err := r.Who(weekStart.Add(week))
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, ":rotating_light: Envoy Gateway maintainer on-call for the week of %s: %s\n",
		weekStart.Format(dateLayout), mention(who, ids))
	// Overrides inside the week, so a partial swap is visible up front.
	end := weekStart.Add(week)
	for _, o := range r.Overrides {
		if o.start.After(weekStart) && o.start.Before(end) {
			fmt.Fprintf(&b, "%s covers %s to %s\n", mention(o.OnCall, ids),
				o.StartDate, o.end().Add(-day).Format(dateLayout))
		}
	}
	fmt.Fprintf(&b, "Next week: %s\n\n", mention(next, ids))
	for _, l := range triageLinks {
		u := repoURL + l.path + "?" + l.param + "=" + url.QueryEscape(l.query)
		fmt.Fprintf(&b, "• <%s|%s>\n", u, l.name)
	}
	fmt.Fprintf(&b, "\nSwap days with an override in <%s/blob/main/tools/oncall/rotation.yaml|rotation.yaml>.", repoURL)
	return json.Marshal(map[string]string{"text": b.String()})
}
