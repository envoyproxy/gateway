// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

// Command oncall reads tools/oncall/rotation.yaml to say who the maintainer
// on-call is, and checks the rotation against OWNERS.
//
//	oncall who [YYYY-MM-DD]   who is on-call on that day (default today, UTC)
//	oncall schedule [WEEKS]   the coming weeks (default 10), with overrides
//	oncall notify             the Slack message for this week's post, as JSON
//	oncall check              every maintainer in OWNERS is in the rotation or exempt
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
	slackPath := fs.String("slack", "", "Slack ID file (default: tools/oncall/slack.yaml in the repo)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: oncall [-rotation FILE] [-owners FILE] [-slack FILE] who|schedule|notify|check [ARG]")
	}
	if *rotationPath == "" || *ownersPath == "" || *slackPath == "" {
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
		if *slackPath == "" {
			*slackPath = filepath.Join(root, "tools", "oncall", "slack.yaml")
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
		// Before the rotation starts there is nobody to announce, so print nothing.
		if today.Before(r.start) {
			return nil
		}
		ids, err := loadSlackIDs(*slackPath)
		if err != nil {
			return err
		}
		msg, err := notifyMessage(r, ids, r.weekStart(today))
		if err != nil {
			return err
		}
		fmt.Fprintln(out, string(msg))
	case "check":
		owners, err := loadOwners(*ownersPath)
		if err != nil {
			return err
		}
		ids, err := loadSlackIDs(*slackPath)
		if err != nil {
			return err
		}
		problems := append(r.Check(owners), checkSlackIDs(ids, owners)...)
		if len(problems) > 0 {
			for _, p := range problems {
				fmt.Fprintln(out, p)
			}
			return fmt.Errorf("the on-call rotation does not match %s", *ownersPath)
		}
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
	return nil
}

// schedule prints each week with who the rotation puts on-call, then any
// overrides that fall in that week.
func schedule(r *Rotation, out io.Writer, from time.Time, weeks int) error {
	for i := range weeks {
		start := from.Add(time.Duration(i) * week)
		who, err := r.scheduled(start)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "%s  %s\n", start.Format(dateLayout), who)
		end := start.Add(week)
		for _, o := range r.Overrides {
			if o.start.Before(end) && o.end().After(start) {
				fmt.Fprintf(out, "            %s to %s: %s", o.StartDate, o.end().Add(-day).Format(dateLayout), o.OnCall)
				if o.Reason != "" {
					fmt.Fprintf(out, " (%s)", o.Reason)
				}
				fmt.Fprintln(out)
			}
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
