package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

type PlanEntry struct {
	Label   string   `json:"label"`
	Courses []string `json:"courses,omitempty"`
	Area    string   `json:"area,omitempty"`
	Units   int      `json:"units"`
	Kind    string   `json:"kind"` // major, elective, ge, free
	Note    string   `json:"note,omitempty"`
}

// FirstTerm is a schedule the student picked. The plan starts with it.
type FirstTerm struct {
	Term    string  `json:"term"`
	Courses []Taken `json:"courses"`
}

type PlanTerm struct {
	Picked  bool        `json:"picked,omitempty"` // the student's own schedule
	Name    string      `json:"name"`
	Units   int         `json:"units"`
	Entries []PlanEntry `json:"entries"`
}

type Plan struct {
	Terms []PlanTerm `json:"terms"`
	Notes []string   `json:"notes"`
}

type task struct {
	PlanEntry
	gives    []string // ids that count as complete afterwards
	prereqs  []Clause
	minUnits int
	season   string // "Fall" or "Spring" when it runs in only one
	follows  string // must be taken in the term right after this course
	height   int
}

const heavyPerTerm = 4 // COMP and MATH courses in one term

func (t *task) heavy() bool {
	return t.Kind == "elective" || len(t.Courses) > 0 && (subject(t.Courses[0]) == "COMP" || subject(t.Courses[0]) == "MATH")
}

func nextTerm(season string, year int) (string, int) {
	if season == "Spring" {
		return "Fall", year
	}
	return "Spring", year + 1
}

func parseTerm(s string) (string, int, error) {
	var season string
	var year int
	if _, err := fmt.Sscanf(s, "%s %d", &season, &year); err != nil || (season != "Fall" && season != "Spring") || year < 2000 || year > 2100 {
		return "", 0, fmt.Errorf("start term must look like \"Fall 2027\"")
	}
	return season, year, nil
}

// planTasks lists everything the student still has to take.
func planTasks(cat *Catalog, p *Program, req *Request) (*Audit, *record, []*task, map[string]bool) {
	a, r := runAudit(cat, p, req)
	var tasks []*task
	planned := map[string]bool{}
	addCourses := func(ids []string, kind string) {
		t := &task{PlanEntry: PlanEntry{Label: strings.Join(ids, " + "), Courses: ids, Units: r.units(ids), Kind: kind}, gives: ids}
		for _, id := range ids {
			planned[id] = true
			t.prereqs = append(t.prereqs, cat.Courses[id].Prereqs...)
			if o := cat.Courses[id].Offered; o != nil {
				if o.Season != "" {
					t.season = o.Season
				}
				if o.Season != "" || o.Rare {
					t.Note = o.Label
				}
			}
			for _, q := range cat.Sequences {
				if q.Then == id {
					t.follows = q.First
				}
			}
		}
		tasks = append(tasks, t)
	}

	for gi, g := range a.Groups {
		if e := p.Groups[gi].Elective; e != nil {
			for left := g.Need - g.Done - g.IP; left > 0; left -= 3 {
				t := &task{PlanEntry: PlanEntry{Label: "Course from " + g.Name, Units: 3, Kind: "elective"}}
				if e.PlanPrereq != "" {
					t.prereqs = []Clause{{Any: []string{e.PlanPrereq}}}
				}
				tasks = append(tasks, t)
			}
			continue
		}
		for ii, it := range g.Items {
			var left []string
			for _, id := range it.Option {
				if !r.counts(id, p.MinGrade, true) {
					left = append(left, id)
				}
			}
			if len(left) == 0 {
				continue
			}
			missing := map[string]bool{}
			for _, id := range left {
				missing[id] = true
			}
			src := p.Groups[gi].Items[ii]
			for oi, opt := range src.Options {
				if !slices.Equal(opt, it.Option) {
					continue
				}
				for _, block := range src.blocks[oi] {
					var ids []string
					for _, id := range block {
						if missing[id] {
							ids = append(ids, id)
						}
					}
					if len(ids) > 0 {
						addCourses(ids, "major")
					}
				}
				break
			}
		}
	}
	// Add prerequisite courses that nothing else supplies, such as pre-calculus.
	for i := 0; i < len(tasks); i++ {
		for _, cl := range tasks[i].prereqs {
			ok := r.met(cl, true)
			for _, id := range cl.Any {
				ok = ok || planned[id] || strings.HasPrefix(id, "GE ")
			}
			if !ok {
				addCourses([]string{cl.Any[0]}, "major")
			}
		}
	}

	// GE still open once the planned major courses are counted too.
	ge := cat.GE
	var plannedIDs []string
	for id := range planned {
		plannedIDs = append(plannedIDs, id)
	}
	list, overlay := r.geCourses(true, plannedIDs)
	final, _ := ge.assign(list)
	var open []*task
	for i := range ge.Areas {
		area := &ge.Areas[i]
		have := int(final.u[i])
		if area.Overlay {
			have = len(overlay[area.ID])
		}
		if r.geMet[area.ID] || r.areaDone(area, have) {
			continue
		}
		for left := r.areaNeed(area) - have; left > 0; left -= 3 {
			label := "GE " + area.ID + ": " + area.Name
			if area.Campus {
				label = area.Name
			}
			t := &task{PlanEntry: PlanEntry{Label: label, Area: area.ID, Units: min(3, area.Need), Kind: "ge"}}
			if left <= 3 {
				t.gives = []string{"GE " + area.ID}
			}
			if area.Upper {
				t.minUnits = 60
			}
			open = append(open, t)
		}
	}
	udLeft := (ge.UpperDivision.Units - ge.udUnits(final) + 2) / 3
	room := map[int]int{}
	for gi, g := range ge.UpperDivision.Groups {
		room[gi] = g.Max - int(final.ud[gi])
	}
	for _, area := range ge.UpperDivision.PlanOrder {
		gi := ge.udGroup[ge.index[area]]
		for _, t := range open {
			if udLeft > 0 && room[gi] > 0 && t.Area == area && t.minUnits == 0 {
				t.minUnits = 60
				t.Label = "Upper division " + t.Label
				udLeft--
				room[gi] -= 3
				break // at most one per area
			}
		}
	}
	for ; udLeft > 0; udLeft-- {
		open = append(open, &task{PlanEntry: PlanEntry{Label: "Upper division GE: Area F", Area: "F", Units: 3, Kind: "ge"}, minUnits: 60})
	}
	tasks = append(tasks, open...)
	return a, r, tasks, planned
}

func buildPlan(cat *Catalog, p *Program, req *Request) (*Plan, error) {
	season, year, err := parseTerm(req.StartTerm)
	if err != nil {
		return nil, err
	}
	if req.MaxUnits < 6 || req.MaxUnits > 21 {
		return nil, fmt.Errorf("units per term must be between 6 and 21")
	}
	var first *PlanTerm
	if req.First != nil && len(req.First.Courses) > 0 {
		if season, year, err = parseTerm(req.First.Term); err != nil {
			return nil, err
		}
		first = &PlanTerm{Name: req.First.Term, Entries: []PlanEntry{}, Picked: true}
		req = withFirst(cat, p, req, reportCode(season, year), first)
		season, year = nextTerm(season, year)
	}
	a, r, tasks, planned := planTasks(cat, p, req)
	plan := &Plan{Terms: []PlanTerm{}, Notes: []string{}}
	ge := cat.GE
	// Greedy scheduling can miss a once-a-year course by one term, so try a few
	// levels of urgency for those courses and keep the shortest plan.
	start := schedule{season: season, year: year, units: a.EarnedUnits + a.IPUnits, max: req.MaxUnits, rec: r}
	var best *schedule
	for weight := range 4 {
		s := start
		if err = s.run(tasks, weight); err == nil && (best == nil || len(s.terms) < len(best.terms)) {
			best = &s
		}
	}
	if best == nil {
		return nil, err
	}
	plan.Terms = append(plan.Terms, best.terms...)
	season, year, units := best.season, best.year, best.units
	// Top up to the degree total, using room in existing terms first.
	for i := 0; units < p.TotalUnits; i++ {
		if i == len(plan.Terms) {
			plan.Terms = append(plan.Terms, PlanTerm{Name: fmt.Sprintf("%s %d", season, year)})
			season, year = nextTerm(season, year)
		}
		t := &plan.Terms[i]
		if n := min(req.MaxUnits-t.Units, p.TotalUnits-units); n > 0 {
			t.Entries = append(t.Entries, PlanEntry{Label: "General electives", Units: n, Kind: "free"})
			t.Units += n
			units += n
		}
	}
	if first != nil {
		plan.Terms = append([]PlanTerm{*first}, plan.Terms...)
	}
	for _, q := range cat.Sequences {
		if planned[q.First] || planned[q.Then] {
			plan.Notes = append(plan.Notes, q.Advice)
		}
		if planned[q.Then] && !planned[q.First] && r.counts(q.First, "", false) {
			plan.Notes = append(plan.Notes, fmt.Sprintf("You have finished %s but not %s. If a spring has already passed in between, ask the department whether you must repeat %s.", q.First, q.Then, q.First))
		}
	}
	for i, c := range ge.Checks {
		if c.Advice != "" && a.Checks[i+1].Have == 0 {
			plan.Notes = append(plan.Notes, c.Advice)
		}
	}
	if a.IPUnits > 0 {
		plan.Notes = append(plan.Notes, "This plan assumes you pass everything in progress with the grade the next course needs.")
	}
	return plan, nil
}

// schedule fills terms one at a time.
type schedule struct {
	season string
	year   int
	units  int
	max    int
	rec    *record
	terms  []PlanTerm
}

func (s *schedule) run(list []*task, weight int) error {
	ge := s.rec.cat.GE
	tasks := make([]*task, len(list))
	for i, t := range list {
		c := *t
		c.height = 0
		tasks[i] = &c
	}
	urgency := setHeights(tasks, weight)

	doneIn := map[string]int{} // term index each course or area is finished in
	met := func(cl Clause) bool {
		if s.rec.met(cl, true) {
			return true
		}
		for _, id := range cl.Any {
			if _, ok := doneIn[id]; ok {
				return true
			}
		}
		return false
	}
	for len(tasks) > 0 {
		now := len(s.terms)
		if now >= 60 {
			return fmt.Errorf("could not finish a plan; check the courses you entered")
		}
		// The second half of a pair is due the term after the first.
		due := func(t *task) bool {
			at, ok := doneIn[t.follows]
			return t.follows != "" && (ok && at == now-1 || s.rec.counts(t.follows, "", true))
		}
		sort.SliceStable(tasks, func(i, j int) bool {
			x, y := tasks[i], tasks[j]
			if due(x) != due(y) {
				return due(x)
			}
			if urgency(x) != urgency(y) {
				return urgency(x) > urgency(y)
			}
			return ge.basic(x.Area) && !ge.basic(y.Area)
		})
		term := PlanTerm{Name: fmt.Sprintf("%s %d", s.season, s.year), Entries: []PlanEntry{}}
		var rest, placed []*task
		heavy, waiting, short := 0, false, false
		for _, t := range tasks {
			ready := true
			for _, cl := range t.prereqs {
				ready = ready && met(cl)
			}
			wrongSeason := t.season != "" && t.season != s.season
			waiting = waiting || ready && wrongSeason
			short = short || ready && !wrongSeason && s.units < t.minUnits
			if !ready || wrongSeason || s.units < t.minUnits || term.Units+t.Units > s.max || t.heavy() && heavy >= heavyPerTerm {
				rest = append(rest, t)
				continue
			}
			if t.heavy() {
				heavy++
			}
			term.Units += t.Units
			term.Entries = append(term.Entries, t.PlanEntry)
			placed = append(placed, t)
		}
		if len(placed) == 0 {
			switch {
			case short: // not enough units yet for upper division GE
				n := min(s.max, 60-s.units)
				term.Units = n
				term.Entries = []PlanEntry{{Label: "General electives", Units: n, Kind: "free"}}
			case !waiting:
				return fmt.Errorf("%s does not fit within your limit of %d units per term", rest[0].Label, s.max)
			}
		}
		for _, t := range placed {
			for _, g := range t.gives {
				doneIn[g] = now
			}
		}
		s.units += term.Units
		tasks = rest
		s.terms = append(s.terms, term)
		s.season, s.year = nextTerm(s.season, s.year)
	}
	return nil
}

// setHeights works out the critical path: how many terms must still follow each
// task. It returns the urgency used for ordering.
func setHeights(tasks []*task, weight int) func(*task) int {
	urgency := func(t *task) int {
		if t.season != "" {
			return t.height + weight
		}
		return t.height
	}
	// Critical path: how many terms must still follow each task.
	for changed, guard := true, 0; changed && guard <= len(tasks)+1; guard++ {
		changed = false
		for _, t := range tasks {
			for _, cl := range t.prereqs {
				for _, u := range tasks {
					for _, g := range u.gives {
						if contains(cl.Any, g) && u != t && u.height < urgency(t)+1 {
							u.height = urgency(t) + 1
							changed = true
						}
					}
				}
			}
		}
	}
	return urgency
}

// withFirst fills in the picked term and returns a request that treats its
// courses as in progress, so the rest of the plan builds on them.
func withFirst(cat *Catalog, p *Program, req *Request, code string, first *PlanTerm) *Request {
	next := *req
	next.Taken = nil
	var picked []Taken
	for _, t := range req.Taken {
		if t.Status == "ip" && t.Term == code {
			picked = append(picked, t) // the degree report has it in this term
		} else {
			next.Taken = append(next.Taken, t)
		}
	}
	_, before := runAudit(cat, p, &next)
	for _, t := range req.First.Courses {
		t.Status, t.Grade, t.Transfer = "ip", "", false
		same := func(o Taken) bool { return o.ID == t.ID }
		if !slices.ContainsFunc(picked, same) && !before.counts(t.ID, p.MinGrade, true) {
			// A repeat replaces the earlier failed try.
			next.Taken = slices.DeleteFunc(next.Taken, same)
			picked = append(picked, t)
		}
	}
	next.Taken = append(next.Taken, picked...)
	_, r := runAudit(cat, p, &next)
	for _, t := range picked {
		e := PlanEntry{Label: t.ID, Units: t.Units, Kind: "picked"}
		if cat.Courses[t.ID] != nil {
			e.Units, e.Courses = r.unitsOf(t.ID), []string{t.ID}
		}
		first.Units += e.Units
		first.Entries = append(first.Entries, e)
	}
	return &next
}
