// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

const (
	dateLayout = "2006-01-02"
	day        = 24 * time.Hour
	week       = 7 * day
)

// Rotation is tools/oncall/rotation.yaml. It uses the same fields as Envoy's
// tools/oncall/rotation.yaml so the two read alike, plus Slack: member IDs by
// GitHub login, so the weekly post can mention people.
type Rotation struct {
	StartDate string            `json:"start_date"`
	Rotation  []string          `json:"rotation"`
	Overrides []Override        `json:"overrides,omitempty"`
	Slack     map[string]string `json:"slack,omitempty"`

	start time.Time
}

// Override hands DurationDays days, from StartDate, to someone else.
type Override struct {
	StartDate    string `json:"start_date"`
	DurationDays int    `json:"duration_days"`
	OnCall       string `json:"oncall"`
	Reason       string `json:"reason,omitempty"`

	start time.Time
}

func (o *Override) end() time.Time { return o.start.Add(time.Duration(o.DurationDays) * day) }

// Owners is the part of the repo's OWNERS file that the rotation is checked against.
type Owners struct {
	Maintainers []string `json:"maintainers"`
	Reviewers   []string `json:"reviewers"`
}

func parseDate(s string) (time.Time, error) {
	return time.ParseInLocation(dateLayout, s, time.UTC)
}

func loadRotation(path string) (*Rotation, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r := &Rotation{}
	if err := yaml.UnmarshalStrict(data, r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := r.parse(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

func loadOwners(path string) (*Owners, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	o := &Owners{}
	// OWNERS has other lists (admins, emeritus-*), so this is not strict.
	if err := yaml.Unmarshal(data, o); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return o, nil
}

// parse checks what can be checked without OWNERS, and parses the dates.
func (r *Rotation) parse() error {
	var err error
	if r.start, err = parseDate(r.StartDate); err != nil {
		return fmt.Errorf("start_date: %w", err)
	}
	if r.start.Weekday() != time.Sunday {
		return fmt.Errorf("start_date %s is a %s, not a Sunday", r.StartDate, r.start.Weekday())
	}
	if len(r.Rotation) == 0 {
		return fmt.Errorf("rotation is empty")
	}
	seen := map[string]bool{}
	for _, m := range r.Rotation {
		if seen[strings.ToLower(m)] {
			return fmt.Errorf("%s is in the rotation twice", m)
		}
		seen[strings.ToLower(m)] = true
	}
	for i := range r.Overrides {
		o := &r.Overrides[i]
		if o.start, err = parseDate(o.StartDate); err != nil {
			return fmt.Errorf("override %d: start_date: %w", i, err)
		}
		if o.DurationDays <= 0 {
			return fmt.Errorf("override %d: duration_days must be positive", i)
		}
		if o.OnCall == "" {
			return fmt.Errorf("override %d: oncall is empty", i)
		}
	}
	return nil
}

// weekStart is the Sunday that starts the rotation week holding t.
func (r *Rotation) weekStart(t time.Time) time.Time {
	weeks := int(t.Sub(r.start) / week)
	if t.Before(r.start) && t.Sub(r.start)%week != 0 {
		weeks-- // round toward the earlier week, not toward zero
	}
	return r.start.Add(time.Duration(weeks) * week)
}

// scheduled is who the rotation alone puts on-call at t, ignoring overrides.
func (r *Rotation) scheduled(t time.Time) (string, error) {
	if t.Before(r.start) {
		return "", fmt.Errorf("%s is before the rotation starts on %s", t.Format(dateLayout), r.StartDate)
	}
	return r.Rotation[int(t.Sub(r.start)/week)%len(r.Rotation)], nil
}

// Who is on-call at t, with overrides applied. A later override wins over an earlier one.
func (r *Rotation) Who(t time.Time) (string, error) {
	for i := len(r.Overrides) - 1; i >= 0; i-- {
		o := &r.Overrides[i]
		if !t.Before(o.start) && t.Before(o.end()) {
			return o.OnCall, nil
		}
	}
	return r.scheduled(t)
}

// Check fails if the rotation is not exactly the maintainers in OWNERS, or an
// override names someone who is not a maintainer or reviewer.
func (r *Rotation) Check(owners *Owners) []string {
	var problems []string
	lower := func(list []string) map[string]string {
		m := map[string]string{}
		for _, s := range list {
			m[strings.ToLower(s)] = s
		}
		return m
	}
	inRotation := lower(r.Rotation)
	maintainers := lower(owners.Maintainers)
	for k, name := range maintainers {
		if _, ok := inRotation[k]; !ok {
			problems = append(problems, fmt.Sprintf("maintainer %s is in OWNERS but not in the rotation", name))
		}
	}
	for k, name := range inRotation {
		if _, ok := maintainers[k]; !ok {
			problems = append(problems, fmt.Sprintf("%s is in the rotation but is not a maintainer in OWNERS", name))
		}
	}
	reviewers := lower(owners.Reviewers)
	for _, o := range r.Overrides {
		k := strings.ToLower(o.OnCall)
		if _, ok := maintainers[k]; ok {
			continue
		}
		if _, ok := reviewers[k]; ok {
			continue
		}
		problems = append(problems, fmt.Sprintf("override on %s: %s is not a maintainer or reviewer in OWNERS", o.StartDate, o.OnCall))
	}
	sort.Strings(problems)
	return problems
}

// reanchor rotates the list so that the week holding today begins it, and
// moves start_date to that week. Every coming week stays as it was, so the
// list can then be changed at its end without moving anyone's next week.
func (r *Rotation) reanchor(today time.Time) {
	if !today.After(r.start) {
		return
	}
	w := r.weekStart(today)
	i := int(w.Sub(r.start)/week) % len(r.Rotation)
	r.Rotation = append(append([]string{}, r.Rotation[i:]...), r.Rotation[:i]...)
	r.start = w
	r.StartDate = w.Format(dateLayout)
}

func (r *Rotation) index(login string) int {
	for i, m := range r.Rotation {
		if strings.EqualFold(m, login) {
			return i
		}
	}
	return -1
}

// Add puts login last: their first week is after everyone else's next one.
func (r *Rotation) Add(login string, today time.Time) error {
	if r.index(login) >= 0 {
		return fmt.Errorf("%s is already in the rotation", login)
	}
	r.reanchor(today)
	r.Rotation = append(r.Rotation, login)
	return nil
}

// Remove takes login out. Weeks before their next one stay as they were, and
// everyone after them moves up a week.
func (r *Rotation) Remove(login string, today time.Time) error {
	if r.index(login) < 0 {
		return fmt.Errorf("%s is not in the rotation", login)
	}
	if len(r.Rotation) == 1 {
		return fmt.Errorf("%s is the only one in the rotation", login)
	}
	r.reanchor(today)
	i := r.index(login)
	r.Rotation = append(r.Rotation[:i], r.Rotation[i+1:]...)
	r.dropSlackID(login)
	return nil
}

// Replace gives old's weeks to replacement, so nobody else's week moves.
func (r *Rotation) Replace(old, replacement string) error {
	i := r.index(old)
	if i < 0 {
		return fmt.Errorf("%s is not in the rotation", old)
	}
	if r.index(replacement) >= 0 {
		return fmt.Errorf("%s is already in the rotation", replacement)
	}
	r.Rotation[i] = replacement
	r.dropSlackID(old)
	return nil
}

// dropSlackID forgets the Slack ID of someone leaving the rotation, who may be
// leaving OWNERS too, which the check would then flag.
func (r *Rotation) dropSlackID(login string) {
	for k := range r.Slack {
		if strings.EqualFold(k, login) {
			delete(r.Slack, k)
		}
	}
}

func (r *Rotation) clone() *Rotation {
	c := *r
	c.Rotation = append([]string{}, r.Rotation...)
	c.Overrides = append([]Override{}, r.Overrides...)
	c.Slack = maps.Clone(r.Slack)
	return &c
}

// overridesExample is written above `overrides` every time the file is
// rewritten, since only the comments at the top of the file are kept.
const overridesExample = `# To swap days, add an override. It needn't start on a Sunday or last a week, and
# ` + "`oncall`" + ` may be any maintainer or reviewer in OWNERS. Where two overlap, the later one wins.
# For example, zirain covering three days of guydc's week:
#
# overrides:
# - start_date: 2027-01-12
#   duration_days: 3
#   oncall: zirain
#   reason: guydc is traveling
`

// write saves the rotation to path, keeping the comments at the top of the file.
func (r *Rotation) write(path string) error {
	old, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, line := range strings.SplitAfter(string(old), "\n") {
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
			break
		}
		b.WriteString(line)
	}
	fmt.Fprintf(&b, "start_date: %s\nrotation:\n", r.StartDate)
	for _, m := range r.Rotation {
		fmt.Fprintf(&b, "- %s\n", m)
	}
	b.WriteString(overridesExample)
	if len(r.Overrides) == 0 {
		b.WriteString("overrides: []\n")
	} else {
		b.WriteString("overrides:\n")
		for _, o := range r.Overrides {
			fmt.Fprintf(&b, "- start_date: %s\n  duration_days: %d\n  oncall: %s\n", o.StartDate, o.DurationDays, o.OnCall)
			if o.Reason != "" {
				// A JSON string is a valid YAML string, whatever the reason holds.
				reason, _ := json.Marshal(o.Reason)
				fmt.Fprintf(&b, "  reason: %s\n", reason)
			}
		}
	}
	if len(r.Slack) == 0 {
		b.WriteString("slack: {}\n")
	} else {
		b.WriteString("slack:\n")
		for _, login := range slices.Sorted(maps.Keys(r.Slack)) {
			fmt.Fprintf(&b, "  %s: %s\n", login, r.Slack[login])
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}
