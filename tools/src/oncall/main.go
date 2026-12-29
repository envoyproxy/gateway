// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

// Command oncall reads tools/oncall/rotation.yaml to say who the maintainer
// on-call is, and checks the rotation against OWNERS.
//
//	oncall who [YYYY-MM-DD]   who is on-call on that day (default today, UTC)
//	oncall schedule [WEEKS]   the coming weeks (default 10), with overrides
//	oncall notify [YYYY-MM-DD] the Slack post for the week holding that day, as JSON
//	oncall ics                the rotation as an iCalendar feed to subscribe to
//	oncall check              the rotation is exactly the maintainers in OWNERS
//	oncall add LOGIN          add a maintainer, last, without moving anyone's next week
//	oncall remove LOGIN       remove a maintainer; those after them move up a week
//
// add and remove rewrite the rotation file and print the weeks that changed.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, time.Now().UTC()); err != nil {
		fmt.Fprintln(os.Stderr, "oncall:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer, now time.Time) error {
	fs := flag.NewFlagSet("oncall", flag.ContinueOnError)
	rotationPath := fs.String("rotation", "", "rotation file (default: tools/oncall/rotation.yaml in the repo)")
	ownersPath := fs.String("owners", "", "OWNERS file (default: OWNERS in the repo)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: oncall [-rotation FILE] [-owners FILE] who|schedule|notify|ics|check|add|remove [ARG...]")
	}
	if *rotationPath == "" || *ownersPath == "" {
		root, err := repoRoot()
		if err != nil {
			return err
		}
		if *rotationPath == "" {
			*rotationPath = filepath.Join(root, "tools", "oncall", "rotation.yaml")
		}
		if *ownersPath == "" {
			*ownersPath = filepath.Join(root, "OWNERS")
		}
	}
	r, err := loadRotation(*rotationPath)
	if err != nil {
		return err
	}
	today := now.Truncate(day)

	cmd, arg := fs.Arg(0), fs.Arg(1)
	switch cmd {
	case "who":
		t := today
		if arg != "" {
			if t, err = parseDate(arg); err != nil {
				return err
			}
		}
		who, err := r.Who(t)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, who)
	case "schedule":
		weeks := 10
		if arg != "" {
			if weeks, err = strconv.Atoi(arg); err != nil || weeks <= 0 {
				return fmt.Errorf("weeks must be a positive number, not %q", arg)
			}
		}
		from := r.start
		if today.After(from) {
			from = r.weekStart(today)
		}
		return schedule(r, out, from, weeks)
	case "notify":
		if arg != "" {
			if today, err = parseDate(arg); err != nil {
				return err
			}
		}
		// Before the rotation starts there is nobody to announce, so print nothing.
		if today.Before(r.start) {
			return nil
		}
		msg, err := notifyMessage(r, r.Slack, r.weekStart(today))
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(msg))
	case "ics":
		fmt.Fprint(out, icsCalendar(r, now))
	case "check":
		owners, err := loadOwners(*ownersPath)
		if err != nil {
			return err
		}
		problems := append(r.Check(owners), checkSlackIDs(r.Slack, owners)...)
		if len(problems) > 0 {
			for _, p := range problems {
				fmt.Fprintln(out, p)
			}
			return fmt.Errorf("the on-call rotation does not match %s", *ownersPath)
		}
	case "add", "remove":
		before := r.clone()
		switch {
		case arg == "":
			return fmt.Errorf("%s needs a GitHub login", cmd)
		case cmd == "add":
			err = r.Add(arg, today)
		default:
			err = r.Remove(arg, today)
		}
		if err != nil {
			return err
		}
		if err := r.write(*rotationPath); err != nil {
			return err
		}
		return printChanges(before, r, out, today)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	return nil
}

// schedule prints each week with who the rotation puts on-call, then any
// overrides that fall in that week.
func schedule(r *Rotation, out io.Writer, from time.Time, weeks int) error {
	spans := overrideSpans(r)
	for i := range weeks {
		start := from.Add(time.Duration(i) * week)
		who, err := r.scheduled(start)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s  %s\n", start.Format(dateLayout), who)
		end := start.Add(week)
		// The days each override is actually in effect, within this week.
		for _, s := range spans {
			if !s.from.Before(end) || !s.to.After(start) {
				continue
			}
			o := &r.Overrides[s.i]
			from, to := s.from, s.to
			if from.Before(start) {
				from = start
			}
			if to.After(end) {
				to = end
			}
			fmt.Fprintf(out, "            %s to %s: %s", from.Format(dateLayout), to.Add(-day).Format(dateLayout), o.OnCall)
			if o.Reason != "" {
				fmt.Fprintf(out, " (%s)", o.Reason)
			}
			fmt.Fprintln(out)
		}
	}
	return nil
}

// repoRoot walks up from the working directory to the directory holding OWNERS
// and tools/oncall, so the command works from the repo root or from tools/.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "tools", "oncall", "rotation.yaml")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("can't find the repo root; pass -rotation and -owners")
		}
		dir = parent
	}
}

// printChanges says whose days changed over the next cycle, so whoever
// edits the rotation knows who to tell.
func printChanges(before, after *Rotation, out io.Writer, today time.Time) error {
	from := after.start
	if today.After(from) {
		from = after.weekStart(today)
	}
	// Compare day by day over a full cycle, so changes to overrides that start
	// mid-week show up too. Consecutive days with the same change print as one line.
	type change struct {
		was, now string
		from, to time.Time
	}
	var changes []change
	days := max(len(before.Rotation), len(after.Rotation)) * 7
	for i := range days {
		d := from.Add(time.Duration(i) * day)
		was, err := before.Who(d)
		if err != nil {
			return err
		}
		now, err := after.Who(d)
		if err != nil {
			return err
		}
		if was == now {
			continue
		}
		if n := len(changes); n > 0 && changes[n-1].was == was && changes[n-1].now == now &&
			changes[n-1].to.Add(day).Equal(d) {
			changes[n-1].to = d
		} else {
			changes = append(changes, change{was, now, d, d})
		}
	}
	for _, c := range changes {
		fmt.Fprintf(out, "%s to %s  %s -> %s\n", c.from.Format(dateLayout), c.to.Format(dateLayout), c.was, c.now)
	}
	if len(changes) == 0 {
		fmt.Fprintln(out, "No week changed.")
	}
	return nil
}
