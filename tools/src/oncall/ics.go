// Copyright Envoy Gateway Authors
// SPDX-License-Identifier: Apache-2.0
// The full text of the Apache license is available in the LICENSE file at
// the root of the repo.

package main

import (
	"fmt"
	"strings"
	"time"
)

const (
	calendarName = "Envoy Gateway on-call"
	uidDomain    = "gateway.envoyproxy.io"
	icsDate      = "20060102"
	icsStamp     = "20060102T150405Z"
)

// icsCalendar is the rotation as an iCalendar feed (RFC 5545) to subscribe to.
// Each maintainer gets one all-day, week-long event that repeats once per
// cycle, so the feed never runs out; each override is an extra event on top.
func icsCalendar(r *Rotation, now time.Time) string {
	stamp := now.UTC().Format(icsStamp)
	var lines []string
	add := func(l ...string) { lines = append(lines, l...) }

	add("BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Envoy Gateway//oncall//EN",
		"CALSCALE:GREGORIAN",
		"METHOD:PUBLISH",
		"X-WR-CALNAME:"+calendarName,
		// Ask calendar apps to check for changes twice a day.
		"REFRESH-INTERVAL;VALUE=DURATION:PT12H",
		"X-PUBLISHED-TTL:PT12H")
	for i, m := range r.Rotation {
		first := r.start.Add(time.Duration(i) * week)
		add("BEGIN:VEVENT",
			"UID:oncall-"+strings.ToLower(m)+"@"+uidDomain,
			"DTSTAMP:"+stamp,
			"DTSTART;VALUE=DATE:"+first.Format(icsDate),
			"DTEND;VALUE=DATE:"+first.Add(week).Format(icsDate),
			fmt.Sprintf("RRULE:FREQ=WEEKLY;INTERVAL=%d", len(r.Rotation)),
			"SUMMARY:"+icsText(calendarName+": "+m),
			"TRANSP:TRANSPARENT",
			"END:VEVENT")
	}
	for _, o := range r.Overrides {
		summary := fmt.Sprintf("%s: %s (covering)", calendarName, o.OnCall)
		add("BEGIN:VEVENT",
			fmt.Sprintf("UID:oncall-override-%s-%s@%s", o.start.Format(icsDate), strings.ToLower(o.OnCall), uidDomain),
			"DTSTAMP:"+stamp,
			"DTSTART;VALUE=DATE:"+o.start.Format(icsDate),
			"DTEND;VALUE=DATE:"+o.end().Format(icsDate),
			"SUMMARY:"+icsText(summary),
			"TRANSP:TRANSPARENT")
		if o.Reason != "" {
			add("DESCRIPTION:" + icsText(o.Reason))
		}
		add("END:VEVENT")
	}
	add("END:VCALENDAR")

	var b strings.Builder
	for _, l := range lines {
		b.WriteString(icsFold(l))
	}
	return b.String()
}

// icsText escapes the characters iCalendar gives a meaning to in text.
func icsText(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`).Replace(s)
}

// icsFold ends a line with CRLF, breaking it every 75 bytes as iCalendar
// requires; a continuation starts with a space. It never splits a character.
func icsFold(line string) string {
	var b strings.Builder
	limit := 75
	for len(line) > limit {
		cut := limit
		for cut > 0 && line[cut]&0xC0 == 0x80 {
			cut-- // back up to the start of a UTF-8 character
		}
		b.WriteString(line[:cut] + "\r\n ")
		line = line[cut:]
		limit = 74 // the leading space counts
	}
	b.WriteString(line + "\r\n")
	return b.String()
}
