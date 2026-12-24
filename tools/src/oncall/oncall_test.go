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
	"unicode/utf8"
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
	r := &Rotation{StartDate: "2026-12-21", Rotation: []string{"a", "b", "c"}, Overrides: overrides}
	if err := r.parse(); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWho(t *testing.T) {
	r := testRotation(t, Override{StartDate: "2027-01-06", DurationDays: 6, OnCall: "x"})
	for _, tc := range []struct{ day, want string }{
		{"2026-12-21", "a"}, // the first day
		{"2026-12-27", "a"}, // Sunday, still a's week
		{"2026-12-28", "b"}, // Monday starts the next week
		{"2027-01-02", "b"}, // across the new year
		{"2027-01-05", "c"},
		{"2027-01-06", "x"}, // the override starts mid-week
		{"2027-01-10", "x"},
		{"2027-01-11", "x"}, // and runs into a's week
		{"2027-01-12", "a"}, // until it ends
		{"2027-01-18", "b"},
	} {
		got, err := r.Who(date(t, tc.day))
		if err != nil {
			t.Fatalf("%s: %v", tc.day, err)
		}
		if got != tc.want {
			t.Errorf("Who(%s) = %s, want %s", tc.day, got, tc.want)
		}
	}
	if _, err := r.Who(date(t, "2026-12-20")); err == nil {
		t.Error("Who before the start date did not fail")
	}
}

func TestLaterOverrideWins(t *testing.T) {
	r := testRotation(t,
		Override{StartDate: "2026-12-21", DurationDays: 7, OnCall: "x"},
		Override{StartDate: "2026-12-23", DurationDays: 1, OnCall: "y"},
	)
	for day, want := range map[string]string{"2026-12-22": "x", "2026-12-23": "y", "2026-12-24": "x"} {
		if got, _ := r.Who(date(t, day)); got != want {
			t.Errorf("Who(%s) = %s, want %s", day, got, want)
		}
	}
}

func TestWeekStart(t *testing.T) {
	r := testRotation(t)
	for day, want := range map[string]string{
		"2026-12-21": "2026-12-21",
		"2026-12-27": "2026-12-21",
		"2027-01-03": "2026-12-28",
		"2027-01-04": "2027-01-04",
	} {
		if got := r.weekStart(date(t, day)).Format(dateLayout); got != want {
			t.Errorf("weekStart(%s) = %s, want %s", day, got, want)
		}
	}
}

func TestParse(t *testing.T) {
	for name, r := range map[string]Rotation{
		"not a Monday": {StartDate: "2026-12-22", Rotation: []string{"a"}},
		"bad date":     {StartDate: "2026-13-01", Rotation: []string{"a"}},
		"empty":        {StartDate: "2026-12-21"},
		"twice":        {StartDate: "2026-12-21", Rotation: []string{"a", "A"}},
		"no days": {
			StartDate: "2026-12-21", Rotation: []string{"a"},
			Overrides: []Override{{StartDate: "2026-12-22", OnCall: "b"}},
		},
		"no oncall": {
			StartDate: "2026-12-21", Rotation: []string{"a"},
			Overrides: []Override{{StartDate: "2026-12-22", DurationDays: 1}},
		},
	} {
		if err := r.parse(); err == nil {
			t.Errorf("%s: parse did not fail", name)
		}
	}
}

func TestCheck(t *testing.T) {
	owners := &Owners{Maintainers: []string{"a", "B", "c"}}

	r := testRotation(t, Override{StartDate: "2026-12-22", DurationDays: 1, OnCall: "C"})
	if p := r.Check(owners); len(p) != 0 {
		t.Errorf("Check of a matching rotation = %v", p)
	}

	r = testRotation(t, Override{StartDate: "2026-12-22", DurationDays: 1, OnCall: "stranger"})
	r.Rotation = []string{"a", "b", "d"}
	want := []string{
		"d is in the rotation but is not a maintainer in OWNERS",
		"maintainer c is in OWNERS but not in the rotation",
		"override on 2026-12-22: stranger is not a maintainer in OWNERS",
	}
	if got := r.Check(owners); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Check = %q, want %q", got, want)
	}

	ids := map[string]string{"a": "U1", "c": "", "gone": "U2"}
	if got := checkSlackIDs(ids, owners); len(got) != 2 {
		t.Errorf("checkSlackIDs = %q, want the empty id and the unknown login", got)
	}
	ids = map[string]string{"a": "U1", "A": "U2"}
	if got := checkSlackIDs(ids, owners); len(got) != 1 || !strings.Contains(got[0], "more than once") {
		t.Errorf("checkSlackIDs = %q, want the duplicate login", got)
	}
}

func TestNotifyMessage(t *testing.T) {
	r := testRotation(t, Override{StartDate: "2026-12-24", DurationDays: 2, OnCall: "c"})
	msg, err := notifyMessage(r, map[string]string{"A": "U123"}, date(t, "2026-12-21"))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct{ Text string }
	if err := json.Unmarshal(msg, &payload); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	for _, want := range []string{
		"week of 2026-12-21: <@U123>",                               // Slack id, matched case-insensitively
		"<https://github.com/c|@c> covers 2026-12-24 to 2026-12-25", // no Slack id: GitHub link
		"Next week: <https://github.com/b|@b>",
		"q=is%3Aissue+is%3Aopen+%28no%3Alabel+OR+label%3Atriage%29+sort%3Acreated-desc",
	} {
		if !strings.Contains(payload.Text, want) {
			t.Errorf("message lacks %q:\n%s", want, payload.Text)
		}
	}

	// An override from the week before that ends mid-week is listed, not the headline;
	// one covering the whole week is the headline.
	for _, tc := range []struct {
		o    Override
		want string
	}{
		{Override{StartDate: "2026-12-19", DurationDays: 5, OnCall: "c"}, "week of 2026-12-21: <https://github.com/a|@a>\n<https://github.com/c|@c> covers 2026-12-21 to 2026-12-23\n"},
		{Override{StartDate: "2026-12-21", DurationDays: 7, OnCall: "c"}, "week of 2026-12-21: <https://github.com/c|@c>\nNext week"},
	} {
		msg, err := notifyMessage(testRotation(t, tc.o), nil, date(t, "2026-12-21"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(msg, &payload); err != nil || !strings.Contains(payload.Text, tc.want) {
			t.Errorf("for %+v, message lacks %q:\n%s", tc.o, tc.want, payload.Text)
		}
	}
}

func TestNotifyOverlappingOverrides(t *testing.T) {
	// b covers Tue-Thu, then c takes Thu-Fri: Thursday is c's, as Who says.
	r := testRotation(t,
		Override{StartDate: "2026-12-22", DurationDays: 3, OnCall: "b"},
		Override{StartDate: "2026-12-24", DurationDays: 2, OnCall: "c"})
	msg, err := notifyMessage(r, nil, date(t, "2026-12-21"))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct{ Text string }
	if err := json.Unmarshal(msg, &payload); err != nil {
		t.Fatal(err)
	}
	want := "@b> covers 2026-12-22 to 2026-12-23\n<https://github.com/c|@c> covers 2026-12-24 to 2026-12-25\n"
	if !strings.Contains(payload.Text, want) {
		t.Errorf("message lacks %q:\n%s", want, payload.Text)
	}

	// If overrides split a's whole week, a isn't the lead: y, with the most days, is.
	r = testRotation(t,
		Override{StartDate: "2026-12-21", DurationDays: 3, OnCall: "x"},
		Override{StartDate: "2026-12-24", DurationDays: 4, OnCall: "y"})
	if msg, err = notifyMessage(r, nil, date(t, "2026-12-21")); err != nil {
		t.Fatal(err)
	}
	want = "week of 2026-12-21: <https://github.com/y|@y>\n<https://github.com/x|@x> covers 2026-12-21 to 2026-12-23\nNext week"
	if err := json.Unmarshal(msg, &payload); err != nil || !strings.Contains(payload.Text, want) {
		t.Errorf("message lacks %q:\n%s", want, payload.Text)
	}

	// A one-day cover next Monday doesn't make c next week's on-call; b still is.
	r = testRotation(t, Override{StartDate: "2026-12-28", DurationDays: 1, OnCall: "c"})
	if msg, err = notifyMessage(r, nil, date(t, "2026-12-21")); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(msg, &payload); err != nil || !strings.Contains(payload.Text, "Next week: <https://github.com/b|@b>") {
		t.Errorf("next week is not b:\n%s", payload.Text)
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
	if err := os.WriteFile(rotation, []byte("start_date: 2026-12-21\nrotation: [a]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-rotation", rotation, "-owners", filepath.Join(dir, "OWNERS"), "notify"}
	var out bytes.Buffer
	if err := run(args, &out, date(t, "2026-12-20")); err != nil || out.Len() != 0 {
		t.Errorf("notify before the start = %q, %v; want nothing", out.String(), err)
	}
	if err := run(args, &out, date(t, "2026-12-23")); err != nil || !strings.Contains(out.String(), "@a") {
		t.Errorf("notify in the first week = %q, %v", out.String(), err)
	}
	// A date argument announces that week instead, as a manual test run does.
	out.Reset()
	if err := run([]string{"-rotation", rotation, "notify", "2026-12-23"}, &out, date(t, "2026-12-20")); err != nil || !strings.Contains(out.String(), "week of 2026-12-21") {
		t.Errorf("notify for a given date = %q, %v", out.String(), err)
	}
}

// weeks lists who is on-call for n weeks from the given Monday.
func weeks(t *testing.T, r *Rotation, from string, n int) []string {
	t.Helper()
	got := make([]string, 0, n)
	for i := range n {
		who, err := r.Who(date(t, from).Add(time.Duration(i) * week))
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, who)
	}
	return got
}

func TestAddKeepsComingWeeks(t *testing.T) {
	r := testRotation(t) // a, b, c from 2026-12-21
	// On Wednesday of c's week (the third), d joins.
	if err := r.Add("d", date(t, "2027-01-07")); err != nil {
		t.Fatal(err)
	}
	if r.StartDate != "2027-01-04" || strings.Join(r.Rotation, ",") != "c,a,b,d" {
		t.Errorf("after add: start %s, rotation %v", r.StartDate, r.Rotation)
	}
	// c this week, then a and b as before, then d, then around again.
	if got := strings.Join(weeks(t, r, "2027-01-04", 5), ","); got != "c,a,b,d,c" {
		t.Errorf("weeks after add = %s", got)
	}
	if err := r.Add("A", date(t, "2027-01-07")); err == nil {
		t.Error("adding someone already in the rotation did not fail")
	}
}

func TestRemoveMovesOnlyThoseAfter(t *testing.T) {
	r := testRotation(t)
	r.Rotation = []string{"a", "b", "c", "d"}
	// In a's week (the first), c leaves: a and b keep their weeks, d moves up.
	if err := r.Remove("c", date(t, "2026-12-22")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(weeks(t, r, "2026-12-21", 4), ","); got != "a,b,d,a" {
		t.Errorf("weeks after remove = %s", got)
	}
	// Their overrides go too, or the OWNERS check would flag them.
	r.Overrides = []Override{{StartDate: "2026-12-23", DurationDays: 1, OnCall: "B"}, {StartDate: "2026-12-24", DurationDays: 1, OnCall: "d"}}
	if err := r.Remove("b", date(t, "2026-12-22")); err != nil {
		t.Fatal(err)
	}
	if len(r.Overrides) != 1 || r.Overrides[0].OnCall != "d" {
		t.Errorf("overrides after remove = %+v", r.Overrides)
	}
	if err := r.Remove("x", date(t, "2026-12-22")); err == nil {
		t.Error("removing someone not in the rotation did not fail")
	}
	r.Rotation = []string{"a"}
	if err := r.Remove("a", date(t, "2026-12-22")); err == nil {
		t.Error("removing the last one did not fail")
	}
}

func TestChangeBeforeStartKeepsStartDate(t *testing.T) {
	r := testRotation(t)
	if err := r.Add("d", date(t, "2026-12-02")); err != nil {
		t.Fatal(err)
	}
	if r.StartDate != "2026-12-21" || strings.Join(r.Rotation, ",") != "a,b,c,d" {
		t.Errorf("add before the start: start %s, rotation %v", r.StartDate, r.Rotation)
	}
}

func TestRunRemoveReportsDroppedOverride(t *testing.T) {
	// b covers two days of a's week; removing b hands them back to a.
	dir := t.TempDir()
	path := filepath.Join(dir, "rotation.yaml")
	in := "start_date: 2026-12-21\nrotation: [a, b, c]\n" +
		"overrides:\n- start_date: 2026-12-23\n  duration_days: 2\n  oncall: b\n"
	if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"-rotation", path, "-owners", filepath.Join(dir, "OWNERS"), "remove", "b"}
	if err := run(args, &out, date(t, "2026-12-22")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "2026-12-23 to 2026-12-24  b -> a") {
		t.Errorf("changes = %q", out.String())
	}
}

func TestRunRemoveWritesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rotation.yaml")
	in := "# Header comment.\n\nstart_date: 2026-12-21\nrotation:\n- a\n- b\n- c\n" +
		"overrides:\n- start_date: 2027-01-06\n  duration_days: 2\n  oncall: x\n  reason: \"swap: a trip\"\n" +
		"slack:\n  a: U1\n  b: U2\n"
	if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"-rotation", path, "-owners", filepath.Join(dir, "OWNERS"), "remove", "b"}
	if err := run(args, &out, date(t, "2026-12-23")); err != nil {
		t.Fatal(err)
	}
	// b's week goes to c, and the cycle is a week shorter after that.
	if !strings.Contains(out.String(), "2026-12-28 to 2027-01-03  b -> c") {
		t.Errorf("changes = %q", out.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), "# Header comment.\n\nstart_date: 2026-12-21\nrotation:\n- a\n- c\n") {
		t.Errorf("written file:\n%s", got)
	}
	r, err := loadRotation(path)
	if err != nil {
		t.Fatalf("written file does not load: %v\n%s", err, got)
	}
	if len(r.Overrides) != 1 || r.Overrides[0].Reason != "swap: a trip" {
		t.Errorf("overrides after write = %+v", r.Overrides)
	}
	// b leaves the rotation and their Slack ID with it; a's stays.
	if len(r.Slack) != 1 || r.Slack["a"] != "U1" {
		t.Errorf("slack after write = %v", r.Slack)
	}
}

// TestRepoFileRoundTrip rewrites the real rotation.yaml unchanged, so the
// comments the writer adds stay in step with the file.
func TestRepoFileRoundTrip(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	orig, err := os.ReadFile(filepath.Join(root, "tools", "oncall", "rotation.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rotation.yaml")
	if err := os.WriteFile(path, orig, 0o600); err != nil { //nolint:gosec // test temp dir
		t.Fatal(err)
	}
	r, err := loadRotation(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.write(path); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, orig) {
		t.Errorf("rewriting rotation.yaml changed it:\n%s", got)
	}
}

func TestScheduleOverlappingOverrides(t *testing.T) {
	// x covers Tue-Thu, then y takes Thu-Fri: Thursday is listed under y only.
	r := testRotation(t,
		Override{StartDate: "2026-12-22", DurationDays: 3, OnCall: "x"},
		Override{StartDate: "2026-12-24", DurationDays: 2, OnCall: "y"})
	var out bytes.Buffer
	if err := schedule(r, &out, date(t, "2026-12-21"), 1); err != nil {
		t.Fatal(err)
	}
	want := "2026-12-21  a\n" +
		"            2026-12-22 to 2026-12-23: x\n" +
		"            2026-12-24 to 2026-12-25: y\n"
	if out.String() != want {
		t.Errorf("schedule =\n%s\nwant\n%s", out.String(), want)
	}
}

func TestICSOverlappingOverrides(t *testing.T) {
	// x covers Thu-Sat, then y takes Fri: x's event splits around y's day.
	r := testRotation(t,
		Override{StartDate: "2026-12-24", DurationDays: 3, OnCall: "x"},
		Override{StartDate: "2026-12-25", DurationDays: 1, OnCall: "y"})
	got := icsCalendar(r, date(t, "2026-12-02"))
	for _, want := range []string{
		"DTSTART;VALUE=DATE:20261224\r\nDTEND;VALUE=DATE:20261225\r\nSUMMARY:Envoy Gateway on-call: x",
		"DTSTART;VALUE=DATE:20261225\r\nDTEND;VALUE=DATE:20261226\r\nSUMMARY:Envoy Gateway on-call: y",
		"DTSTART;VALUE=DATE:20261226\r\nDTEND;VALUE=DATE:20261227\r\nSUMMARY:Envoy Gateway on-call: x",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("calendar lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "(covering)"); n != 3 {
		t.Errorf("got %d override events, want 3", n)
	}
}

func TestICSCalendar(t *testing.T) {
	r := testRotation(t, Override{StartDate: "2026-12-24", DurationDays: 2, OnCall: "x", Reason: "c is out; back Friday, maybe"})
	got := icsCalendar(r, date(t, "2026-12-02"))

	if !strings.HasSuffix(got, "END:VCALENDAR\r\n") {
		t.Errorf("calendar does not end with END:VCALENDAR and CRLF")
	}
	for _, l := range strings.SplitAfter(got, "\r\n") {
		if l != "" && !strings.HasSuffix(l, "\r\n") {
			t.Errorf("line not ended with CRLF: %q", l)
		}
		if len(strings.TrimSuffix(l, "\r\n")) > 75 {
			t.Errorf("line longer than 75 bytes: %q", l)
		}
	}
	unfolded := strings.ReplaceAll(got, "\r\n ", "")
	for _, want := range []string{
		// b's week is the second of the cycle, and it comes back every 3 weeks.
		"UID:oncall-b@gateway.envoyproxy.io\r\nDTSTAMP:20261202T000000Z\r\n" +
			"DTSTART;VALUE=DATE:20261228\r\nDTEND;VALUE=DATE:20270104\r\nRRULE:FREQ=WEEKLY;INTERVAL=3\r\n",
		"SUMMARY:Envoy Gateway on-call: b\r\n",
		// The override covers its own days, with its reason escaped.
		"DTSTART;VALUE=DATE:20261224\r\nDTEND;VALUE=DATE:20261226\r\n",
		"SUMMARY:Envoy Gateway on-call: x (covering)\r\n",
		`DESCRIPTION:c is out\; back Friday\, maybe` + "\r\n",
	} {
		if !strings.Contains(unfolded, want) {
			t.Errorf("calendar lacks %q:\n%s", want, got)
		}
	}
}

func TestICSFold(t *testing.T) {
	long := "SUMMARY:" + strings.Repeat("é", 60) // 2 bytes each
	folded := icsFold(long)
	if strings.ReplaceAll(folded, "\r\n ", "") != long+"\r\n" {
		t.Errorf("unfolding does not give the line back: %q", folded)
	}
	for _, part := range strings.Split(strings.TrimSuffix(folded, "\r\n"), "\r\n") {
		if len(part) > 75 || !utf8.ValidString(strings.TrimPrefix(part, " ")) {
			t.Errorf("bad folded part %q", part)
		}
	}
}
