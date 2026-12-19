package main

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func setup(t *testing.T) (*Catalog, *Program) { return setupYear(t, "2026-2027") }

func setupYear(t *testing.T, year string) (*Catalog, *Program) {
	t.Helper()
	cats, err := loadCatalogs(files)
	if err != nil {
		t.Fatal(err)
	}
	c := cats[catalogKey{year, year}]
	return c, c.Programs["bs-computer-science"]
}

func done(ids ...string) (out []Taken) {
	for _, id := range ids {
		out = append(out, Taken{ID: id, Status: "done"})
	}
	return
}

func area(a *Audit, name string) AreaResult {
	for _, g := range append(append([]AreaResult{}, a.GE...), a.Checks...) {
		if g.Area == name {
			return g
		}
	}
	return AreaResult{}
}

var allMajor = []string{"COMP 110/L", "COMP 122/L", "COMP 182/L", "COMP 222", "COMP 256/L", "COMP 282", "MATH 150A", "MATH 150B",
	"MATH 262", "PHIL 230", "BIOL 106", "BIOL 106L", "GEOG 101", "GEOG 102", "COMP 310", "COMP 322/L", "COMP 324", "COMP 333",
	"COMP 380/L", "COMP 482", "COMP 490/L", "COMP 491/L", "MATH 340", "COMP 440", "COMP 484/L", "COMP 485", "COMP 582", "COMP 587"}

func TestCatalogTotals(t *testing.T) {
	c, p := setup(t)
	a, _ := runAudit(c, p, &Request{})
	want := map[string]int{"lower": 38, "science": 8, "upper": 29, "electives": 15} // catalog: 38-40, 8-9, 29, 15
	for _, g := range a.Groups {
		if g.Need != want[g.ID] {
			t.Errorf("%s needs %d, want %d", g.ID, g.Need, want[g.ID])
		}
	}
	ge := 0
	for _, g := range a.GE {
		if g.Area != "AH" && g.Area != "LL" {
			ge += g.Need
		}
	}
	if ge != 43 {
		t.Errorf("GE adds up to %d units, want 43", ge)
	}
}

// The catalog says the major covers 16 GE units plus Lifelong Learning.
func TestMajorCoversGE(t *testing.T) {
	c, p := setup(t)
	a, _ := runAudit(c, p, &Request{Taken: done(allMajor...)})
	for _, g := range a.Groups {
		if g.Status != "done" {
			t.Errorf("group %s is %s", g.ID, g.Status)
		}
	}
	ge := 0
	for _, g := range a.GE {
		if g.Area != "LL" {
			ge += g.Have
		}
	}
	if ge != 16 || area(a, "LL").Status != "done" {
		t.Errorf("major covers %d GE units, LL %s", ge, area(a, "LL").Status)
	}
	if a.EarnedUnits != 90 {
		t.Errorf("major units = %d, want 90 (catalog: 90-93)", a.EarnedUnits)
	}
}

func TestGrades(t *testing.T) {
	c, p := setup(t)
	a, _ := runAudit(c, p, &Request{Taken: []Taken{
		{ID: "COMP 110/L", Grade: "D", Status: "done"}, {ID: "MATH 150A", Grade: "B", Status: "done"},
		{ID: "MATH 150B", Grade: "C-", Status: "done"}, {ID: "COMP 282", Grade: "F", Status: "done"}}})
	if a.Courses["COMP 110/L"].State != "available" || a.Courses["COMP 182/L"].State != "locked" {
		t.Error("a D in COMP 110/L should not count")
	}
	if a.Courses["MATH 150B"].State != "done" || a.Courses["MATH 262"].State != "locked" {
		t.Error("C- passes MATH 150B for the major but does not open MATH 262, which needs C")
	}
	if a.EarnedUnits != 14 { // the D earns units, the F does not
		t.Errorf("earned %d", a.EarnedUnits)
	}
	if len(a.Warnings) != 2 {
		t.Errorf("warnings: %v", a.Warnings)
	}
}

func TestSharedScienceCourseCountsOnce(t *testing.T) {
	c, p := setup(t)
	a, _ := runAudit(c, p, &Request{Taken: done("GEOL 110", "GEOL 112")})
	n := 0
	for _, it := range a.Groups[1].Items {
		if it.Status == "done" {
			n++
		}
	}
	if n != 1 || area(a, "5A").Have+area(a, "5B").Have != 3 {
		t.Errorf("GEOL filled %d items, 5A+5B = %d", n, area(a, "5A").Have+area(a, "5B").Have)
	}
}

func TestGEAssignment(t *testing.T) {
	c, p := setup(t)
	// GWS 351 is in 3B, 4 and F. AIS 318 is in 3B and F. All three must find a place.
	a, _ := runAudit(c, p, &Request{Taken: done("GWS 351", "AIS 318", "GWS 100")})
	if got := area(a, "3B").Have + area(a, "F").Have + area(a, "4").Have; got != 9 {
		t.Errorf("placed %d units, want 9", got)
	}
	if area(a, "UD").Have != 6 {
		t.Errorf("upper division = %d, want 6", area(a, "UD").Have)
	}
	// Two upper division Area 4 courses give only 3 upper division units.
	a, _ = runAudit(c, p, &Request{Taken: done("PSY 312", "PSY 352")})
	if area(a, "4").Have != 6 || area(a, "UD").Have != 3 {
		t.Errorf("area 4 = %d, UD = %d", area(a, "4").Have, area(a, "UD").Have)
	}
}

func TestElectiveRules(t *testing.T) {
	c, p := setup(t)
	fresh, _ := runAudit(c, p, &Request{})
	for _, id := range c.electiveIDs(p.Groups[3].Elective) {
		if fresh.Courses[id].State == "available" {
			t.Errorf("a new student is told they can take %s", id)
		}
	}
	a, _ := runAudit(c, p, &Request{Taken: done("COMP 482", "COMP 492", "COMP 494A-C", "COMP 502", "COMP 505", "MATH 481A", "COMP 440")})
	if a.Groups[3].Done != 6 {
		t.Errorf("electives = %v", a.Groups[3])
	}
}

// checkPlan verifies a plan on its own, without the planner's bookkeeping.
func checkPlan(t *testing.T, c *Catalog, p *Program, req *Request, plan *Plan) {
	t.Helper()
	ids, areas, units := map[string]bool{}, map[string]int{}, 0
	for _, x := range req.Taken {
		ids[x.ID] = true
		if x.Units > 0 {
			units += x.Units // taken at today's units, which can differ from an older catalog
		} else {
			units += c.Courses[x.ID].Units
		}
		for _, a := range c.Courses[x.ID].Areas {
			areas[a] += c.Courses[x.ID].Units
		}
	}
	if req.CalcReady {
		ids["MATH 102"], ids["MATH 105"] = true, true
	}
	seen := map[string]bool{}
	when := map[string]int{}
	for ti, term := range plan.Terms {
		sum := 0
		for _, e := range term.Entries {
			sum += e.Units
			for _, id := range e.Courses {
				when[id] = ti
				if o := c.Courses[id].Offered; o != nil && o.Season != "" && !strings.HasPrefix(term.Name, o.Season) {
					t.Errorf("%s planned in %s but runs in %s", id, term.Name, o.Season)
				}
				if c.Courses[id].Retired {
					t.Errorf("%s is no longer offered but was planned", id)
				}
			}
			if strings.HasPrefix(e.Label, "Upper division") && units < 60 {
				t.Errorf("%s: %s at %d units", term.Name, e.Label, units)
			}
			for _, id := range e.Courses {
				if seen[id] {
					t.Errorf("%s planned twice", id)
				}
				seen[id] = true
				for _, cl := range c.Courses[id].Prereqs {
					ok := false
					for _, r := range cl.Any {
						a, isGE := strings.CutPrefix(r, "GE ")
						ok = ok || ids[r] || isGE && areas[a] >= 3
					}
					if !ok {
						t.Errorf("%s: %s is missing %s", term.Name, id, c.clauseText(cl))
					}
				}
			}
		}
		if sum != term.Units || sum > req.MaxUnits {
			t.Errorf("%s has %d units (reported %d, limit %d)", term.Name, sum, term.Units, req.MaxUnits)
		}
		units += sum
		for _, e := range term.Entries {
			areas[e.Area] += e.Units
			for _, id := range e.Courses {
				ids[id] = true
			}
		}
	}
	first, hasFirst := when["COMP 490/L"]
	second, hasSecond := when["COMP 491/L"]
	if hasFirst && !strings.HasPrefix(plan.Terms[first].Name, "Fall") {
		t.Errorf("COMP 490/L is in %s", plan.Terms[first].Name)
	}
	if hasSecond && !strings.HasPrefix(plan.Terms[second].Name, "Spring") {
		t.Errorf("COMP 491/L is in %s", plan.Terms[second].Name)
	}
	if hasFirst && hasSecond && second != first+1 {
		t.Errorf("COMP 490/L is in term %d and 491/L in term %d", first, second)
	}
	if units < p.TotalUnits {
		t.Errorf("plan ends at %d units", units)
	}
	for _, id := range []string{"COMP 491/L", "COMP 310", "COMP 322/L", "MATH 340"} {
		if !ids[id] {
			t.Errorf("%s never planned", id)
		}
	}
}

func TestPlans(t *testing.T) {
	cases := []struct {
		name  string
		req   Request
		terms int // 0 means any
	}{
		{"first-year like the official road map", Request{CalcReady: true, MaxUnits: 17}, 8},
		{"needs pre-calculus", Request{MaxUnits: 15}, 0},
		{"part time", Request{CalcReady: true, MaxUnits: 6}, 0},
		{"slow intro track", Request{CalcReady: true, MaxUnits: 15, Choices: map[string]int{"intro": 1}}, 0},
		{"only GE left", Request{MaxUnits: 15, Taken: done(allMajor...)}, 2},
		{"mid degree", Request{MaxUnits: 15, Taken: done("COMP 110/L", "MATH 150A", "ENGL 115", "PHIL 230", "COMP 182/L")}, 0},
	}
	for _, year := range []string{"2026-2027", "2024-2025", "2020-2021"} {
		c, p := setupYear(t, year)
		for _, tc := range cases {
			if year == "2020-2021" && strings.Contains(tc.name, "slow intro") {
				continue
			}
			if year == "2020-2021" && tc.name == "only GE left" {
				// 2020 also requires the second half of a science sequence.
				tc.req.Taken = append(tc.req.Taken, done("BIOL 107", "BIOL 107L")...)
			}
			t.Run(year+" "+tc.name, func(t *testing.T) {
				tc.req.StartTerm = "Fall 2027"
				plan, err := buildPlan(c, p, &tc.req)
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range plan.Terms {
					var l []string
					for _, e := range x.Entries {
						l = append(l, e.Label)
					}
					t.Log(x.Name, x.Units, strings.Join(l, ", "))
				}
				checkPlan(t, c, p, &tc.req, plan)
				if tc.terms > 0 && len(plan.Terms) != tc.terms {
					t.Errorf("%d terms, want %d", len(plan.Terms), tc.terms)
				}
			})
		}
	}
}

// Every GE course at once is the worst case for the assignment search.
func TestHugeInput(t *testing.T) {
	c, p := setup(t)
	var ids []string
	for id, x := range c.Courses {
		if len(x.Areas) > 0 && len(ids) < 150 {
			ids = append(ids, id)
		}
	}
	start := time.Now()
	runAudit(c, p, &Request{Taken: done(ids...)})
	d := time.Since(start)
	t.Log("worst case took", d)
	if d > 2*time.Second {
		t.Errorf("too slow: %v", d)
	}
}

func TestHTTP(t *testing.T) {
	h, err := newHandler()
	if err != nil {
		t.Fatal(err)
	}
	body := `{"year":"2026-2027","program":"bs-computer-science","startTerm":"Fall 2027","maxUnits":15,"calcReady":true}`
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"GET", "/", "", 200}, {"GET", "/app.js", "", 200}, {"GET", "/style.css", "", 200}, {"GET", "/healthz", "", 200},
		{"GET", "/api/programs", "", 200}, {"GET", "/api/programs/2026-2027/bs-computer-science", "", 200},
		{"GET", "/api/programs/1999/x", "", 404}, {"GET", "/data/2026-2027/courses.json", "", 404},
		{"POST", "/api/audit", body, 200}, {"POST", "/api/plan", body, 200}, {"POST", "/api/audit", "{", 400},
		{"POST", "/api/audit", `{"year":"` + strings.Repeat("x", 70<<10) + `"}`, 400},
		{"POST", "/api/plan", strings.Replace(body, "Fall 2027", "Never", 1), 422},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if w.Code != tc.code {
			t.Errorf("%s %s = %d, want %d: %.200s", tc.method, tc.path, w.Code, tc.code, w.Body)
		}
	}
}

// The 2020-2021 major as a student would have finished it under that catalog.
var major2020 = []string{"COMP 110/L", "COMP 122/L", "COMP 182/L", "COMP 222", "COMP 256/L", "COMP 282", "MATH 150A", "MATH 150B",
	"MATH 262", "PHIL 230", "BIOL 106", "BIOL 106L", "BIOL 107", "BIOL 107L", "GEOG 101", "GEOG 102", "COMP 310", "COMP 322/L",
	"COMP 333", "COMP 380/L", "COMP 482", "COMP 490/L", "COMP 491L", "MATH 341", "COMP 424", "COMP 429", "COMP 440", "COMP 469", "COMP 485"}

func Test2020Totals(t *testing.T) {
	c, p := setupYear(t, "2020-2021")
	ge := 0
	for _, a := range c.GE.Areas {
		if !a.Overlay {
			ge += a.Need
		}
	}
	if ge != 48 {
		t.Errorf("GE adds up to %d, want 48", ge)
	}
	a, _ := runAudit(c, p, &Request{Taken: done(major2020...)})
	want := map[string]int{"lower": 36, "science": 12, "upper": 24, "electives": 15}
	for _, g := range a.Groups {
		if g.Need != want[g.ID] || g.Status != "done" {
			t.Errorf("%s: %d units, %s; want %d, done", g.ID, g.Need, g.Status, want[g.ID])
		}
	}
	if a.EarnedUnits != 87 {
		t.Errorf("major = %d units, want 87 (catalog: 87-89)", a.EarnedUnits)
	}
	covered := 0
	for _, g := range a.GE {
		if g.Area != "B3" {
			covered += g.Have
		}
	}
	if covered != 18 {
		t.Errorf("major covers %d GE units, catalog says 18", covered)
	}
}

func Test2020Rules(t *testing.T) {
	c, p := setupYear(t, "2020-2021")
	// A course cannot be both the sequence and the extra science.
	a, _ := runAudit(c, p, &Request{Taken: done("PHYS 220A", "PHYS 220AL", "PHYS 220B", "PHYS 220BL")})
	if it := a.Groups[1].Items; it[0].Status != "done" || it[1].Status == "done" {
		t.Errorf("science: %+v", it)
	}
	// 2020 credit stays valid; what is left uses today's units and rules.
	if a.Courses["COMP 424"].State != "retired" || c.Courses["COMP 490/L"].NowUnits != 3 || c.Courses["COMP 490/L"].Units != 4 {
		t.Error("retired or changed courses are wrong")
	}
	for _, x := range a.Checks {
		if x.Area == "ES" {
			t.Error("the 2020 pattern has no Ethnic Studies requirement")
		}
	}
	// Units from a student record win.
	a, _ = runAudit(c, p, &Request{Taken: []Taken{{ID: "COMP 122/L", Grade: "B", Status: "done", Units: 4}}})
	if a.EarnedUnits != 4 {
		t.Errorf("earned %d, want the 4 on the record", a.EarnedUnits)
	}
}

func TestSameAnswerEveryTime(t *testing.T) {
	c, p := setupYear(t, "2020-2021")
	req := &Request{Taken: done("HIST 270", "HIST 271", "MATH 140", "MATH 150A", "SPAN 101", "SPAN 102", "MSE 302", "AIS 318")}
	first, _ := runAudit(c, p, req)
	for range 30 {
		a, _ := runAudit(c, p, req)
		if !reflect.DeepEqual(a.GE, first.GE) {
			t.Fatalf("GE changed between runs:\n%v\n%v", first.GE, a.GE)
		}
	}
}

// Every unit limit, both start seasons and every catalog year must give a valid plan.
func TestPlanSweep(t *testing.T) {
	for _, year := range []string{"2026-2027", "2024-2025", "2020-2021"} {
		c, p := setupYear(t, year)
		for _, start := range []string{"Fall 2027", "Spring 2027"} {
			for limit := 6; limit <= 21; limit++ {
				for n := 0; n <= len(allMajor); n += 4 {
					req := &Request{CalcReady: n%8 == 0, StartTerm: start, MaxUnits: limit, Taken: done(allMajor[:n]...)}
					plan, err := buildPlan(c, p, req)
					if err != nil {
						t.Fatalf("%s %s limit %d, %d taken: %v", year, start, limit, n, err)
					}
					checkPlan(t, c, p, req, plan)
					if t.Failed() {
						t.Fatalf("above: %s %s limit %d, %d taken", year, start, limit, n)
					}
				}
			}
		}
	}
}

func TestSeniorProjectPair(t *testing.T) {
	c, p := setup(t)
	var taken []string
	for _, id := range allMajor {
		if id != "COMP 490/L" && id != "COMP 491/L" {
			taken = append(taken, id)
		}
	}
	find := func(start string, ids []string) map[string]string {
		plan, err := buildPlan(c, p, &Request{StartTerm: start, MaxUnits: 15, Taken: done(ids...)})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, term := range plan.Terms {
			for _, e := range term.Entries {
				for _, id := range e.Courses {
					out[id] = term.Name
				}
			}
		}
		return out
	}
	// Ready in spring: 490 has to wait for fall.
	if got := find("Spring 2027", taken); got["COMP 490/L"] != "Fall 2027" || got["COMP 491/L"] != "Spring 2028" {
		t.Errorf("starting in spring: %v", got)
	}
	if got := find("Fall 2027", append(taken, "COMP 490/L")); got["COMP 491/L"] != "Spring 2028" {
		t.Errorf("only 491 left: %v", got)
	}
}

func TestOfferings(t *testing.T) {
	o := &Offerings{Subjects: []string{"X"}, Terms: []string{"Fall 2025", "Spring 2026", "Fall 2026", "Spring 2027"},
		Courses: map[string][]string{"X 100": {"Fall 2025", "Fall 2026"}, "X 200": {"Fall 2025", "Spring 2026", "Fall 2026", "Spring 2027"}, "X 400B": {"Spring 2027"}}}
	for id, want := range map[string]string{"X 100/L": "Usually fall only", "X 200": "Every fall and spring", "X 300": "Not offered recently", "X 400A-Z": "Usually spring only"} {
		if got := o.describe(id); got == nil || got.Label != want {
			t.Errorf("%s: %+v, want %s", id, got, want)
		}
	}
	if o.describe("Y 100") != nil {
		t.Error("a subject that was never searched should have no label")
	}
}
