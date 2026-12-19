package main

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"
)

type Taken struct {
	ID       string `json:"id"`
	Grade    string `json:"grade"`
	Units    int    `json:"units,omitempty"` // units on the record, when they differ from the catalog
	Transfer bool   `json:"transfer,omitempty"`
	Term     string `json:"term,omitempty"` // "27SP", from a degree report
	Status   string `json:"status"`         // "done" or "ip"
}

type Request struct {
	First     *FirstTerm       `json:"first"` // the schedule picked for the coming term
	Timetable TimetableOptions `json:"timetable"`
	Year      string           `json:"year"`
	Program   string           `json:"program"`
	GEYear    string           `json:"geYear"`   // empty means the same as Year
	Certified bool             `json:"transfer"` // lower division GE certified by a transfer school
	GEMet     []string         `json:"geMet"`    // GE areas already met on the degree report
	Taken     []Taken          `json:"taken"`
	CalcReady bool             `json:"calcReady"`
	Choices   map[string]int   `json:"choices"`
	StartTerm string           `json:"startTerm"` // "Spring 2027"
	MaxUnits  int              `json:"maxUnits"`
}

// Status values: done, ip, partial, todo.
type ItemResult struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Option []string `json:"option"`
	Units  int      `json:"units"`
}

type GroupResult struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Status string       `json:"status"`
	Done   int          `json:"doneUnits"`
	IP     int          `json:"ipUnits"`
	Need   int          `json:"needUnits"`
	Items  []ItemResult `json:"items,omitempty"`
	Used   []string     `json:"used,omitempty"`
}

type AreaResult struct {
	Area      string   `json:"area"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	Have      int      `json:"have"`
	Need      int      `json:"need"`
	Campus    bool     `json:"campus,omitempty"`
	Certified bool     `json:"certified,omitempty"` // met on the degree report
	Courses   []string `json:"courses"`
}

type CourseState struct {
	State   string   `json:"state"` // done, ip, available, locked, ask, retired
	Missing []string `json:"missing,omitempty"`
	Unlocks int      `json:"unlocks"`
}

type Audit struct {
	EarnedUnits int                    `json:"earnedUnits"`
	IPUnits     int                    `json:"ipUnits"`
	TotalUnits  int                    `json:"totalUnits"`
	Groups      []GroupResult          `json:"groups"`
	GE          []AreaResult           `json:"ge"`
	Checks      []AreaResult           `json:"checks"`
	Courses     map[string]CourseState `json:"courses"`
	Next        []string               `json:"next"`
	Warnings    []string               `json:"warnings"`
}

const maxTransferUnits = 70 // from community colleges

type geState struct {
	u  [maxAreas]uint8    // capped units, indexed like GE.Areas
	ud [maxUDGroups]uint8 // capped upper division units, by group
}

func (g *GE) udUnits(s geState) int {
	n := 0
	for _, v := range s.ud {
		n += int(v)
	}
	return min(g.UpperDivision.Units, n)
}

func (g *GE) score(s geState) int {
	t := g.udUnits(s)
	for _, v := range s.u {
		t += int(v)
	}
	return t
}

// areaNeed is smaller in some areas for certified transfer students.
func (r *record) areaNeed(a *Area) int {
	if r.cert && a.TransferNeed > 0 {
		return a.TransferNeed
	}
	return a.Need
}

func (r *record) areaDone(a *Area, have int) bool {
	return have >= r.areaNeed(a) || a.Enough > 0 && have >= a.Enough
}

type geNode struct {
	st     geState
	prev   *geNode
	course string
	area   int
}

type geCourse struct {
	id    string
	units int
	areas []int
}

// assignGE puts each course in at most one area so the most requirement units are covered.
func (g *GE) assign(courses []geCourse) (geState, map[string]int) {
	const beam = 1000
	layer := map[geState]*geNode{{}: {area: -1}}
	for _, c := range courses {
		next := make(map[geState]*geNode, len(layer)*2)
		for _, n := range g.sortedNodes(layer) { // fixed order, so results never vary
			st := n.st
			if next[st] == nil {
				next[st] = n
			}
			for _, a := range c.areas {
				ns := st
				ns.u[a] = min(uint8(g.Areas[a].Need), ns.u[a]+uint8(c.units))
				if gi := g.udGroup[a]; gi >= 0 && courseNum(c.id) >= 300 {
					ns.ud[gi] = min(uint8(g.UpperDivision.Groups[gi].Max), ns.ud[gi]+uint8(c.units))
				}
				if ns != st && next[ns] == nil {
					next[ns] = &geNode{st: ns, prev: n, course: c.id, area: a}
				}
			}
		}
		if len(next) > beam {
			all := g.sortedNodes(next)
			next = make(map[geState]*geNode, beam)
			for _, n := range all[:beam] {
				next[n.st] = n
			}
		}
		layer = next
	}
	best := g.sortedNodes(layer)[0]
	used := map[string]int{}
	for n := best; n != nil && n.area >= 0; n = n.prev {
		used[n.course] = n.area
	}
	return best.st, used
}

// sortedNodes returns the best states first, in an order that never varies.
func (g *GE) sortedNodes(m map[geState]*geNode) []*geNode {
	type scored struct {
		n *geNode
		s int
	}
	all := make([]scored, 0, len(m))
	for st, n := range m {
		all = append(all, scored{n, g.score(st)})
	}
	slices.SortFunc(all, func(x, y scored) int {
		a, b := x.n.st, y.n.st
		return cmp.Or(y.s-x.s, bytes.Compare(b.u[:], a.u[:]),
			bytes.Compare(b.ud[:], a.ud[:]))
	})
	out := make([]*geNode, len(all))
	for i, x := range all {
		out[i] = x.n
	}
	return out
}

// record is what the student has: passed courses, and ones in progress.
type record struct {
	cat    *Catalog
	prog   *Program
	taken  map[string]Taken
	calc   bool
	cert   bool
	geMet  map[string]bool
	other  []Taken         // credit for courses outside the catalog
	geDone map[string]bool // area met by finished courses
	geAny  map[string]bool // area met counting courses in progress
}

func (r *record) counts(id, min string, ip bool) bool {
	t, ok := r.taken[id]
	if !ok {
		return false
	}
	if t.Status == "ip" {
		return ip
	}
	return gradeOK(t.Grade, min)
}

// met reports whether a prerequisite clause is satisfied.
func (r *record) met(cl Clause, ip bool) bool {
	for _, id := range cl.Any {
		if area, ok := strings.CutPrefix(id, "GE "); ok {
			if r.geDone[area] || ip && r.geAny[area] {
				return true
			}
		} else if r.counts(id, cl.Min, ip) || r.calc && (id == "MATH 102" || id == "MATH 105") {
			return true
		}
	}
	return false
}

func (c *Catalog) clauseText(cl Clause) string {
	ids := make([]string, len(cl.Any))
	for i, id := range cl.Any {
		if a, ok := strings.CutPrefix(id, "GE "); ok {
			id = c.GE.label(a)
		}
		ids[i] = id
	}
	s := strings.Join(ids, " or ")
	if cl.Min != "" {
		s += " (" + cl.Min + " or better)"
	}
	return s
}

func buildRecord(cat *Catalog, p *Program, req *Request) (*record, []string) {
	r := &record{cat: cat, prog: p, taken: map[string]Taken{}, calc: req.CalcReady, cert: req.Certified, geMet: map[string]bool{},
		geDone: map[string]bool{}, geAny: map[string]bool{}}
	for _, a := range req.GEMet {
		r.geMet[a] = true
	}
	var warn []string
	for _, t := range req.Taken {
		if t.Units < 0 || t.Units > 12 {
			t.Units = 0
		}
		if cat.Courses[t.ID] == nil && t.Units > 0 && (t.Status == "ip" || gradeRank[t.Grade] > 0) {
			r.other = append(r.other, t) // transfer or exam credit: units only
			continue
		}
		if cat.Courses[t.ID] == nil {
			warn = append(warn, fmt.Sprintf("%q is not in this catalog, so it was ignored.", t.ID))
			continue
		}
		if _, ok := gradeRank[t.Grade]; !ok && t.Grade != "" {
			warn = append(warn, fmt.Sprintf("%s: unknown grade %q, so it was ignored.", t.ID, t.Grade))
			continue
		}
		r.taken[t.ID] = t
	}
	return r, warn
}

// unitsOf uses the units on the record, then the student's catalog for finished
// courses, then today's units for anything still to take.
func (r *record) unitsOf(id string) int {
	c, t := r.cat.Courses[id], r.taken[id]
	switch {
	case t.Units > 0:
		return t.Units
	case t.Status == "done" || c.NowUnits == 0:
		return c.Units
	}
	return c.NowUnits
}

// geCourses lists courses that can count for GE, with the overlay areas they meet.
func (r *record) geCourses(ip bool, extra []string) ([]geCourse, map[string][]string) {
	planned := map[string]bool{}
	ids := append([]string{}, extra...)
	for _, id := range extra {
		planned[id] = true
	}
	for id := range r.taken {
		if !planned[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var out []geCourse
	overlay := map[string][]string{}
	for _, id := range ids {
		var idx []int
		for i, a := range r.cat.GE.Areas {
			min := ""
			if a.Basic {
				min = "C-"
			}
			if !contains(r.cat.Courses[id].Areas, a.ID) || !planned[id] && !r.counts(id, min, ip) {
				continue
			}
			if a.Overlay {
				overlay[a.ID] = append(overlay[a.ID], id)
			} else {
				idx = append(idx, i)
			}
		}
		if len(idx) > 0 {
			out = append(out, geCourse{id, r.unitsOf(id), idx})
		}
	}
	return out, overlay
}

func status(done, any bool, some bool) string {
	switch {
	case done:
		return "done"
	case any:
		return "ip"
	case some:
		return "partial"
	}
	return "todo"
}

// pickOptions chooses one option per item, never using a course twice in a group.
func (r *record) pickOptions(g *Group, choices map[string]int) []int {
	best, bestScore := make([]int, len(g.Items)), -1
	cur := make([]int, len(g.Items))
	used := map[string]bool{}
	var walk func(i, score int)
	walk = func(i, score int) {
		if i == len(g.Items) {
			if score > bestScore {
				bestScore = score
				copy(best, cur)
			}
			return
		}
		it := &g.Items[i]
		ok := false
	options:
		for oi, opt := range it.Options {
			for _, id := range opt {
				if used[id] {
					continue options
				}
			}
			ok = true
			full, fullIP, s := true, true, 0
			for _, id := range opt {
				d, a := r.counts(id, r.prog.MinGrade, false), r.counts(id, r.prog.MinGrade, true)
				full, fullIP = full && d, fullIP && a
				if a {
					s += 40
				}
			}
			if full {
				s += 10000
			} else if fullIP {
				s += 5000
			}
			if c, set := choices[it.ID]; set && c == oi {
				s += 20
			} else if !set && oi == 0 {
				s++
			}
			for _, id := range opt {
				used[id] = true
			}
			cur[i] = oi
			walk(i+1, score+s)
			for _, id := range opt {
				delete(used, id)
			}
			if len(it.Options) == 1 {
				break
			}
		}
		if !ok {
			cur[i] = 0
			walk(i+1, score)
		}
	}
	walk(0, 0)
	return best
}

func (r *record) units(ids []string) int {
	n := 0
	for _, id := range ids {
		n += r.unitsOf(id)
	}
	return n
}

func runAudit(cat *Catalog, p *Program, req *Request) (*Audit, *record) {
	r, warn := buildRecord(cat, p, req)
	a := &Audit{TotalUnits: p.TotalUnits, Courses: map[string]CourseState{}, Warnings: warn, Next: []string{}}
	if a.Warnings == nil {
		a.Warnings = []string{}
	}
	transfer := 0
	add := func(t Taken, units int) {
		switch {
		case t.Status == "ip":
			a.IPUnits += units
		case gradeOK(t.Grade, ""):
			a.EarnedUnits += units
			if t.Transfer {
				transfer += units
			}
		}
	}
	for id, t := range r.taken {
		add(t, r.unitsOf(id))
	}
	for _, t := range r.other {
		add(t, t.Units)
	}
	if over := transfer - maxTransferUnits; over > 0 {
		a.EarnedUnits -= over
		a.Warnings = append(a.Warnings, fmt.Sprintf("You have %d transfer units. At most %d from community colleges count toward the degree, so %d were left out.", transfer, maxTransferUnits, over))
	}

	// General education: once with finished courses only, once with courses in progress.
	ge := cat.GE
	doneList, doneOver := r.geCourses(false, nil)
	anyList, anyOver := r.geCourses(true, nil)
	doneState, _ := ge.assign(doneList)
	anyState, used := ge.assign(anyList)
	doneHave, anyHave := map[string]int{}, map[string]int{}
	for i := range ge.Areas {
		area := &ge.Areas[i]
		res := AreaResult{Area: area.ID, Name: area.Name, Need: r.areaNeed(area), Campus: area.Campus, Courses: []string{}}
		d, n := int(doneState.u[i]), int(anyState.u[i])
		if area.Overlay {
			d, n = min(area.Need, len(doneOver[area.ID])), min(area.Need, len(anyOver[area.ID]))
			res.Courses = append(res.Courses, anyOver[area.ID]...)
		}
		if r.geMet[area.ID] {
			d, n = max(d, res.Need), max(n, res.Need)
			res.Certified = true
		}
		d, n = min(d, res.Need), min(n, res.Need)
		doneHave[area.ID], anyHave[area.ID] = d, n
		r.geDone[area.ID], r.geAny[area.ID] = r.areaDone(area, d), r.areaDone(area, n)
		res.Have = n
		res.Status = status(r.areaDone(area, d), r.areaDone(area, n), n > 0)
		for id, ai := range used {
			if ai == i {
				res.Courses = append(res.Courses, id)
			}
		}
		sort.Strings(res.Courses)
		a.GE = append(a.GE, res)
	}
	udNeed := ge.UpperDivision.Units
	ud := AreaResult{Area: "UD", Name: ge.UpperDivision.Name, Have: ge.udUnits(anyState), Need: udNeed, Courses: []string{}}
	ud.Status = status(ge.udUnits(doneState) >= udNeed, ud.Have >= udNeed, ud.Have > 0)
	a.Checks = append(a.Checks, ud)
	for _, c := range ge.Checks {
		if c.Tag != "" {
			a.Checks = append(a.Checks, r.tagCheck(c))
			continue
		}
		d, n := 0, 0
		for _, id := range c.Sum {
			d += doneHave[id]
			n += anyHave[id]
		}
		a.Checks = append(a.Checks, AreaResult{Area: "SUM", Name: c.Name, Have: min(n, c.Units), Need: c.Units,
			Status: status(d >= c.Units, n >= c.Units, n > 0), Courses: []string{}})
	}

	// Major requirements.
	required := map[string]bool{}
	for gi := range p.Groups {
		g := &p.Groups[gi]
		gr := GroupResult{ID: g.ID, Name: g.Name}
		if e := g.Elective; e != nil {
			gr.Need = e.Units
			for _, id := range cat.electiveIDs(e) {
				if r.counts(id, p.MinGrade, false) {
					gr.Done += r.unitsOf(id)
					gr.Used = append(gr.Used, id)
				} else if r.counts(id, p.MinGrade, true) {
					gr.IP += r.unitsOf(id)
					gr.Used = append(gr.Used, id)
				}
			}
			gr.Done = min(gr.Done, e.Units)
			gr.IP = min(gr.IP, e.Units-gr.Done)
		} else {
			picks := r.pickOptions(g, req.Choices)
			for i, it := range g.Items {
				opt := it.Options[picks[i]]
				done, any, some := true, true, false
				for _, id := range opt {
					required[id] = true
					u := r.unitsOf(id)
					gr.Need += u
					switch {
					case r.counts(id, p.MinGrade, false):
						gr.Done += u
						some = true
					case r.counts(id, p.MinGrade, true):
						gr.IP += u
						done, some = false, true
					default:
						done, any = false, false
						if t, ok := r.taken[id]; ok {
							a.Warnings = append(a.Warnings, fmt.Sprintf("%s with a grade of %s does not count; the major needs %s or better.", id, t.Grade, p.MinGrade))
						}
					}
				}
				name := it.Name
				if name == "" {
					name = cat.Courses[opt[0]].Title
				}
				gr.Items = append(gr.Items, ItemResult{ID: it.ID, Name: name, Option: opt, Units: r.units(opt), Status: status(done, any, some)})
			}
		}
		gr.Status = status(gr.Done >= gr.Need, gr.Done+gr.IP >= gr.Need, gr.Done+gr.IP > 0)
		a.Groups = append(a.Groups, gr)
	}

	// State of every course in the major, for the map and the suggestions.
	show := map[string]bool{}
	for id := range required {
		show[id] = true
	}
	for _, g := range p.Groups {
		for _, it := range g.Items {
			for _, o := range it.Options {
				for _, id := range o {
					show[id] = true
				}
			}
		}
		if g.Elective != nil {
			for _, id := range cat.electiveIDs(g.Elective) {
				show[id] = true
			}
		}
	}
	unlocks := unlockCounts(cat, required)
	for id := range show {
		st := CourseState{Unlocks: unlocks[id]}
		switch {
		case r.counts(id, p.MinGrade, false):
			st.State = "done"
		case r.counts(id, p.MinGrade, true):
			st.State = "ip"
		default:
			st.State = "available"
			if cat.Courses[id].Retired {
				st.State = "retired"
				break
			}
			for _, cl := range cat.Courses[id].Prereqs {
				if !r.met(cl, true) {
					st.State = "locked"
					st.Missing = append(st.Missing, cat.clauseText(cl))
				}
			}
			// No listed prerequisite on an advanced course means consent or a varying topic.
			if len(cat.Courses[id].Prereqs) == 0 && courseNum(id) >= 300 {
				st.State = "ask"
			}
			if st.State == "available" && required[id] {
				a.Next = append(a.Next, id)
			}
		}
		a.Courses[id] = st
	}
	sort.Slice(a.Next, func(i, j int) bool {
		x, y := a.Next[i], a.Next[j]
		if unlocks[x] != unlocks[y] {
			return unlocks[x] > unlocks[y]
		}
		return x < y
	})
	return a, r
}

func (r *record) isBasic(id string) bool {
	for _, a := range r.cat.Courses[id].Areas {
		if r.cat.GE.basic(a) {
			return true
		}
	}
	return false
}

func (r *record) tagCheck(c Check) AreaResult {
	res := AreaResult{Area: c.Tag, Name: c.Name, Need: 1, Courses: []string{}}
	ok := func(id string) bool { return c.Scope == "any" || r.isBasic(id) == (c.Scope == "basic") }
	done := false
	for id := range r.taken {
		if contains(r.cat.Courses[id].Tags, c.Tag) && ok(id) && r.counts(id, "", true) {
			res.Have = 1
			res.Courses = append(res.Courses, id)
			done = done || r.counts(id, "", false)
		}
	}
	sort.Strings(res.Courses)
	res.Status = status(done, res.Have > 0, false)
	return res
}

// unlockCounts says how many required courses depend on each course, directly or not.
func unlockCounts(cat *Catalog, required map[string]bool) map[string]int {
	dependents := map[string][]string{}
	for id := range required {
		for _, cl := range cat.Courses[id].Prereqs {
			for _, p := range cl.Any {
				dependents[p] = append(dependents[p], id)
			}
		}
	}
	out := map[string]int{}
	for id := range cat.Courses {
		seen := map[string]bool{}
		stack := []string{id}
		for len(stack) > 0 {
			x := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, d := range dependents[x] {
				if !seen[d] {
					seen[d] = true
					stack = append(stack, d)
				}
			}
		}
		out[id] = len(seen)
	}
	return out
}
