package main

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

// Offerings is the term history collected by tools/gen_offerings.py.
type Offerings struct {
	Checked  string              `json:"checked"`
	Subjects []string            `json:"subjects"`
	Terms    []string            `json:"terms"` // oldest first, "Fall 2023"
	Courses  map[string][]string `json:"courses"`
}

// Sequence is a fixed pair: the second course directly follows the first.
type Sequence struct {
	First       string `json:"first"`
	FirstSeason string `json:"firstSeason"`
	Then        string `json:"then"`
	ThenSeason  string `json:"thenSeason"`
	Advice      string `json:"advice"`
}

// Offered says when a course can be planned.
type Offered struct {
	Label   string `json:"label"`
	History string `json:"history,omitempty"`
	Season  string `json:"season,omitempty"` // set when only one season works
	Rare    bool   `json:"rare,omitempty"`
}

var rangeRE = regexp.MustCompile(`^(.*\d)[A-Z]-[A-Z]$`)

// ran lists the terms a catalog course appeared in. "COMP 110/L" is listed in
// class search as COMP 110, and "COMP 496A-Z" as COMP 496A, 496B and so on.
func (o *Offerings) ran(id string) map[string]bool {
	out := map[string]bool{}
	id = strings.TrimSuffix(id, "/L")
	add := func(name string) {
		for _, t := range o.Courses[name] {
			out[t] = true
		}
	}
	if m := rangeRE.FindStringSubmatch(id); m != nil {
		for c := 'A'; c <= 'Z'; c++ {
			add(m[1] + string(c))
		}
	}
	add(id)
	return out
}

func (o *Offerings) describe(id string) *Offered {
	if !contains(o.Subjects, subject(id)) {
		return nil
	}
	ran := o.ran(id)
	count, total, lastRan := map[string]int{}, map[string]int{}, map[string]bool{}
	last := ""
	for _, t := range o.Terms {
		season, _, _ := strings.Cut(t, " ")
		total[season]++
		lastRan[season] = ran[t]
		if ran[t] {
			count[season]++
			last = t
		}
	}
	f, s := count["Fall"], count["Spring"]
	out := &Offered{History: fmt.Sprintf("Ran in %d of %d falls and %d of %d springs, %s to %s.",
		f, total["Fall"], s, total["Spring"], o.Terms[0], o.Terms[len(o.Terms)-1])}
	// A season counts if the course ran in half of them or in the latest one.
	usual := func(season string) bool { return count[season]*2 >= total[season] || lastRan[season] }
	switch {
	case f+s == 0:
		out.Label, out.Rare = "Not offered recently", true
	case f == total["Fall"] && s == total["Spring"]:
		out.Label = "Every fall and spring"
	case usual("Fall") && usual("Spring"):
		out.Label = "Usually fall and spring"
	case usual("Fall"):
		out.Label, out.Season = "Usually fall only", "Fall"
	case usual("Spring"):
		out.Label, out.Season = "Usually spring only", "Spring"
	default:
		out.Label, out.Rare = "Rarely offered, last in "+last, true
	}
	return out
}

func (c *Catalog) addOfferings(fsys fs.FS) error {
	c.Offerings = &Offerings{}
	if err := readJSON(fsys, "data/offerings.json", c.Offerings); err != nil {
		return err
	}
	if len(c.Offerings.Terms) == 0 {
		return fmt.Errorf("offerings.json has no terms")
	}
	if err := readJSON(fsys, "data/sequences.json", &c.Sequences); err != nil {
		return err
	}
	for id, course := range c.Courses {
		course.Offered = c.Offerings.describe(id)
	}
	for _, q := range c.Sequences {
		for id, season := range map[string]string{q.First: q.FirstSeason, q.Then: q.ThenSeason} {
			course := c.Courses[id]
			if course == nil || season != "Fall" && season != "Spring" {
				return fmt.Errorf("sequences.json: bad entry for %q", id)
			}
			if course.Offered == nil {
				course.Offered = &Offered{}
			}
			course.Offered.Label, course.Offered.Season, course.Offered.Rare = season+" only", season, false
		}
	}
	return nil
}
