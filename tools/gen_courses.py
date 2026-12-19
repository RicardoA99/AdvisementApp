#!/usr/bin/env python3
"""Build courses.json from saved CSUN course pages (converted to text).
Usage: python3 -I gen_courses.py <dir with .txt pages> <data year dir> [file prefix]"""
import json, os, re, sys
src, year = sys.argv[1], sys.argv[2]
prefix = sys.argv[3] if len(sys.argv) > 3 else ''
COURSE = re.compile(r'^([A-Z]{2,5} \d{3}[A-Z0-9-]*(?:/[A-Z]+)?)\. (.+) \(([\d/.-]+)\)\*?$')
WANT = re.compile(r'^(COMP [1-5]|CIT |MATH (102|103|105|150A|150B|255A|262|320|326|340|341|481A|482|444|445)$|PHIL 230$'
                  r'|BIOL 10[67]L?$|CHEM 10[12][DL]?$|GEOG 10[1235]$|GEOL (101|102|110|112)$|PHYS 220[AB]L?$)')
out = {}
for f in ['academics_comp_courses' if prefix else 'courses', 'academics_math_courses', 'academics_phil_courses', 'academics_biol_courses', 'academics_chem_courses',
          'academics_geog_courses', 'academics_geol_courses', 'academics_phys_courses']:
    lines = open(f'{src}/{prefix}{f}.txt', encoding='utf-8').read().split('\n')
    for i, l in enumerate(lines):
        m = COURSE.match(l)
        if m and WANT.match(m[1]):
            u = m[3]
            units = sum(map(int, u.split('/'))) if '-' not in u else int(re.findall(r'\d', u)[-1])
            out[m[1]] = {'id': m[1], 'title': m[2], 'units': units, 'description': lines[i + 1]}
json.dump(sorted(out.values(), key=lambda c: c['id']), open(f'{year}/courses.json', 'w'), indent=0, ensure_ascii=False)
if not os.path.exists(f'{year}/prereqs.json'):
    sys.exit(f'{len(out)} courses')
rules = json.load(open(f'{year}/prereqs.json'))
known = set(rules['rules']) | set(rules['notes'])
print(len(out), 'courses')
print('have a catalog prerequisite but no rule or note:',
      [c for c, v in out.items() if not c.startswith('CIT') and re.match(r'Prereq', v['description']) and c not in known])
refs = {x.strip() for r in rules['rules'].values() for cl in r.split(';') for x in re.sub(r'^\s*[A-D][+-]?:', '', cl).split('|') if x.strip()}
print('unknown references:', sorted(x for x in refs | set(rules['rules']) if x not in out and not x.startswith('GE ')))
