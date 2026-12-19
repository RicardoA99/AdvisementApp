package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func sample(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/dpr_sample.txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseDPR(t *testing.T) {
	cats, err := loadCatalogs(files)
	if err != nil {
		t.Fatal(err)
	}
	c := cats[catalogKey{"2024-2025", "2020-2021"}]
	d, err := parseDPR(sample(t), c)
	if err != nil {
		t.Fatal(err)
	}
	if d.MajorYear != "2024" || d.GEYear != "2020" || d.ProgramCode != "COMP SCI" || d.Earned != 25 || d.InProgress != 6 || !d.Transfer {
		t.Errorf("header: %+v", d)
	}
	if got := strings.Join(d.GEMet, " "); got != "A1 A2 A3 C3 D3" { // section E is marked NO
		t.Errorf("GE met = %q", got)
	}
	var got []string
	for _, x := range d.Courses {
		got = append(got, fmt.Sprintf("%s|%s|%s|%d|%t", x.ID, x.Grade, x.Status, x.Units, x.Transfer))
	}
	want := []string{
		"CHEM 997AP|EX|done|3|false",
		"COMP 110/L|C|done|3|true",   // lecture and lab joined; the older D is ignored
		"COMP 122/L|B+|done|4|false", // the lab is listed in another section
		"COMP 182/L|A|done|3|false",  // no lab on the report
		"COMP 1T0001|C|done|3|true",
		"COMP 282||ip|3|false",
		"COMP 380/L||ip|3|false", // the lab is still in progress
		"HIST 270|EX|done|3|false",
		"POLS 155|B|done|3|true", // listed twice, counted once
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("courses:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(d.Warnings) != 2 { // the ZZ grade and the missing lab
		t.Errorf("warnings: %q", d.Warnings)
	}
	if _, err := parseDPR("hello", c); err == nil {
		t.Error("any text was accepted")
	}
}

func TestTransferRules(t *testing.T) {
	cats, _ := loadCatalogs(files)
	c := cats[catalogKey{"2024-2025", "2020-2021"}]
	p := c.Programs["bs-computer-science"]
	req := &Request{Certified: true, GEMet: []string{"A1", "A2", "C3"}, StartTerm: "Fall 2027", MaxUnits: 15}
	req.Taken = done("MSE 302", "COMP 324")
	for i := range 9 {
		req.Taken = append(req.Taken, Taken{ID: fmt.Sprintf("XFER %d", i), Grade: "B", Status: "done", Units: 9, Transfer: true})
	}
	a, _ := runAudit(c, p, req)
	if a.EarnedUnits != 76 { // 81 transfer units capped at 70, plus 6
		t.Errorf("earned %d, want 76", a.EarnedUnits)
	}
	if f := area(a, "F"); f.Need != 3 || f.Status != "done" {
		t.Errorf("area F for a transfer student: %+v", f)
	}
	if area(a, "A1").Status != "done" || area(a, "C1").Status != "todo" {
		t.Error("certified areas are wrong")
	}
	if a.Courses["COMP 324"].State != "done" || a.Groups[2].Need != 29 {
		t.Error("the 2024 major should require COMP 324")
	}
	plan, err := buildPlan(c, p, req)
	if err != nil {
		t.Fatal(err)
	}
	for _, term := range plan.Terms {
		for _, e := range term.Entries {
			if e.Area == "A1" || e.Area == "A2" || e.Area == "C3" {
				t.Errorf("planned %s, which is already met", e.Label)
			}
		}
	}
}

// makePDF builds a small PDF with each line of text in a fixed-width font.
func makePDF(text string) []byte {
	var body strings.Builder
	body.WriteString("BT /F 6 Tf 7 TL 20 780 Td\n")
	esc := strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)")
	for _, l := range strings.Split(text, "\n") {
		fmt.Fprintf(&body, "(%s) Tj T*\n", esc.Replace(l))
	}
	body.WriteString("ET")
	objs := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Contents 5 0 R/Resources<</Font<</F 4 0 R>>>>>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Courier>>",
		fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", body.Len(), body.String())}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	var at []int
	for i, o := range objs {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj%s endobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, n := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

func TestPDFText(t *testing.T) {
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Skip("pdftotext is not installed")
	}
	cats, _ := loadCatalogs(files)
	text, err := pdfText(context.Background(), makePDF(sample(t)))
	if err != nil {
		t.Fatal(err)
	}
	d, err := parseDPR(text, cats[catalogKey{"2024-2025", "2020-2021"}])
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Courses) != 9 || len(d.GEMet) != 5 {
		t.Errorf("after the PDF round trip: %d courses, GE %v", len(d.Courses), d.GEMet)
	}
	for _, bad := range []string{"not a pdf", "%PDF-1.4 broken"} {
		if _, err := pdfText(context.Background(), []byte(bad)); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
