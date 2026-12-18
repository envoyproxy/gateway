// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func date(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := parseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func testRotation(t *testing.T, overrides ...Override) *Rotation {
	t.Helper()
	r := &Rotation{StartDate: "2026-12-20", Rotation: []string{"a", "b", "c"}, Overrides: overrides}
	if err := r.parse(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWho(t *testing.T) {
	r := testRotation(t, Override{StartDate: "2027-01-05", DurationDays: 6, OnCall: "x"})
	for _, tc := range []struct{ day, want string }{
		{"2026-12-20", "a"}, // the first day
		{"2026-12-26", "a"}, // Saturday, still a's week
		{"2026-12-27", "b"}, // Sunday starts the next week
		{"2027-01-01", "b"}, // across the new year
		{"2027-01-04", "c"},
		{"2027-01-05", "x"}, // the override starts mid-week
		{"2027-01-09", "x"},
		{"2027-01-10", "x"}, // and runs into a's week
		{"2027-01-11", "a"}, // until it ends
		{"2027-01-17", "b"},
	} {
		got, err := r.Who(date(t, tc.day))
		if err != nil {
			t.Fatalf("%s: %v", tc.day, err)
		}
		if got != tc.want {
			t.Errorf("Who(%s) = %s, want %s", tc.day, got, tc.want)
		}
	}
	if _, err := r.Who(date(t, "2026-12-19")); err == nil {
		t.Error("Who before the start date did not fail")
	}
}

func TestLaterOverrideWins(t *testing.T) {
	r := testRotation(t,
		Override{StartDate: "2026-12-20", DurationDays: 7, OnCall: "x"},
		Override{StartDate: "2026-12-22", DurationDays: 1, OnCall: "y"},
	)
	for day, want := range map[string]string{"2026-12-21": "x", "2026-12-22": "y", "2026-12-23": "x"} {
		if got, _ := r.Who(date(t, day)); got != want {
			t.Errorf("Who(%s) = %s, want %s", day, got, want)
		}
	}
}

func TestWeekStart(t *testing.T) {
	r := testRotation(t)
	for day, want := range map[string]string{
		"2026-12-20": "2026-12-20",
		"2026-12-26": "2026-12-20",
		"2027-01-02": "2026-12-27",
		"2027-01-03": "2027-01-03",
	} {
		if got := r.weekStart(date(t, day)).Format(dateLayout); got != want {
			t.Errorf("weekStart(%s) = %s, want %s", day, got, want)
		}
	}
}

func TestParse(t *testing.T) {
	for name, r := range map[string]Rotation{
		"not a Sunday":  {StartDate: "2026-12-21", Rotation: []string{"a"}},
		"bad date":      {StartDate: "2026-13-01", Rotation: []string{"a"}},
		"empty":         {StartDate: "2026-12-20"},
		"twice":         {StartDate: "2026-12-20", Rotation: []string{"a", "A"}},
		"on and exempt": {StartDate: "2026-12-20", Rotation: []string{"a"}, Exempt: []string{"A"}},
		"no days": {
			StartDate: "2026-12-20", Rotation: []string{"a"},
			Overrides: []Override{{StartDate: "2026-12-21", OnCall: "b"}},
		},
		"no oncall": {
			StartDate: "2026-12-20", Rotation: []string{"a"},
			Overrides: []Override{{StartDate: "2026-12-21", DurationDays: 1}},
		},
	} {
		if err := r.parse(); err == nil {
			t.Errorf("%s: parse did not fail", name)
		}
	}
}

func TestCheck(t *testing.T) {
	owners := &Owners{Maintainers: []string{"a", "B", "c"}, Reviewers: []string{"r"}}

	r := testRotation(t, Override{StartDate: "2026-12-21", DurationDays: 1, OnCall: "r"})
	if p := r.Check(owners); len(p) != 0 {
		t.Errorf("Check of a matching rotation = %v", p)
	}

	r = testRotation(t)
	r.Rotation, r.Exempt = []string{"a", "b"}, []string{"C"}
	if p := r.Check(owners); len(p) != 0 {
		t.Errorf("Check with an exempt maintainer = %v", p)
	}

	r = testRotation(t, Override{StartDate: "2026-12-21", DurationDays: 1, OnCall: "stranger"})
	r.Rotation, r.Exempt = []string{"a", "b", "d"}, []string{"e"}
	want := []string{
		"d is in the rotation but is not a maintainer in OWNERS",
		"e is exempt but is not a maintainer in OWNERS",
		"maintainer c is in OWNERS but neither in the rotation nor exempt",
		"override on 2026-12-21: stranger is not a maintainer or reviewer in OWNERS",
	}
	if got := r.Check(owners); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Check = %q, want %q", got, want)
	}

	ids := map[string]string{"a": "U1", "r": "", "gone": "U2"}
	if got := checkSlackIDs(ids, owners); len(got) != 2 {
		t.Errorf("checkSlackIDs = %q, want the empty id and the unknown login", got)
	}
}

func TestNotifyMessage(t *testing.T) {
	r := testRotation(t, Override{StartDate: "2026-12-23", DurationDays: 2, OnCall: "c"})
	msg, err := notifyMessage(r, map[string]string{"A": "U123"}, date(t, "2026-12-20"))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct{ Text string }
	if err := json.Unmarshal(msg, &payload); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	for _, want := range []string{
		"week of 2026-12-20: <@U123>",                               // Slack id, matched case-insensitively
		"<https://github.com/c|@c> covers 2026-12-23 to 2026-12-24", // no Slack id: GitHub link
		"Next week: <https://github.com/b|@b>",
		"q=is%3Aissue+is%3Aopen+no%3Alabel",
	} {
		if !strings.Contains(payload.Text, want) {
			t.Errorf("message lacks %q:\n%s", want, payload.Text)
		}
	}
}

// TestRepoFiles checks the real rotation against the real OWNERS, as make lint does.
func TestRepoFiles(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"check"}, &out, time.Now()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func TestRunNotifyBeforeStart(t *testing.T) {
	dir := t.TempDir()
	rotation := filepath.Join(dir, "rotation.yaml")
	if err := os.WriteFile(rotation, []byte("start_date: 2026-12-20\nrotation: [a]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-rotation", rotation, "-owners", filepath.Join(dir, "OWNERS"), "-slack", filepath.Join(dir, "slack.yaml"), "notify"}
	var out bytes.Buffer
	if err := run(args, &out, date(t, "2026-12-19")); err != nil || out.Len() != 0 {
		t.Errorf("notify before the start = %q, %v; want nothing", out.String(), err)
	}
	if err := run(args, &out, date(t, "2026-12-22")); err != nil || !strings.Contains(out.String(), "@a") {
		t.Errorf("notify in the first week = %q, %v", out.String(), err)
	}
}
