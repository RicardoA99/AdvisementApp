package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// DPR is what could be read from a Degree Progress Report.
type DPR struct {
	ProgramCode string      `json:"programCode"`
	MajorYear   string      `json:"majorYear"` // "2024"
	GEYear      string      `json:"geYear"`
	Earned      float64     `json:"earned"` // as printed on the report
	InProgress  float64     `json:"inProgress"`
	Transfer    bool        `json:"transfer"` // GE certified by a transfer school
	GEMet       []string    `json:"geMet"`    // GE areas the report marks OK
	Courses     []DPRCourse `json:"courses"`
	Sections    []DPRStatus `json:"sections"`
	Warnings    []string    `json:"warnings"`
}

type DPRCourse struct {
	Taken
	Title string `json:"title"`
}

type DPRStatus struct {
	Status string `json:"status"`
	Text   string `json:"text"`
}

var (
	dprRow     = regexp.MustCompile(`^\s*(\d\d)(WI|SP|SU|FA)\s+([A-Z]{2,5})\s+(\d[0-9A-Z]*)\s+(\d+\.\d+)\s+([A-Z]{1,2}[+-]?)(?:\s+>\w+)?\s+(\S.*)$`)
	dprOrigin  = regexp.MustCompile(`^\s+[A-Z]{2,6}:\s+[A-Z]`)
	dprStatus  = regexp.MustCompile(`^(OK|NO|IP)\s{2,}(\S.*)$`)
	dprMajorYr = regexp.MustCompile(`(?m)\bCATALOG YEAR:\s*(\d{4})`)
	dprGEYr    = regexp.MustCompile(`(\d{4}) GE CATALOG YEAR`)
	dprProgram = regexp.MustCompile(`PROGRAM CODE:\s*(\S+(?: \S+)*)`)
	dprEarned  = regexp.MustCompile(`(?m)^\s*(?:(?:OK|NO|IP)\s+)?EARNED:\s*([\d.]+) UNITS`)
	dprIP      = regexp.MustCompile(`(?m)^\s*IN-PROGRESS\s+([\d.]+) UNITS`)
	dprSection = regexp.MustCompile(`^(TRANSFER |CSUN )?SECTION ([A-F])(\d?)\b`)
)

func firstMatch(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

var termOrder = map[string]int{"WI": 0, "SP": 1, "SU": 2, "FA": 3}

// parseDPR reads the text of a report. Course names are matched to cat.
func parseDPR(text string, cat *Catalog) (*DPR, error) {
	d := &DPR{GEMet: []string{}, Courses: []DPRCourse{}, Sections: []DPRStatus{}, Warnings: []string{}}
	if !strings.Contains(text, "DEGREE PROGRESS REPORT") {
		return nil, errors.New("This does not look like a CSUN Degree Progress Report.")
	}
	d.MajorYear, d.GEYear = firstMatch(dprMajorYr, text), firstMatch(dprGEYr, text)
	d.ProgramCode = firstMatch(dprProgram, text)
	d.Earned, _ = strconv.ParseFloat(firstMatch(dprEarned, text), 64)
	d.InProgress, _ = strconv.ParseFloat(firstMatch(dprIP, text), 64)

	type row struct {
		subj, num string
		units     float64
		DPRCourse
		when int
	}
	var rows []row
	seen := map[string]bool{}
	last := -1 // row that a following origin line belongs to
	for _, line := range strings.Split(strings.ReplaceAll(text, "\f", "\n"), "\n") {
		line = strings.TrimRight(line, " \r")
		if m := dprStatus.FindStringSubmatch(line); m != nil {
			last = -1
			d.Sections = append(d.Sections, DPRStatus{m[1], strings.Join(strings.Fields(m[2]), " ")})
			if s := dprSection.FindStringSubmatch(m[2]); s != nil {
				d.Transfer = d.Transfer || s[1] == "TRANSFER "
				if m[1] == "OK" {
					d.GEMet = append(d.GEMet, cat.GE.sectionAreas(s[2]+s[3])...)
				}
			}
			continue
		}
		m := dprRow.FindStringSubmatch(line)
		if m == nil {
			if last >= 0 && dprOrigin.MatchString(line) {
				rows[last].Transfer = true
			}
			if strings.TrimSpace(line) != "" {
				last = -1
			}
			continue
		}
		last = -1
		units, _ := strconv.ParseFloat(m[5], 64)
		grade := m[6]
		key := m[1] + m[2] + m[3] + m[4]
		if units == 0 || seen[key] { // no credit, or listed under another requirement too
			continue
		}
		if _, ok := gradeRank[grade]; !ok && grade != "IP" && grade != "PC" {
			d.Warnings = append(d.Warnings, fmt.Sprintf("%s %s has a grade of %s, which is not recognized, so it was skipped.", m[3], m[4], grade))
			continue
		}
		seen[key] = true
		r := row{subj: m[3], num: m[4], units: units}
		r.Title, r.Term = m[7], m[1]+m[2]
		yr, _ := strconv.Atoi(m[1])
		r.when = yr*4 + termOrder[m[2]]
		r.Status, r.Grade = "done", grade
		if grade == "IP" || grade == "PC" {
			r.Status, r.Grade = "ip", ""
		}
		rows = append(rows, r)
		last = len(rows) - 1
	}
	if len(rows) == 0 {
		return nil, errors.New("No courses were found in this report.")
	}

	// Keep one attempt per course: a finished one, then the latest.
	best := map[string]row{}
	for _, r := range rows {
		id := r.subj + " " + r.num
		if base := strings.TrimSuffix(r.num, "AP"); base != r.num && cat.resolve(r.subj+" "+base) != "" {
			id = r.subj + " " + base
		}
		r.ID = id
		if old, ok := best[id]; !ok || old.Status == "ip" && r.Status == "done" || old.Status == r.Status && r.when > old.when {
			best[id] = r
		}
	}
	// Join lecture and lab lines, such as COMP 122 and COMP 122L, into COMP 122/L.
	for id, lec := range best {
		joined := id + "/L"
		if cat.Courses[id] != nil || cat.Courses[joined] == nil {
			continue
		}
		delete(best, id)
		if lab, ok := best[id+"L"]; ok {
			delete(best, id+"L")
			lec.units += lab.units
			if lab.Status == "ip" {
				lec.Status, lec.Grade = "ip", ""
			} else if lec.Status == "done" && gradeRank[lab.Grade] < gradeRank[lec.Grade] {
				lec.Grade = lab.Grade
			}
		} else {
			d.Warnings = append(d.Warnings, fmt.Sprintf("%s is on the report without its lab. Check that %s is right.", id, joined))
		}
		lec.ID = joined
		best[joined] = lec
	}
	for _, r := range best {
		r.Units = int(r.units + 0.5)
		d.Courses = append(d.Courses, r.DPRCourse)
	}
	sort.Slice(d.Courses, func(i, j int) bool { return d.Courses[i].ID < d.Courses[j].ID })
	if d.MajorYear == "" {
		d.Warnings = append(d.Warnings, "The catalog year was not found. Choose it yourself.")
	}
	return d, nil
}

// resolve finds the catalog name for a course, allowing for joined labs.
func (c *Catalog) resolve(id string) string {
	for _, x := range []string{id, id + "/L"} {
		if c.Courses[x] != nil {
			return x
		}
	}
	return ""
}

const maxPDF = 5 << 20

var pdfSlots = make(chan struct{}, 2) // conversions allowed at once

// pdfText converts a PDF in memory. Nothing is written to disk.
func pdfText(ctx context.Context, pdf []byte) (string, error) {
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return "", errors.New("That file is not a PDF.")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	select {
	case pdfSlots <- struct{}{}:
		defer func() { <-pdfSlots }()
	case <-ctx.Done():
		return "", errors.New("The server is busy. Try again.")
	}
	var out limitedBuffer
	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-l", "40", "-", "-")
	cmd.Stdin, cmd.Stdout = bytes.NewReader(pdf), &out
	if err := cmd.Run(); err != nil {
		return "", errors.New("That PDF could not be read. Save the report again as a PDF and retry.")
	}
	if len(bytes.TrimSpace(out.b)) == 0 {
		return "", errors.New("That PDF has no text in it. It may be a scan or a picture.")
	}
	return string(out.b), nil
}

type limitedBuffer struct{ b []byte }

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if len(l.b)+len(p) > 2<<20 {
		return 0, errors.New("too much text")
	}
	l.b = append(l.b, p...)
	return len(p), nil
}

// sectionAreas expands a report heading such as "A" to the areas it covers.
// Upper division, history and government have headings of their own.
func (g *GE) sectionAreas(section string) []string {
	var out []string
	for _, a := range g.Areas {
		own := a.ID == "C3" || a.ID == "D3"
		if a.ID == section || len(section) == 1 && strings.HasPrefix(a.ID, section) && !a.Upper && !own {
			out = append(out, a.ID)
		}
	}
	return out
}
