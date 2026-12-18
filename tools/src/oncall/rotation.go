// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"fmt"
	"os"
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
// tools/oncall/rotation.yaml so the two read alike, plus Exempt: maintainers
// who are deliberately left out of the rotation.
type Rotation struct {
	StartDate string     `json:"start_date"`
	Rotation  []string   `json:"rotation"`
	Exempt    []string   `json:"exempt,omitempty"`
	Overrides []Override `json:"overrides,omitempty"`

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
	for _, m := range r.Exempt {
		if seen[strings.ToLower(m)] {
			return fmt.Errorf("%s is both in the rotation and exempt, or exempt twice", m)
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

// Check fails unless every maintainer in OWNERS is either in the rotation or
// exempt, and both lists hold only maintainers. It also fails if an override
// names someone who is not a maintainer or reviewer.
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
	exempt := lower(r.Exempt)
	maintainers := lower(owners.Maintainers)
	for k, name := range maintainers {
		_, on := inRotation[k]
		_, off := exempt[k]
		if !on && !off {
			problems = append(problems, fmt.Sprintf("maintainer %s is in OWNERS but neither in the rotation nor exempt", name))
		}
	}
	for k, name := range inRotation {
		if _, ok := maintainers[k]; !ok {
			problems = append(problems, fmt.Sprintf("%s is in the rotation but is not a maintainer in OWNERS", name))
		}
	}
	for k, name := range exempt {
		if _, ok := maintainers[k]; !ok {
			problems = append(problems, fmt.Sprintf("%s is exempt but is not a maintainer in OWNERS", name))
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
