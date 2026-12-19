// CSUN advisement service: one program serving the JSON API and the web pages.
package main

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"sort"
	"time"
)

//go:embed data web
var files embed.FS

type server struct {
	catalogs map[catalogKey]*Catalog
	sections *SectionData
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print("write response: ", err)
	}
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *server) find(year, geYear, program string) (*Catalog, *Program) {
	if geYear == "" {
		geYear = year
	}
	if c := s.catalogs[catalogKey{year, geYear}]; c != nil && c.Programs[program] != nil {
		return c, c.Programs[program]
	}
	return nil, nil
}

func (s *server) programs(w http.ResponseWriter, _ *http.Request) {
	type row struct {
		Year    string `json:"year"`
		ID      string `json:"id"`
		Name    string `json:"name"`
		College string `json:"college"`
	}
	out := []row{}
	for k, c := range s.catalogs {
		if k.major != k.ge {
			continue
		}
		for _, p := range c.Programs {
			out = append(out, row{k.major, p.ID, p.Name, p.College})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Year != out[j].Year {
			return out[i].Year > out[j].Year
		}
		return out[i].Name < out[j].Name
	})
	writeJSON(w, 200, out)
}

func (s *server) program(w http.ResponseWriter, r *http.Request) {
	c, p := s.find(r.PathValue("year"), r.URL.Query().Get("ge"), r.PathValue("id"))
	if p == nil {
		fail(w, 404, "That program is not available.")
		return
	}
	electives := []string{}
	for _, g := range p.Groups {
		if g.Elective != nil {
			electives = append(electives, c.electiveIDs(g.Elective)...)
		}
	}
	writeJSON(w, 200, map[string]any{"program": p, "courses": c.Courses, "electives": electives, "ge": c.GE.Name,
		"offerings": map[string]string{"checked": c.Offerings.Checked, "from": c.Offerings.Terms[0], "to": c.Offerings.Terms[len(c.Offerings.Terms)-1]}})
}

// decode reads a student's course list. It is used for the reply and never stored or logged.
func (s *server) decode(w http.ResponseWriter, r *http.Request) (*Catalog, *Program, *Request) {
	var req Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		fail(w, 400, "The request could not be read.")
		return nil, nil, nil
	}
	if len(req.Taken) > 150 || len(req.Timetable.Marks) > 300 || req.First != nil && len(req.First.Courses) > 20 {
		fail(w, 400, "Too many courses.")
		return nil, nil, nil
	}
	c, p := s.find(req.Year, req.GEYear, req.Program)
	if p == nil {
		fail(w, 404, "That program is not available.")
		return nil, nil, nil
	}
	return c, p, &req
}

func (s *server) audit(w http.ResponseWriter, r *http.Request) {
	if c, p, req := s.decode(w, r); p != nil {
		a, _ := runAudit(c, p, req)
		writeJSON(w, 200, a)
	}
}

func (s *server) plan(w http.ResponseWriter, r *http.Request) {
	if c, p, req := s.decode(w, r); p != nil {
		plan, err := buildPlan(c, p, req)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		writeJSON(w, 200, plan)
	}
}

// nearestYear picks the catalog for a report year: that year, else the latest
// earlier one, else the oldest there is.
func (s *server) nearestYear(start string) (year string, exact bool) {
	years := []string{}
	for k := range s.catalogs {
		if k.major == k.ge {
			years = append(years, k.major)
		}
	}
	sort.Strings(years)
	if start == "" {
		return years[len(years)-1], false
	}
	year = years[0]
	for _, y := range years {
		if y[:4] <= start {
			year = y
		}
	}
	return year, year[:4] == start
}

// dpr reads an uploaded report. It is converted in memory and then forgotten.
func (s *server) dpr(w http.ResponseWriter, r *http.Request) {
	pdf, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPDF))
	if err != nil {
		fail(w, 413, "That file is too large. The limit is 5 MB.")
		return
	}
	text, err := pdfText(r.Context(), pdf)
	if err != nil {
		fail(w, 422, err.Error())
		return
	}
	major, majorExact := s.nearestYear(firstMatch(dprMajorYr, text))
	geStart := firstMatch(dprGEYr, text)
	ge, geExact := major, majorExact
	if geStart != "" {
		ge, geExact = s.nearestYear(geStart)
	}
	c := s.catalogs[catalogKey{major, ge}]
	d, err := parseDPR(text, c)
	if err != nil {
		fail(w, 422, err.Error())
		return
	}
	if !majorExact || !geExact {
		d.Warnings = append(d.Warnings, "This app does not have every catalog year on your report, so it uses the closest one: major "+major+", GE "+ge+".")
	}
	program := ""
	for id, p := range c.Programs {
		if p.DPRCode != "" && p.DPRCode == d.ProgramCode {
			program = id
		}
	}
	if program == "" {
		d.Warnings = append(d.Warnings, "Your major is not in this app yet. Your courses are shown against the program you have selected.")
	}
	writeJSON(w, 200, map[string]any{"report": d, "year": major, "geYear": ge, "program": program})
}

func (s *server) timetable(w http.ResponseWriter, r *http.Request) {
	if c, p, req := s.decode(w, r); p != nil {
		t, err := buildTimetables(c, p, req, s.sections)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		writeJSON(w, 200, t)
	}
}

// sectionList returns every course this term, or the sections of ?course=.
func (s *server) sectionList(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("course")
	if id == "" {
		writeJSON(w, 200, map[string]any{"term": s.sections.Term, "checked": s.sections.Checked, "courses": s.sections.index})
		return
	}
	opts := s.sections.options(id)
	if len(opts) == 0 {
		fail(w, 404, id+" has no sections in "+s.sections.Term+".")
		return
	}
	writeJSON(w, 200, opts)
}

func newHandler() (http.Handler, error) {
	cats, err := loadCatalogs(files)
	if err != nil {
		return nil, err
	}
	web, err := fs.Sub(files, "web")
	if err != nil {
		return nil, err
	}
	sections, err := loadSections(files, cats)
	if err != nil {
		return nil, err
	}
	s := &server{cats, sections}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/programs", s.programs)
	mux.HandleFunc("GET /api/programs/{year}/{id}", s.program)
	mux.HandleFunc("POST /api/audit", s.audit)
	mux.HandleFunc("POST /api/plan", s.plan)
	mux.HandleFunc("POST /api/dpr", s.dpr)
	mux.HandleFunc("POST /api/timetable", s.timetable)
	mux.HandleFunc("GET /api/sections", s.sectionList)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.Handle("GET /", http.FileServerFS(web))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-cache")
		mux.ServeHTTP(w, r)
	}), nil
}

func main() {
	h, err := newHandler()
	if err != nil {
		log.Fatal(err)
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: h,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: time.Minute}
	log.Print("advisement service on ", srv.Addr)
	log.Fatal(srv.ListenAndServe())
}
