package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func sectionsFor(t *testing.T) *SectionData {
	t.Helper()
	cats, err := loadCatalogs(files)
	if err != nil {
		t.Fatal(err)
	}
	d, err := loadSections(files, cats)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// minutesUsed marks every weekly minute a schedule uses; a minute used twice is a conflict.
func conflicts(items []TimetableItem) (out []string) {
	type use struct {
		name     string
		from, to int
	}
	used := map[string][]use{}
	for _, it := range items {
		for _, p := range it.Parts {
			for _, m := range p.Meets {
				for _, d := range m.Days {
					u := use{p.Name, m.From, m.To}
					if u.to == 0 {
						u.to = 99999999
					}
					for x := m.Start; x < m.End; x++ {
						k := fmt.Sprint(d, x)
						for _, o := range used[k] {
							if o.name != u.name && o.from <= u.to && u.from <= o.to {
								out = append(out, o.name+" and "+u.name+" on "+d)
							}
						}
						used[k] = append(used[k], u)
					}
				}
			}
		}
	}
	return
}

func checkTimetables(t *testing.T, c *Catalog, p *Program, req *Request, out *Timetables) {
	t.Helper()
	locked := map[string]string{}
	lockedUnits := 0
	for _, l := range out.Locks {
		locked[l.ID] = l.Key
	}
	_, r := runAudit(c, p, req)
	for n, o := range out.Options {
		if x := conflicts(o.Items); len(x) > 0 {
			t.Fatalf("option %d overlaps: %s", n, x[0])
		}
		seen := map[string]bool{}
		units := 0
		lockedUnits = 0
		for _, it := range o.Items {
			units += it.Units
			if seen[it.ID] {
				t.Errorf("option %d has %s twice", n, it.ID)
			}
			seen[it.ID] = true
			if key, ok := locked[it.ID]; ok {
				lockedUnits += it.Units
				if key != "" && key != it.Key {
					t.Errorf("%s is locked to %s but got %s", it.ID, key, it.Key)
				}
				continue
			}
			if r.counts(it.ID, p.MinGrade, true) {
				t.Errorf("%s was already taken", it.ID)
			}
			for _, cl := range c.Courses[it.ID].Prereqs {
				if !r.met(cl, true) {
					t.Errorf("%s needs %s", it.ID, c.clauseText(cl))
				}
			}
			for _, part := range it.Parts {
				mark := req.Timetable.Marks[part.Class]
				if req.Timetable.SkipFull && mark == "full" || req.Timetable.SkipWaitlist && mark == "waitlist" {
					t.Errorf("%s section %s is marked %s", it.ID, part.N, mark)
				}
				for _, m := range part.Meets {
					if e := req.Timetable.Earliest; e > 0 && m.Start < e {
						t.Errorf("%s starts too early", it.ID)
					}
					if l := req.Timetable.Latest; l > 0 && m.End > l {
						t.Errorf("%s ends too late", it.ID)
					}
					for _, d := range req.Timetable.DaysOff {
						if contains(m.Days, d) {
							t.Errorf("%s meets on a day off", it.ID)
						}
					}
				}
			}
		}
		if units != o.Units || units > max(req.MaxUnits, lockedUnits) {
			t.Errorf("option %d: says %d units, adds up to %d, limit %d", n, o.Units, units, req.MaxUnits)
		}
		for id := range locked {
			if !seen[id] {
				t.Errorf("option %d is missing locked %s", n, id)
			}
		}
	}
}

func TestTimetableSweep(t *testing.T) {
	d := sectionsFor(t)
	// Mark a third of all sections full and a third waitlisted.
	marks := map[string]string{}
	for _, course := range d.Courses {
		for i, s := range course.Sections {
			if i%3 > 0 {
				marks[s.Class] = []string{"", "full", "waitlist"}[i%3]
			}
		}
	}
	settings := []TimetableOptions{{}, {Marks: marks, SkipFull: true, SkipWaitlist: true}, {Marks: marks, SkipFull: true, Earliest: 600, DaysOff: []string{"Fr"}}, {Latest: 900, DaysOff: []string{"Tu", "Th"}}}
	var slowest time.Duration
	options, count := 0, 0
	for _, year := range []string{"2026-2027", "2024-2025", "2020-2021"} {
		c, p := setupYear(t, year)
		for _, limit := range []int{3, 9, 15, 18} {
			for n := 0; n <= len(allMajor); n += 4 {
				for i, s := range settings {
					req := &Request{CalcReady: n%8 == 0, MaxUnits: limit, Taken: done(allMajor[:n]...), Timetable: s}
					begin := time.Now()
					out, err := buildTimetables(c, p, req, d)
					slowest = max(slowest, time.Since(begin))
					if err != nil {
						t.Fatalf("%s limit %d, %d taken, setting %d: %v", year, limit, n, i, err)
					}
					checkTimetables(t, c, p, req, out)
					if t.Failed() {
						t.Fatalf("above: %s limit %d, %d taken, setting %d", year, limit, n, i)
					}
					options += len(out.Options)
					// Using a schedule must lead to a valid plan for the terms after it.
					if len(out.Options) > 0 && limit >= 9 {
						checkPicked(t, c, p, req, out.Term, out.Options[0])
						if t.Failed() {
							t.Fatalf("picked, above: %s limit %d, %d taken, setting %d", year, limit, n, i)
						}
					}
					count++
				}
			}
		}
	}
	t.Logf("%d requests, %d schedules, slowest %v", count, options, slowest)
}

// Locking every section of several courses in turn must keep exactly that section.
func TestTimetableLocks(t *testing.T) {
	d := sectionsFor(t)
	c, p := setup(t)
	taken := done(allMajor[:14]...)
	for _, id := range []string{"COMP 310", "COMP 322/L", "MATH 340"} {
		all := d.options(id)
		if len(all) == 0 {
			t.Fatalf("no sections of %s", id)
		}
		for _, choice := range all {
			req := &Request{MaxUnits: 15, Taken: taken, Timetable: TimetableOptions{Locks: []Lock{{ID: id, Key: choice.Key}}}}
			out, err := buildTimetables(c, p, req, d)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Options) == 0 {
				t.Errorf("no schedule around %s %s", id, choice.Key)
			}
			checkTimetables(t, c, p, req, out)
		}
	}
	// A course the app would not suggest is kept, with a warning about prerequisites.
	out, err := buildTimetables(c, p, &Request{MaxUnits: 15, Timetable: TimetableOptions{Locks: []Lock{{ID: "COMP 482"}}}}, d)
	if err != nil || len(out.Options) == 0 || !strings.Contains(strings.Join(out.Warnings, " "), "COMP 482 needs") {
		t.Errorf("COMP 482 without prerequisites: %v, %+v", err, out)
	}
	if _, err := buildTimetables(c, p, &Request{MaxUnits: 15, Timetable: TimetableOptions{Locks: []Lock{{ID: "COMP 9999"}}}}, d); err == nil {
		t.Error("an unknown course was locked")
	}
}

// Two locked sections at the same time must be refused by name.
func TestTimetableLockClash(t *testing.T) {
	c, p := setup(t)
	at := func(class string) Section {
		return Section{N: "01", Class: class, Meets: []Meet{{Days: []string{"Mo"}, Start: 600, End: 675}}}
	}
	d := &SectionData{Term: "Spring 2027", Courses: map[string]*SectionCourse{
		"COMP 310": {Title: "A", Units: 3, Sections: []Section{at("1")}}, "MATH 340": {Title: "B", Units: 4, Sections: []Section{at("2")}}}}
	_, err := buildTimetables(c, p, &Request{MaxUnits: 15, Timetable: TimetableOptions{Locks: []Lock{{ID: "COMP 310"}, {ID: "MATH 340"}}}}, d)
	if err == nil || !strings.Contains(err.Error(), "COMP 310 and MATH 340") {
		t.Errorf("got %v", err)
	}
}

// Courses the degree report has for this term are placed, not treated as finished.
func TestTimetableUsesReport(t *testing.T) {
	d := sectionsFor(t)
	c, p := setup(t)
	taken := append(done(allMajor[:14]...), Taken{ID: "COMP 310", Status: "ip", Term: "27SP"}, Taken{ID: "COMP 380/L", Status: "ip", Term: "26FA"})
	out, err := buildTimetables(c, p, &Request{MaxUnits: 15, Taken: taken}, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Locks) != 1 || out.Locks[0].ID != "COMP 310" || !out.Locks[0].Report {
		t.Errorf("locks %+v", out.Locks)
	}
	for _, o := range out.Options {
		for _, it := range o.Items {
			if it.ID == "COMP 380/L" {
				t.Error("the fall course was scheduled again")
			}
		}
	}
}

func TestLabPairing(t *testing.T) {
	m := func(day string, start int) []Meet {
		return []Meet{{Days: []string{day}, Start: start, End: start + 75}}
	}
	d := &SectionData{Courses: map[string]*SectionCourse{
		"X 1":  {Units: 3, Sections: []Section{{N: "01", Class: "1", Meets: m("Mo", 600)}, {N: "10", Class: "2", Meets: m("Tu", 600)}}},
		"X 1L": {Units: 1, Sections: []Section{{N: "01", Class: "3", Meets: m("Mo", 700)}, {N: "11", Class: "4", Meets: m("Tu", 700)}, {N: "12", Class: "5", Meets: m("Tu", 630)}}}}}
	var got []string
	for _, c := range d.options("X 1/L") {
		got = append(got, c.Key)
	}
	if strings.Join(got, " ") != "1-3 2-4" { // 12 overlaps lecture 10
		t.Errorf("pairs %v", got)
	}
}

// checkPicked uses a schedule as the first term and checks the plan that follows.
func checkPicked(t *testing.T, c *Catalog, p *Program, req *Request, term string, o Timetable) {
	t.Helper()
	with := *req
	with.StartTerm, with.First = "Fall 2030", &FirstTerm{Term: term}
	later := with
	later.First, later.Taken = nil, append([]Taken{}, req.Taken...)
	for _, it := range o.Items {
		with.First.Courses = append(with.First.Courses, Taken{ID: it.ID, Units: it.Units})
		later.Taken = append(later.Taken, Taken{ID: it.ID, Units: it.Units, Status: "ip"})
	}
	plan, err := buildPlan(c, p, &with)
	if err != nil {
		t.Errorf("plan: %v", err)
		return
	}
	first := plan.Terms[0]
	if !first.Picked || first.Name != term || first.Units != o.Units || len(first.Entries) != len(o.Items) {
		t.Errorf("first term %+v, schedule has %d units and %d courses", first, o.Units, len(o.Items))
	}
	if len(plan.Terms) > 1 && plan.Terms[1].Name != "Fall 2027" {
		t.Errorf("second term is %s", plan.Terms[1].Name)
	}
	// The same checks every other plan gets, on the terms after the schedule.
	rest := *plan
	rest.Terms = plan.Terms[1:]
	checkPlan(t, c, p, &later, &rest)
	for _, x := range rest.Terms {
		for _, e := range x.Entries {
			for _, id := range e.Courses {
				for _, it := range o.Items {
					if it.ID == id {
						t.Errorf("%s is in the schedule and again in %s", id, x.Name)
					}
				}
			}
		}
	}
}

func TestPickedEdges(t *testing.T) {
	c, p := setup(t)
	// Picking 490 in a fall term puts 491 in the next spring.
	plan, err := buildPlan(c, p, &Request{MaxUnits: 15, StartTerm: "Spring 2027", Taken: done(allMajor[:20]...),
		First: &FirstTerm{"Fall 2027", []Taken{{ID: "COMP 490/L", Units: 3}, {ID: "KIN 999", Units: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Terms[0].Units != 4 || plan.Terms[1].Name != "Spring 2028" || !strings.Contains(fmt.Sprint(plan.Terms[1].Entries), "COMP 491/L") {
		t.Errorf("%+v", plan.Terms[:2])
	}
	// A report course for the same term joins it, and one already passed is dropped.
	plan, err = buildPlan(c, p, &Request{MaxUnits: 15, StartTerm: "Spring 2027", Taken: append(done("MATH 150A"), Taken{ID: "PHIL 230", Status: "ip", Term: "27SP"}),
		First: &FirstTerm{"Spring 2027", []Taken{{ID: "MATH 150A", Units: 5}, {ID: "PHIL 230", Units: 3}}}})
	if err != nil {
		t.Fatal(err)
	}
	if e := plan.Terms[0].Entries; len(e) != 1 || e[0].Label != "PHIL 230" {
		t.Errorf("%+v", e)
	}
	if _, err := buildPlan(c, p, &Request{MaxUnits: 15, StartTerm: "Spring 2027", First: &FirstTerm{"Never", []Taken{{ID: "PHIL 230"}}}}); err == nil {
		t.Error("a bad term was accepted")
	}
}

func TestLockedMarks(t *testing.T) {
	d := sectionsFor(t)
	c, p := setup(t)
	all := d.options("COMP 310")
	opt := TimetableOptions{SkipFull: true, Marks: map[string]string{}, Locks: []Lock{{ID: "COMP 310"}}}
	run := func() (string, string) {
		out, err := buildTimetables(c, p, &Request{MaxUnits: 12, Taken: done(allMajor[:14]...), Timetable: opt}, d)
		if err != nil || len(out.Options) == 0 {
			t.Fatal(err, "no options")
		}
		for _, it := range out.Options[0].Items {
			if it.ID == "COMP 310" {
				return it.Key, strings.Join(out.Warnings, " ")
			}
		}
		t.Fatal("the locked course is missing")
		return "", ""
	}
	for _, x := range all[1:] {
		opt.Marks[x.Key] = "full"
	}
	if key, _ := run(); key != all[0].Key {
		t.Errorf("used %s, but only %s is not full", key, all[0].Key)
	}
	opt.Marks[all[0].Key] = "full"
	if _, warn := run(); !strings.Contains(warn, "every section of COMP 310") {
		t.Errorf("warnings: %q", warn)
	}
}
