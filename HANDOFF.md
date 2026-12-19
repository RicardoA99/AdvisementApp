# Handoff: CSUN Degree Advisor

Last updated 2026-12-18. `README.md` explains the code and data in more detail. This file covers where things
stand, the decisions behind them, and what to do next.

## Where things stand

- This is a class assignment. Nothing is turned in; the instructor looks at it running here.
- Live at http://advise.riftbound.gg. The name is only in our own DNS, so it works only on computers using that DNS.
- Covers the Computer Science B.S. for catalog years 2026-2027, 2024-2025 and 2020-2021. The major year and GE year
  can differ, because one student can have both.
- All Go tests and browser checks passed on the version that was deployed.

## What it does

1. **Progress, My courses, Course map:** what is done, in progress and open, from courses typed in or an uploaded DPR.
2. **Spring 2027 schedule:** conflict-free options from real class times. Lock courses or sections, set hours and days
   off, and mark sections full or waitlisted.
3. **Semester plan:** every remaining term. "Use in my semester plan" on a schedule makes it the first term.

## How it runs

- One Go program, `/usr/local/bin/assignmentapp`, run by the systemd service `assignmentapp` on 127.0.0.1:8080. It
  starts at boot. Data and web pages are built into it, so any change needs a rebuild and a deploy.
- Apache sends `advise.riftbound.gg` to it. Zen Cart is the default site in `/var/www/html`; leave it alone.
- BIND zone file: `/var/cache/bind/db.riftbound.gg`. It lists the addresses of this machine (`ubuntu`) and the
  second DNS server (`windows`); keep them out of this repo. `setup-advise.sh` did the one-time DNS and Apache setup and does not need to run again.
- No database and no accounts. Course lists, locks and marks stay in the student's browser; uploads are not kept.

## Everyday commands

    cd ~/AssignmentApp
    go test ./...                                  # about 30 seconds
    CGO_ENABLED=0 go build -trimpath -o assignmentapp .
    PORT=18099 ./assignmentapp                     # try it at http://127.0.0.1:18099
    sudo bash deploy.sh                            # put it live

    systemctl status assignmentapp
    journalctl -u assignmentapp -n 50

`deploy.sh` saves the old program as `/usr/local/bin/assignmentapp.<date and time>.bak` and puts it back by itself if
the new one does not start. To go back by hand, copy a `.bak` over `assignmentapp` and restart the service.

`tools/ui_check.py` clicks through a test copy in Firefox. It uploads `audit.pdf` and its screenshots show real
courses, so delete them afterwards.

## When a new term opens

1. Pull class times once. It takes about an hour:
   `python3 -I tools/gen_sections.py data "Fall 2027" ~/sections-fall-2027`
   At the end it prints `problems:`. GEH, MEIS and SCI had no classes in Spring 2027, so those were expected.
2. Once a year, after spring is listed, refresh the term history (see README).
3. Test, build, deploy. The tab name follows the new term. A few tests name Spring 2027 or Fall 2027 and will need the
   new term: look in `timetable_test.go` and `tools/ui_check.py`.

## Decisions to keep

- **COMP 490/L is fall only and 491/L is the very next spring, in the same time slot.** This is a firm rule in
  `data/sequences.json`. Four years of class search agree on the terms. The app cannot check the time slot, because a
  DPR does not list sections, so it reminds the student.
- **No seat counts.** They go stale within hours, and we only want to pull once per term. Students mark sections.
- **No HTTPS.** The domain is not registered, so no public certificate is possible, and this is only for class.
- **Requirements come from the student's catalog year; units and prerequisites for future courses come from the
  current one.**
- **The scripts wait between CSUN searches.** Keep that; it is their server.

## Things that took time to find

- Class search writes some subjects with a space: CHS is `CH S`, RS is `R S`, JS is `J S`. `gen_sections.py` maps them.
- It shows section details only when a search returns fewer than 50 courses, so big subjects are searched in parts.
- Labs usually share the lecture's section number. When they do not, the app allows any leftover lab that fits.
- The 2020 catalog uses GE Plan G, not Plan R.

## Private files

- `audit.pdf` is a real degree report. It is readable only by its owner, listed in `.gitignore`, and not in the app.
  Remove it before sharing or zipping this folder.
- `testdata/dpr_sample.txt` is made up. Never put real report text in tests.
- This folder is a git repository with a copy on GitHub. Check `git status` before pushing, so nothing private goes up.

## Ideas for next time

- Let students choose senior electives in the long-term plan; it only says "Course from Senior electives" now.
- Add a second ACECS major. README lists the steps.
- Prerequisites for GE courses outside the major.
- Known limits are at the end of `README.md`.
