package main

import (
	"cmp"
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Meet is a weekly meeting. Times are minutes after midnight.
type Meet struct {
	Days  []string `json:"days"`
	Start int      `json:"start"`
	End   int      `json:"end"`
	Room  string   `json:"room"`
	From  int      `json:"from,omitempty"` // yyyymmdd when it does not run all term
	To    int      `json:"to,omitempty"`
}

type Section struct {
	N          string `json:"n"`
	Class      string `json:"class"`
	Mode       string `json:"mode"`
	Meets      []Meet `json:"meets"`
	TBA        bool   `json:"tba,omitempty"`
	Consent    bool   `json:"consent,omitempty"`
	Instructor string `json:"instructor,omitempty"`
}

type SectionCourse struct {
	Title    string    `json:"title"`
	Units    float64   `json:"units"`
	Sections []Section `json:"sections"`
}

// SectionData is one term of class search results, from tools/gen_sections.py.
type SectionData struct {
	Term    string                    `json:"term"`
	Checked string                    `json:"checked"`
	Courses map[string]*SectionCourse `json:"courses"`
	index   []CourseRef
}

type CourseRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// TimetableOptions are the student's choices for next term.
type TimetableOptions struct {
	Locks    []Lock   `json:"locks"`
	Earliest int      `json:"earliest"` // no class before, in minutes; 0 means any
	Latest   int      `json:"latest"`   // no class after
	DaysOff  []string `json:"daysOff"`
	// The app does not track seats. Marks holds what the student saw in class
	// search, by class number: "full" or "waitlist".
	Marks        map[string]string `json:"marks"`
	SkipFull     bool              `json:"skipFull"`
	SkipWaitlist bool              `json:"skipWaitlist"`
}

// Lock keeps a course in every schedule. Key names one section; empty allows any.
type Lock struct {
	ID     string `json:"id"`
	Key    string `json:"key"`
	Report bool   `json:"report,omitempty"` // added from the degree report
}

type Part struct {
	Name string `json:"name"` // "COMP 491L"
	Section
}

// Choice is one way to take a course: a lecture section, with its lab if it has one.
type Choice struct {
	Key   string `json:"key"` // class numbers, such as "16587-16596"
	ID    string `json:"id"`
	Title string `json:"title"`
	Units int    `json:"units"`
	Parts []Part `json:"parts"`
	score float64
}

type TimetableItem struct {
	*Choice
	Why    string `json:"why"`
	Locked bool   `json:"locked"`
	Note   string `json:"note,omitempty"`
}

type Timetable struct {
	Units   int             `json:"units"`
	Days    int             `json:"days"`
	Items   []TimetableItem `json:"items"`
	LeftOut []string        `json:"leftOut"`
}

type Timetables struct {
	Term     string      `json:"term"`
	Checked  string      `json:"checked"`
	Options  []Timetable `json:"options"`
	Locks    []Lock      `json:"locks"` // including courses the degree report has for this term
	Warnings []string    `json:"warnings"`
}

func loadSections(fsys fs.FS, cats map[catalogKey]*Catalog) (*SectionData, error) {
	d := &SectionData{}
	if err := readJSON(fsys, "data/sections.json", d); err != nil {
		return nil, err
	}
	if _, _, err := parseTerm(d.Term); err != nil {
		return nil, fmt.Errorf("sections.json: %w", err)
	}
	d.buildIndex(cats)
	return d, nil
}

// buildIndex lists courses by catalog name, joining pairs such as COMP 110 and 110L.
func (d *SectionData) buildIndex(cats map[catalogKey]*Catalog) {
	joined := map[string]bool{}
	for name := range d.Courses {
		if d.Courses[name+"L"] == nil {
			continue
		}
		for _, c := range cats {
			if c.Courses[name+"/L"] != nil && c.Courses[name] == nil {
				joined[name] = true
			}
		}
	}
	for name, c := range d.Courses {
		if base, isLab := strings.CutSuffix(name, "L"); isLab && joined[base] {
			continue
		}
		id := name
		if joined[name] {
			id += "/L"
		}
		d.index = append(d.index, CourseRef{id, c.Title})
	}
	sort.Slice(d.index, func(i, j int) bool { return d.index[i].ID < d.index[j].ID })
}

func clash(a, b *Meet) bool {
	if a.Start >= b.End || b.Start >= a.End || a.From > 0 && b.From > 0 && (a.From > b.To || b.From > a.To) {
		return false
	}
	for _, d := range a.Days {
		if contains(b.Days, d) {
			return true
		}
	}
	return false
}

func (c *Choice) clashes(o *Choice) bool {
	for i := range c.Parts {
		for j := range c.Parts[i].Meets {
			for k := range o.Parts {
				for l := range o.Parts[k].Meets {
					if clash(&c.Parts[i].Meets[j], &o.Parts[k].Meets[l]) {
						return true
					}
				}
			}
		}
	}
	return false
}

func (c *Choice) any(f func(*Section) bool) bool {
	for i := range c.Parts {
		if f(&c.Parts[i].Section) {
			return true
		}
	}
	return false
}

// marked reports whether the student gave any section of this choice that mark.
func (o *TimetableOptions) marked(c *Choice, mark string) bool {
	return c.any(func(s *Section) bool { return o.Marks[s.Class] == mark })
}

func (o *TimetableOptions) skips(c *Choice) bool {
	return o.SkipFull && o.marked(c, "full") || o.SkipWaitlist && o.marked(c, "waitlist")
}

// options lists every way to take a course this term.
func (d *SectionData) options(id string) []*Choice {
	base, suffix, joined := strings.Cut(id, "/")
	main := d.Courses[base]
	if main == nil {
		return nil
	}
	if !joined {
		var out []*Choice
		for _, s := range main.Sections {
			out = append(out, &Choice{Key: s.Class, ID: id, Title: main.Title, Units: int(math.Round(main.Units)), Parts: []Part{{base, s}}})
		}
		return out
	}
	lab := d.Courses[base+suffix]
	if lab == nil {
		return nil
	}
	// Labs normally share the lecture's section number. Lectures without such a
	// lab go with the labs that are left over.
	lecN, labN := map[string]bool{}, map[string]bool{}
	for _, s := range main.Sections {
		lecN[s.N] = true
	}
	for _, s := range lab.Sections {
		labN[s.N] = true
	}
	var out []*Choice
	for _, x := range main.Sections {
		for _, y := range lab.Sections {
			if x.N != y.N && (labN[x.N] || lecN[y.N]) {
				continue
			}
			a := &Choice{Parts: []Part{{base, x}}}
			if a.clashes(&Choice{Parts: []Part{{base + suffix, y}}}) {
				continue
			}
			out = append(out, &Choice{Key: x.Class + "-" + y.Class, ID: id, Title: main.Title,
				Units: int(math.Round(main.Units + lab.Units)), Parts: []Part{{base, x}, {base + suffix, y}}})
		}
	}
	return out
}

// slot is one thing to fill: a requirement and every set of sections that meets it.
type slot struct {
	label   string
	weight  float64
	must    bool
	heavy   bool
	choices [][]*Choice // each entry is taken together
	why     string
	note    string
}

type partial struct {
	picks []pick
	units int
	heavy int
	score float64
	id    string // sorted section keys, filled in by key
}

type pick struct {
	c *Choice
	s *slot
}

// A title like this usually continues an earlier course.
var continuesRE = regexp.MustCompile(`\b(II|III|IV|B)$`)

const (
	maxLocks   = 12
	beamWidth  = 200
	slotChoice = 120
	timetables = 5
)

// reportCode is how a degree report writes a term: "27SP".
func reportCode(season string, year int) string {
	return fmt.Sprintf("%02d%s", year%100, map[string]string{"Fall": "FA", "Spring": "SP"}[season])
}

func buildTimetables(cat *Catalog, p *Program, req *Request, d *SectionData) (*Timetables, error) {
	season, year, _ := parseTerm(d.Term)
	if req.MaxUnits < 1 || req.MaxUnits > 21 {
		return nil, fmt.Errorf("units per term must be between 1 and 21")
	}
	opt := req.Timetable
	if len(opt.Locks) > maxLocks {
		return nil, fmt.Errorf("you can lock at most %d courses", maxLocks)
	}
	out := &Timetables{Term: d.Term, Checked: d.Checked, Options: []Timetable{}, Warnings: []string{}}

	// Courses the degree report already shows for this term belong in the
	// schedule. They are not finished yet.
	code := reportCode(season, year)
	locked := map[string]bool{}
	for _, l := range opt.Locks {
		if !locked[l.ID] {
			locked[l.ID] = true
			out.Locks = append(out.Locks, l)
		}
	}
	before := *req
	before.Taken = nil
	for _, t := range req.Taken {
		if t.Status == "ip" && t.Term == code {
			if !locked[t.ID] && len(d.options(t.ID)) > 0 {
				locked[t.ID] = true
				out.Locks = append(out.Locks, Lock{ID: t.ID, Report: true})
			} else if !locked[t.ID] {
				out.Warnings = append(out.Warnings, fmt.Sprintf("Your degree report has %s for %s, but class search lists no sections.", t.ID, d.Term))
			}
			continue
		}
		if locked[t.ID] && t.Status == "ip" {
			continue // the student is placing it in this term
		}
		before.Taken = append(before.Taken, t)
	}
	a0, r0 := runAudit(cat, p, &before)

	// What is left once the locked courses are counted.
	with := before
	with.Taken = slices.Clone(before.Taken)
	for _, l := range out.Locks {
		if cat.Courses[l.ID] != nil && !r0.counts(l.ID, p.MinGrade, true) {
			with.Taken = append(with.Taken, Taken{ID: l.ID, Status: "ip"})
		}
	}
	after, _, tasks, _ := planTasks(cat, p, &with)
	urgency := setHeights(tasks, 1)
	units := a0.EarnedUnits + a0.IPUnits

	fits := func(c *Choice) bool {
		if opt.skips(c) {
			return false
		}
		return !c.any(func(s *Section) bool {
			if s.TBA {
				return true
			}
			for _, m := range s.Meets {
				if opt.Earliest > 0 && m.Start < opt.Earliest || opt.Latest > 0 && m.End > opt.Latest {
					return true
				}
				for _, x := range m.Days {
					if contains(opt.DaysOff, x) {
						return true
					}
				}
			}
			return false
		})
	}
	rate := func(c *Choice) {
		c.score = 0
		if opt.marked(c, "full") {
			c.score -= 30
		}
		if opt.marked(c, "waitlist") {
			c.score -= 12
		}
		if c.any(func(s *Section) bool { return s.Consent }) {
			c.score -= 12
		}
		if c.any(func(s *Section) bool { return s.TBA }) {
			c.score -= 10
		}
	}

	var slots []*slot
	for _, l := range out.Locks {
		all := d.options(l.ID)
		if len(all) == 0 {
			return nil, fmt.Errorf("%s has no sections in %s, so it cannot be locked in", l.ID, d.Term)
		}
		s := &slot{label: l.ID, weight: 1000, must: true, why: "Locked in", heavy: heavyCourse(l.ID)}
		for _, c := range all {
			if rate(c); !fits(c) {
				c.score -= 20
			}
			if l.Key == c.Key || l.Key == "" && !opt.skips(c) {
				s.choices = append(s.choices, []*Choice{c})
			}
		}
		if l.Key == "" && len(s.choices) == 0 {
			out.Warnings = append(out.Warnings, fmt.Sprintf("You marked every section of %s full or waitlisted. It stays because it is locked.", l.ID))
			for _, c := range all {
				s.choices = append(s.choices, []*Choice{c})
			}
		}
		if l.Key != "" && len(s.choices) > 0 && opt.skips(s.choices[0][0]) {
			out.Warnings = append(out.Warnings, fmt.Sprintf("You locked a section of %s that you marked full or waitlisted. Pick another section or unlock it to see other times.", l.ID))
		}
		if len(s.choices) == 0 {
			out.Warnings = append(out.Warnings, fmt.Sprintf("The section of %s you locked is no longer listed, so any section is used.", l.ID))
			for _, c := range all {
				s.choices = append(s.choices, []*Choice{c})
			}
		}
		if course := cat.Courses[l.ID]; course != nil {
			if r0.counts(l.ID, p.MinGrade, true) {
				out.Warnings = append(out.Warnings, fmt.Sprintf("You have already passed %s or are taking it now.", l.ID))
			}
			for _, cl := range course.Prereqs {
				if !r0.met(cl, true) {
					out.Warnings = append(out.Warnings, fmt.Sprintf("%s needs %s first.", l.ID, cat.clauseText(cl)))
				}
			}
			s.note = course.Note
		}
		slots = append(slots, s)
	}

	required := map[string]bool{}
	for _, t := range tasks {
		for _, id := range t.Courses {
			required[id] = true
		}
	}
	free := func(id string) bool { return !locked[id] && !r0.counts(id, "", true) }
	usable := func(id string) [][]*Choice {
		var out [][]*Choice
		for _, c := range d.options(id) {
			if fits(c) {
				rate(c)
				out = append(out, []*Choice{c})
			}
		}
		return out
	}
	var closed []string
	for _, t := range tasks {
		ready := units >= t.minUnits && (t.season == "" || t.season == season)
		if t.Kind != "elective" {
			for _, cl := range t.prereqs {
				ready = ready && r0.met(cl, true)
			}
		}
		if !ready {
			continue
		}
		s := &slot{label: t.Label, heavy: t.heavy(), weight: 60 + 25*float64(urgency(t)), why: "Required for the major"}
		switch t.Kind {
		case "elective":
			s.weight, s.why = 70, "Senior elective"
			for id, st := range a0.Courses {
				if st.State != "available" || required[id] || !free(id) || !electiveFor(p, id) {
					continue
				}
				for _, c := range usable(id) {
					if o := cat.Courses[id].Offered; o != nil && o.Season != "" {
						c[0].score += 8 // runs once a year, so take it while it is here
					}
					s.choices = append(s.choices, c)
				}
			}
		case "ge":
			s.weight, s.why = 50, t.Label
			if cat.GE.basic(t.Area) {
				s.weight = 90
			}
			s.note = "Check this course's prerequisites. The app has them only for major courses."
			for id, c := range cat.Courses {
				upper := courseNum(id) >= 300
				if !contains(c.Areas, t.Area) || !free(id) || required[id] || upper != (t.minUnits > 0) || continuesRE.MatchString(c.Title) {
					continue
				}
				bonus := 0.0
				for i, chk := range cat.GE.Checks {
					if chk.Tag != "" && after.Checks[i+1].Have == 0 && contains(c.Tags, chk.Tag) &&
						(chk.Scope == "any" || (chk.Scope == "basic") == cat.GE.basic(t.Area)) {
						bonus += 6 // also covers Ethnic Studies or Information Competence
					}
				}
				for _, x := range usable(id) {
					x[0].score += bonus
					s.choices = append(s.choices, x)
				}
			}
		default:
			if t.season != "" {
				s.weight += 40
			}
			if n := a0.Courses[t.Courses[0]].Unlocks; n > 0 {
				s.why += fmt.Sprintf(", opens %d later", n)
			}
			s.choices = [][]*Choice{nil}
			for _, id := range t.Courses {
				s.note = cmp.Or(s.note, cat.Courses[id].Note)
				var next [][]*Choice
				for _, sofar := range s.choices {
					for _, c := range usable(id) {
						if !slices.ContainsFunc(sofar, c[0].clashes) && len(next) < 2000 {
							next = append(next, append(slices.Clone(sofar), c[0]))
						}
					}
				}
				s.choices = next
			}
		}
		if len(s.choices) == 0 {
			if t.Kind != "elective" { // an elective may just need courses not taken yet
				closed = append(closed, t.Label+" (no section fits your settings)")
			}
			continue
		}
		s.choices = trim(s.choices)
		slots = append(slots, s)
	}
	slices.SortStableFunc(slots, func(x, y *slot) int { return cmp.Compare(y.weight, x.weight) })

	beam := []*partial{{}}
	for _, s := range slots {
		var next []*partial
		for _, b := range beam {
			if !s.must {
				next = append(next, b)
			}
			for _, set := range s.choices {
				if n := b.extend(s, set, req.MaxUnits); n != nil {
					next = append(next, n)
				}
			}
		}
		if len(next) == 0 {
			return nil, lockError(slots)
		}
		slices.SortStableFunc(next, func(x, y *partial) int {
			return cmp.Or(cmp.Compare(y.score, x.score), cmp.Compare(x.key(), y.key()))
		})
		// Two slots of the same kind can produce the same schedule twice.
		next = slices.CompactFunc(next, func(x, y *partial) bool { return x.score == y.score && x.key() == y.key() })
		beam = next[:min(len(next), beamWidth)]
	}

	for _, b := range varied(beam) {
		t := Timetable{Units: b.units, Days: len(b.days()), Items: []TimetableItem{}, LeftOut: slices.Clone(closed)}
		placed := map[*slot]bool{}
		for _, x := range b.picks {
			placed[x.s] = true
			t.Items = append(t.Items, TimetableItem{Choice: x.c, Why: x.s.why, Locked: x.s.must, Note: x.s.note})
		}
		for _, s := range slots {
			if !placed[s] && s.why != "Senior elective" {
				t.LeftOut = append(t.LeftOut, s.label)
			}
		}
		if t.LeftOut == nil {
			t.LeftOut = []string{}
		}
		out.Options = append(out.Options, t)
	}
	if len(out.Options) > 0 && out.Options[0].Units > req.MaxUnits {
		out.Warnings = append(out.Warnings, fmt.Sprintf("Your locked courses add up to %d units, over your limit of %d.", out.Options[0].Units, req.MaxUnits))
	}
	for _, q := range cat.Sequences {
		if l := slices.IndexFunc(out.Locks, func(l Lock) bool { return l.ID == q.Then && l.Key == "" }); l >= 0 || !locked[q.Then] && slices.ContainsFunc(slots, func(s *slot) bool { return s.label == q.Then }) {
			out.Warnings = append(out.Warnings, fmt.Sprintf("%s must be in the same time slot as your %s. Lock the section that matches.", q.Then, q.First))
		}
	}
	if out.Locks == nil {
		out.Locks = []Lock{}
	}
	return out, nil
}

func heavyCourse(id string) bool { return subject(id) == "COMP" || subject(id) == "MATH" }

func electiveFor(p *Program, id string) bool {
	for _, g := range p.Groups {
		if g.Elective != nil && g.Elective.accepts(id) {
			return true
		}
	}
	return false
}

// trim drops sections that differ only in room or teacher, then keeps a mix of courses.
func trim(all [][]*Choice) [][]*Choice {
	type entry struct {
		set   []*Choice
		id    string
		time  string
		key   string
		score float64
	}
	var list []entry
	for _, set := range all {
		e := entry{set: set}
		for _, c := range set {
			e.id += c.ID + ";"
			e.key += c.Key + ";"
			e.score += c.score
			for _, p := range c.Parts {
				e.time += fmt.Sprint(p.Name, p.Meets == nil)
				for _, m := range p.Meets {
					e.time += fmt.Sprint(m.Days, m.Start, m.End, m.From, m.To)
				}
			}
		}
		list = append(list, e)
	}
	slices.SortFunc(list, func(x, y entry) int {
		return cmp.Or(cmp.Compare(y.score, x.score), cmp.Compare(x.id, y.id), cmp.Compare(x.key, y.key))
	})
	seen, perCourse, groups := map[string]bool{}, map[string]int{}, [][]entry{}
	for _, e := range list {
		if seen[e.id+e.time] {
			continue
		}
		seen[e.id+e.time] = true
		n := perCourse[e.id]
		perCourse[e.id]++
		for len(groups) <= n {
			groups = append(groups, nil)
		}
		groups[n] = append(groups[n], e)
	}
	var out [][]*Choice
	for _, g := range groups {
		for _, e := range g {
			if len(out) < slotChoice {
				out = append(out, e.set)
			}
		}
	}
	return out
}

func (b *partial) extend(s *slot, set []*Choice, limit int) *partial {
	units, heavy := b.units, b.heavy
	if s.heavy {
		heavy++
	}
	for _, c := range set {
		units += c.Units
	}
	if !s.must && (units > limit || s.heavy && heavy > heavyPerTerm) {
		return nil
	}
	for _, c := range set {
		for _, x := range b.picks {
			if x.c.ID == c.ID || x.c.clashes(c) {
				return nil
			}
		}
	}
	n := &partial{picks: make([]pick, len(b.picks), len(b.picks)+len(set)), units: units, heavy: heavy}
	copy(n.picks, b.picks)
	for _, c := range set {
		n.picks = append(n.picks, pick{c, s})
	}
	n.rate()
	return n
}

var weekdays = map[string]int{"Mo": 0, "Tu": 1, "We": 2, "Th": 3, "Fr": 4, "Sa": 5, "Su": 6}

// rate scores a schedule: useful courses first, then open seats, few days and short gaps.
func (b *partial) rate() {
	b.score = 0
	var times [7][][2]int
	for i, x := range b.picks {
		if i == 0 || b.picks[i-1].s != x.s { // a slot's picks sit next to each other
			b.score += x.s.weight
		}
		b.score += x.c.score
		for p := range x.c.Parts {
			for _, m := range x.c.Parts[p].Meets {
				for _, d := range m.Days {
					n := weekdays[d]
					times[n] = append(times[n], [2]int{m.Start, m.End})
				}
			}
		}
	}
	for _, day := range times {
		if len(day) == 0 {
			continue
		}
		b.score -= 3
		slices.SortFunc(day, func(x, y [2]int) int { return cmp.Compare(x[0], y[0]) })
		for i := 1; i < len(day); i++ {
			if gap := day[i][0] - day[i-1][1]; gap > 30 {
				b.score -= float64(gap) / 60
			}
		}
	}
}

func (b *partial) days() map[string][]*Meet {
	out := map[string][]*Meet{}
	for _, x := range b.picks {
		for i := range x.c.Parts {
			for j := range x.c.Parts[i].Meets {
				m := &x.c.Parts[i].Meets[j]
				for _, d := range m.Days {
					out[d] = append(out[d], m)
				}
			}
		}
	}
	return out
}

func (b *partial) key() string {
	if b.id != "" {
		return b.id
	}
	keys := make([]string, len(b.picks))
	for i, x := range b.picks {
		keys[i] = x.c.Key
	}
	sort.Strings(keys)
	b.id = strings.Join(keys, " ")
	return b.id
}

// varied picks good schedules that are not just small changes of each other.
func varied(all []*partial) []*partial {
	var out []*partial
	used := map[string]bool{}
	for len(out) < timetables {
		var best *partial
		bestScore := math.Inf(-1)
		for _, b := range all {
			if len(b.picks) == 0 || used[b.key()] {
				continue
			}
			same := 0.0
			for _, o := range out {
				n := 0
				for _, x := range b.picks {
					for _, y := range o.picks {
						if x.c.Key == y.c.Key {
							n++
						}
					}
				}
				same = max(same, float64(n)/float64(len(b.picks)))
			}
			if s := b.score - 40*same; s > bestScore {
				best, bestScore = b, s
			}
		}
		if best == nil {
			break
		}
		used[best.key()] = true
		out = append(out, best)
	}
	return out
}

// lockError explains which locked courses cannot go together.
func lockError(slots []*slot) error {
	for i, a := range slots {
		for _, b := range slots[i+1:] {
			if !a.must || !b.must {
				continue
			}
			ok := false
			for _, x := range a.choices {
				for _, y := range b.choices {
					ok = ok || !x[0].clashes(y[0])
				}
			}
			if !ok {
				return fmt.Errorf("%s and %s are locked at times that overlap. Unlock one of them or choose another section", a.label, b.label)
			}
		}
	}
	return fmt.Errorf("the locked courses cannot all fit together. Unlock one of them")
}
