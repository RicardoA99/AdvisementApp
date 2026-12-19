package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type Course struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Units       int      `json:"units"`
	NowUnits    int      `json:"nowUnits,omitempty"` // set when units changed since this catalog
	Retired     bool     `json:"retired,omitempty"`  // no longer in the current catalog
	Added       bool     `json:"added,omitempty"`    // newer than this catalog
	Description string   `json:"description,omitempty"`
	Offered     *Offered `json:"offered,omitempty"`
	Areas       []string `json:"areas,omitempty"` // GE and campus areas
	Tags        []string `json:"tags,omitempty"`  // ES, IC
	Prereqs     []Clause `json:"prereqs,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// Clause is met by any one of its courses (or a completed "GE x" area).
type Clause struct {
	Any []string `json:"any"`
	Min string   `json:"min,omitempty"`
}

type Item struct {
	ID      string     `json:"id"`
	Name    string     `json:"name,omitempty"`
	Options [][]string `json:"options"`
	// blocks groups each option into courses taken in the same term. In the
	// data files those are joined with "+", for example "GEOG 101+GEOG 102".
	blocks [][][]string
}

type Elective struct {
	Units      int      `json:"units"`
	Subject    string   `json:"subject"`
	Min        int      `json:"min"`
	Max        int      `json:"max"`
	Exclude    []string `json:"exclude"`
	Include    []string `json:"include"`
	PlanPrereq string   `json:"planPrereq"`
}

type Group struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Items    []Item    `json:"items,omitempty"`
	Elective *Elective `json:"elective,omitempty"`
}

type Program struct {
	ID         string   `json:"id"`
	Year       string   `json:"year"`
	Name       string   `json:"name"`
	Department string   `json:"department"`
	College    string   `json:"college"`
	TotalUnits int      `json:"totalUnits"`
	MinGrade   string   `json:"minGrade"`
	Source     string   `json:"source"`
	RoadMap    string   `json:"roadMap"`
	Groups     []Group  `json:"groups"`
	DPRCode    string   `json:"dprCode"` // program code printed on degree reports
	Notes      []string `json:"notes"`
}

type Area struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Need         int      `json:"need"`
	Enough       int      `json:"enough"`       // fewer units that still complete the area
	Basic        bool     `json:"basic"`        // Basic Skills: C- or better
	Upper        bool     `json:"upper"`        // upper division only
	Campus       bool     `json:"campus"`       // campus requirement, not counted as GE units
	TransferNeed int      `json:"transferNeed"` // smaller need for certified transfer students
	Overlay      bool     `json:"overlay"`      // a course can meet this along with another area
	Also         []string `json:"also"`         // other catalog sections that count here
}

type Check struct {
	Name   string   `json:"name"`
	Tag    string   `json:"tag"`
	Scope  string   `json:"scope"` // any, basic, other
	Sum    []string `json:"sum"`
	Units  int      `json:"units"`
	Advice string   `json:"advice"`
}

// GE is one catalog year's General Education pattern, from ge.json.
type GE struct {
	Name           string              `json:"name"`
	CurrentCatalog string              `json:"currentCatalog"` // where today's units and prerequisites come from
	PrereqAreas    map[string]string   `json:"prereqAreas"`
	CourseAreas    map[string][]string `json:"courseAreas"` // areas granted by the major, not the GE list
	Areas          []Area              `json:"areas"`
	Checks         []Check             `json:"checks"`
	UpperDivision  struct {
		Name      string   `json:"name"`
		Units     int      `json:"units"`
		PlanOrder []string `json:"planOrder"`
		Groups    []struct {
			Areas []string `json:"areas"`
			Max   int      `json:"max"`
		} `json:"groups"`
	} `json:"upperDivision"`
	index   map[string]int
	udGroup []int // upper division group of each area, or -1
}

const maxAreas, maxUDGroups = 16, 4

func (g *GE) prepare() error {
	if len(g.Areas) > maxAreas || len(g.UpperDivision.Groups) > maxUDGroups {
		return fmt.Errorf("ge.json: too many areas or groups")
	}
	g.index = map[string]int{}
	for i, a := range g.Areas {
		if a.Need < 1 || a.Need > 20 {
			return fmt.Errorf("ge.json: area %s needs a unit count", a.ID)
		}
		g.index[a.ID] = i
		g.udGroup = append(g.udGroup, -1)
	}
	lookup := func(ids []string) error {
		for _, id := range ids {
			if _, ok := g.index[id]; !ok {
				return fmt.Errorf("ge.json: unknown area %q", id)
			}
		}
		return nil
	}
	for gi, ud := range g.UpperDivision.Groups {
		if err := lookup(ud.Areas); err != nil {
			return err
		}
		for _, id := range ud.Areas {
			g.udGroup[g.index[id]] = gi
		}
	}
	for _, c := range g.Checks {
		if err := lookup(c.Sum); err != nil {
			return err
		}
	}
	return lookup(g.UpperDivision.PlanOrder)
}

func (g *GE) basic(id string) bool { i, ok := g.index[id]; return ok && g.Areas[i].Basic }
func (g *GE) label(id string) string {
	if i, ok := g.index[id]; ok {
		return "GE " + id + " " + g.Areas[i].Name
	}
	return "GE " + id
}

type Catalog struct {
	Offerings *Offerings
	Sequences []Sequence
	Year      string
	GEYear    string
	GE        *GE
	Courses   map[string]*Course
	Programs  map[string]*Program
}

var gradeRank = map[string]int{"A": 12, "A-": 11, "B+": 10, "B": 9, "B-": 8, "C+": 7, "C": 6, "C-": 5,
	"CR": 5, "EX": 6, "D+": 4, "D": 3, "D-": 2, "F": 0, "NC": 0, "W": 0, "WU": 0, "I": 0}

// gradeOK treats a blank grade as good enough: the student said it was passed.
func gradeOK(grade, min string) bool {
	if grade == "" {
		return true
	}
	need := 2
	if min != "" {
		need = gradeRank[min]
	}
	return gradeRank[grade] >= need
}

var (
	numRE   = regexp.MustCompile(`\d{3}`)
	gradeRE = regexp.MustCompile(`^([A-D][+-]?):\s*(.+)$`)
)

func courseNum(id string) int { n, _ := strconv.Atoi(numRE.FindString(id)); return n }
func subject(id string) string {
	s, _, _ := strings.Cut(id, " ")
	return s
}

func parsePrereqs(s string) []Clause {
	var out []Clause
	for _, part := range strings.Split(s, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var c Clause
		if m := gradeRE.FindStringSubmatch(part); m != nil {
			c.Min, part = m[1], m[2]
		}
		for _, id := range strings.Split(part, "|") {
			c.Any = append(c.Any, strings.TrimSpace(id))
		}
		out = append(out, c)
	}
	return out
}

func readJSON(fsys fs.FS, name string, v any) error {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// catalogKey pairs a major's catalog year with a GE catalog year, which can
// differ, as they often do for transfer students.
type catalogKey struct{ major, ge string }

// loadCatalogs reads data/<year>/. A new major is one more file in programs/.
func loadCatalogs(fsys fs.FS) (map[catalogKey]*Catalog, error) {
	entries, err := fs.ReadDir(fsys, "data")
	if err != nil {
		return nil, err
	}
	var years []fs.DirEntry
	for _, e := range entries {
		if e.IsDir() {
			years = append(years, e)
		}
	}
	out := map[catalogKey]*Catalog{}
	for _, y := range years {
		for _, g := range years {
			c, err := loadCatalog(fsys, y.Name(), g.Name())
			if err != nil {
				return nil, fmt.Errorf("catalog %s with GE %s: %w", y.Name(), g.Name(), err)
			}
			if err := c.addOfferings(fsys); err != nil {
				return nil, err
			}
			out[catalogKey{y.Name(), g.Name()}] = c
		}
	}
	return out, nil
}

func readGE(fsys fs.FS, year string) (*GE, error) {
	g := &GE{}
	if err := readJSON(fsys, path.Join("data", year, "ge.json"), g); err != nil {
		return nil, err
	}
	return g, g.prepare()
}

func loadCatalog(fsys fs.FS, year, geYear string) (*Catalog, error) {
	dir := path.Join("data", year)
	cat := &Catalog{Year: year, GEYear: geYear, Programs: map[string]*Program{}}
	own, err := readGE(fsys, year)
	if err != nil {
		return nil, err
	}
	if cat.GE, err = readGE(fsys, geYear); err != nil {
		return nil, err
	}
	var detailed map[string]bool
	if cat.Courses, detailed, err = readCourses(fsys, dir); err != nil {
		return nil, err
	}
	if geYear != year { // GE areas and tags come from the GE year alone
		other, _, err := readCourses(fsys, path.Join("data", geYear))
		if err != nil {
			return nil, err
		}
		for id, c := range cat.Courses {
			c.Areas, c.Tags = nil, nil
			if o := other[id]; o != nil {
				c.Areas, c.Tags = o.Areas, o.Tags
			}
		}
		for id, o := range other {
			if cat.Courses[id] == nil {
				cat.Courses[id] = o
			}
		}
	}
	for _, c := range cat.Courses {
		for i, a := range c.Areas {
			for _, area := range cat.GE.Areas {
				if contains(area.Also, a) {
					c.Areas[i] = area.ID
				}
			}
		}
	}
	rulesDir := dir
	if now := own.CurrentCatalog; now != "" {
		rulesDir = path.Join("data", now)
		current, _, err := readCourses(fsys, rulesDir)
		if err != nil {
			return nil, err
		}
		for id, c := range cat.Courses {
			if n := current[id]; n == nil {
				c.Retired = detailed[id] // GE-only courses may still exist elsewhere in the catalog
			} else if n.Units != c.Units {
				c.NowUnits = n.Units
			}
		}
		for id, n := range current {
			if cat.Courses[id] == nil {
				n.Added, n.Areas, n.Tags = true, nil, nil
				cat.Courses[id] = n
			}
		}
	}
	for id, areas := range cat.GE.CourseAreas {
		for _, a := range areas {
			if _, ok := cat.GE.index[a]; !ok {
				return nil, fmt.Errorf("ge.json: %s has unknown area %q", id, a)
			}
		}
		if cat.Courses[id] != nil {
			cat.Courses[id].Areas = areas
		}
	}
	var pre struct{ Rules, Notes map[string]string }
	if err := readJSON(fsys, rulesDir+"/prereqs.json", &pre); err != nil {
		return nil, err
	}
	known := func(id, where string) error {
		if cat.Courses[id] == nil {
			return fmt.Errorf("%s refers to unknown course %q", where, id)
		}
		return nil
	}
	for id, rule := range pre.Rules {
		if err := known(id, "prereqs"); err != nil {
			return nil, err
		}
		cat.Courses[id].Prereqs = parsePrereqs(rule)
		for _, cl := range cat.Courses[id].Prereqs {
			for i, r := range cl.Any {
				if area, ok := strings.CutPrefix(r, "GE "); ok {
					if to := cat.GE.PrereqAreas[area]; to != "" {
						area = to
						cl.Any[i] = "GE " + area
					}
					if _, ok := cat.GE.index[area]; !ok {
						return nil, fmt.Errorf("%s: unknown GE area %q", id, area)
					}
				} else if err := known(r, id); err != nil {
					return nil, err
				}
			}
		}
	}
	for id, n := range pre.Notes {
		if err := known(id, "notes"); err != nil {
			return nil, err
		}
		cat.Courses[id].Note = n
	}
	files, err := fs.Glob(fsys, dir+"/programs/*.json")
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		p := &Program{}
		if err := readJSON(fsys, f, p); err != nil {
			return nil, err
		}
		p.Year = year
		for gi := range p.Groups {
			g := &p.Groups[gi]
			for ii := range g.Items {
				it := &g.Items[ii]
				if len(it.Options) == 0 || len(it.Options[0]) == 0 {
					return nil, fmt.Errorf("%s: empty requirement in %s", p.ID, g.ID)
				}
				if it.ID == "" {
					it.ID = it.Options[0][0]
				}
				for oi, o := range it.Options {
					var flat []string
					var blocks [][]string
					for _, b := range o {
						ids := strings.Split(b, "+")
						blocks = append(blocks, ids)
						flat = append(flat, ids...)
					}
					it.Options[oi] = flat
					it.blocks = append(it.blocks, blocks)
					for _, id := range flat {
						if err := known(id, p.ID); err != nil {
							return nil, err
						}
					}
				}
			}
			if g.Elective != nil {
				for _, id := range append(append([]string{}, g.Elective.Include...), g.Elective.PlanPrereq) {
					if id != "" {
						if err := known(id, p.ID); err != nil {
							return nil, err
						}
					}
				}
			}
		}
		cat.Programs[p.ID] = p
	}
	if len(cat.Programs) == 0 {
		return nil, fmt.Errorf("no programs")
	}
	return cat, nil
}

// readCourses merges the GE list with the fuller course list, which is
// reported separately because only it is complete for its subjects.
func readCourses(fsys fs.FS, dir string) (map[string]*Course, map[string]bool, error) {
	var ge, main []*Course
	if err := readJSON(fsys, dir+"/ge_courses.json", &ge); err != nil {
		return nil, nil, err
	}
	if err := readJSON(fsys, dir+"/courses.json", &main); err != nil {
		return nil, nil, err
	}
	out, detailed := map[string]*Course{}, map[string]bool{}
	for _, c := range ge {
		out[c.ID] = c
	}
	for _, c := range main {
		if g := out[c.ID]; g != nil {
			c.Areas, c.Tags = g.Areas, g.Tags
		}
		out[c.ID], detailed[c.ID] = c, true
	}
	return out, detailed, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (e *Elective) accepts(id string) bool {
	if contains(e.Include, id) {
		return true
	}
	n := courseNum(id)
	return subject(id) == e.Subject && n >= e.Min && n <= e.Max && !contains(e.Exclude, id)
}

func (c *Catalog) electiveIDs(e *Elective) []string {
	var out []string
	for id := range c.Courses {
		if e.accepts(id) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
