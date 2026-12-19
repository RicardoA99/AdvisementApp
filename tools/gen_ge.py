#!/usr/bin/env python3
"""Build ge_courses.json from saved CSUN catalog pages (converted to text).
Usage: python3 -I gen_ge.py <dir with .txt pages> <output.json> [archive]"""
import json, os, re, sys
src, out = sys.argv[1], sys.argv[2]
COURSE = re.compile(r'^([A-Z]{2,5} \d{3}[A-Z0-9-]*(?:/[A-Z]+)?)\. (.+) \(([\d/.-]+)\)\*?$')
HEAD = re.compile(r'^(.+?) \((\d+)\)$')
AREAS = [('Area 1A', '1A'), ('Area 1B', '1B'), ('Area 1C', '1C'), ('Area 2 Lower', '2'),
         ('Area 2 Upper', '2U'), ('Area 3A', '3A'), ('Area 3B', '3B'), ('Area 4A/B', '4AB'),
         ('Area 4B', '4B'), ('Area 4 ', '4'), ('Area 5A', '5A'), ('Area 5B', '5B'), ('Area 5C', '5C'),
         ('Area 5 Upper', '5U'), ('CSUN Section F', 'F')]
courses, problems = {}, []

def scan(fname, pick):
    area, want, got, title = None, 0, 0, ''
    def close():
        if area and want != got: problems.append(f'{fname}: {title}: page says {want}, parsed {got}')
    for line in open(f'{src}/{fname}', encoding='utf-8'):
        line = line.strip()
        m = COURSE.match(line)
        if m and area:
            got += 1
            cid, name, units = m.groups()
            u = sum(int(x) for x in units.split('/')) if re.fullmatch(r'[\d/]+', units) else int(units[0])
            c = courses.setdefault(cid, {'id': cid, 'title': name, 'units': u, 'areas': [], 'tags': []})
            key = 'tags' if area in ('ES', 'IC') else 'areas'
            if area not in c[key]: c[key].append(area)
            continue
        h = HEAD.match(line)
        if h and pick(h[1]):
            close(); area, want, got, title = pick(h[1]), int(h[2]), 0, h[1]
    close()

if sys.argv[3:] == ['archive']:
    # U.S. History is labelled D2 on the 2020 page but C3 in the GE plan and on degree reports.
    def area(t):
        m = re.match(r'([A-F]\d?)(?:/D4)?(?: \(\w+\))? - ', t)
        return m and {'D2': 'C3'}.get(m[1], m[1])
    scan('csun_general-education_courses.txt', area)
    scan('csun_general-education_information-competence.txt', lambda t: 'IC' if area(t) else None)
    if os.path.exists(f'{src}/csun_general-education_ethnic-studies.txt'):
        scan('csun_general-education_ethnic-studies.txt', lambda t: 'ES' if t == 'Ethnic Studies' else None)
else:
    scan('general-education_courses.txt', lambda t: next((a for p, a in AREAS if t.startswith(p)), None))
    scan('general-education_ethnic-studies.txt', lambda t: 'ES' if t == 'Ethnic Studies' else None)
    scan('general-education_information-competence.txt', lambda t: 'IC' if t.startswith(('Area', 'CSUN', 'Campus')) else None)
    scan('campus-requirements_american-history-courses.txt', lambda t: 'AH' if t.startswith('American History') else None)
    scan('campus-requirements_lifelong-learning-courses.txt', lambda t: 'LL' if t == 'Lifelong Learning' else None)
json.dump(sorted(courses.values(), key=lambda c: c['id']), open(out, 'w'), indent=0, ensure_ascii=False)
print(len(courses), 'courses;', 'count mismatches:', problems or 'none')
