#!/usr/bin/env python3
"""Save one term's class sections (days, times, rooms) from CSUN's public class search.
Usage: python3 -I gen_sections.py <data dir> "Spring 2027" [cache dir]
Searches run one at a time with a pause. Seats are left out on purpose: they change by the hour,
so students mark full and waitlisted sections themselves."""
import datetime, glob, importlib.util, json, os, re, sys, time

spec = importlib.util.spec_from_file_location('offerings', os.path.join(os.path.dirname(os.path.abspath(__file__)), 'gen_offerings.py'))
offerings = importlib.util.module_from_spec(spec)
spec.loader.exec_module(offerings)

HEAD = re.compile(r'\b([A-Z][A-Z/ ]{0,4}?) (\d{2,3}[A-Z]*) - (.{1,60}?) \( ([A-Z]{3}) ([\d.]+)(?:-([\d.]+))? Units? \) \( (\d+) Sections? \)')
START = re.compile(r'(?:^| )(\w{1,3}) (\w{1,4}) (\d{5}) ((?:[A-Z][\w ,/&-]*? )?)(-?\d+) (?:(-?\d+) )?(Open|Closed|Wait List) ([A-Z]{3}) ')
MEET = re.compile(r'(\S+) ((?:Mo|Tu|We|Th|Fr|Sa|Su)+) (\d\d):(\d\d)([ap])m-(\d\d):(\d\d)([ap])m(?: (\d\d)/(\d\d)/(\d\d)-(\d\d)/(\d\d)/(\d\d))?')
OPEN_ENDED = re.compile(r'(\S+) (ARR|TBA)(?: \d\d/\d\d/\d\d-\d\d/\d\d/\d\d)?')

# Class search puts a space in some codes that the catalog writes without one.
SPACED = {'CHS': 'CH S', 'EED': 'E ED', 'JS': 'J S', 'ME': 'M E', 'RS': 'R S'}


def minutes(h, m, half):
    return (int(h) % 12 + (12 if half == 'p' else 0)) * 60 + int(m)


def parse(text, subject):
    """Return {number: course}. A course listed without its sections has sections=None."""
    at = text.find('Course List First')
    body = text[at:] if at >= 0 else ''
    heads = [m for m in HEAD.finditer(body) if m[1].strip() == subject]
    out = {}
    for i, m in enumerate(heads):
        block = body[m.end():heads[i + 1].start() if i + 1 < len(heads) else len(body)]
        course = {'title': m[3], 'kind': m[4], 'units': float(m[6] or m[5]), 'declared': int(m[7]), 'sections': None}
        begin = block.find('Consent ')
        if begin >= 0:
            block = block[begin + 7:]
            starts = list(START.finditer(block))
            course['sections'] = []
            for j, s in enumerate(starts):
                rest = block[s.end():starts[j + 1].start() if j + 1 < len(starts) else len(block)]
                meets = []
                for t in MEET.finditer(rest):
                    meet = {'days': re.findall('..', t[2]), 'start': minutes(t[3], t[4], t[5]), 'end': minutes(t[6], t[7], t[8]), 'room': t[1]}
                    if t[9]:
                        meet['from'], meet['to'] = int(f'20{t[11]}{t[9]}{t[10]}'), int(f'20{t[14]}{t[12]}{t[13]}')
                    if meet not in meets:
                        meets.append(meet)
                tail = OPEN_ENDED.sub(' ', MEET.sub(' ', rest))
                consent = re.search(r' (Dept|Inst)\w*\s*$', ' ' + tail.strip()) if j + 1 < len(starts) else re.search(r' (Dept|Inst)\b', tail)
                sec = {'n': s[2], 'class': s[3], 'session': s[1], 'mode': s[4].strip(), 'meets': meets}
                if re.search(r'\bTBA TBA\b', rest):
                    sec['tba'] = True
                if consent:
                    sec['consent'] = True
                who = re.match(r"\s*([A-Z][^,\d]{0,30},[A-Z][\w'. -]{0,20}?|Staff)(?= Dept| Inst|\s*$|\s{2,}| [A-Z0-9])", tail)
                if who and who[1] != 'Staff':
                    sec['instructor'] = who[1].strip()
                course['sections'].append(sec)
        out[m[2]] = course
    return out


def complete(c):
    return c['sections'] is not None and len(c['sections']) == c['declared']


def main():
    data, term = sys.argv[1], sys.argv[2]
    cache = sys.argv[3] if len(sys.argv) > 3 else None
    season, year = term.split()
    code = f'2{int(year) % 100:02d}' + {'Fall': '7', 'Spring': '3'}[season]
    if cache:
        os.makedirs(cache, exist_ok=True)
    subjects = set(offerings.SUBJECTS)
    for f in glob.glob(f'{data}/*/ge_courses.json'):
        subjects |= {c['id'].rsplit(' ', 1)[0] for c in json.load(open(f))}

    def fetch(subject, number='', match=''):
        path = cache and f'{cache}/{code}_{subject}_{match}{number}.txt'
        if path and os.path.exists(path):
            return open(path, encoding='utf-8').read()
        for attempt in range(3):
            try:
                text = offerings.search(code, subject, number, match or 'E')
                break
            except Exception:
                if attempt == 2:
                    raise
                time.sleep(offerings.PAUSE * 2)
        time.sleep(offerings.PAUSE)
        if path:
            open(path, 'w', encoding='utf-8').write(text)
        return text

    courses, problems = {}, []
    for name in sorted(subjects, key=lambda s: (s not in offerings.SUBJECTS, s)):
        subject = SPACED.get(name, name)
        try:
            found = parse(fetch(subject), subject)
            # Lists of 50 or more come without sections, so ask again in smaller pieces.
            for digit in '1234567890':
                if all(complete(c) for c in found.values()):
                    break
                for n, c in parse(fetch(subject, digit, 'C'), subject).items():
                    if complete(c):
                        found[n] = c
            for n in [n for n, c in found.items() if not complete(c)]:
                found.update({k: c for k, c in parse(fetch(subject, n, 'E'), subject).items() if k == n})
        except Exception as e:
            problems.append(f'{subject}: {e}')
            continue
        bad = [n for n, c in found.items() if not complete(c)]
        print(subject, len(found), 'courses', sum(len(c['sections'] or []) for c in found.values()), 'sections', 'INCOMPLETE ' + str(bad) if bad else '', flush=True)
        if not found:
            problems.append(f'{subject}: nothing listed')
        if bad:
            problems.append(f'{subject}: incomplete {bad}')
        for n, c in found.items():
            if complete(c):
                del c['declared']
                courses[f'{name} {n}'] = c
    print('problems:', problems or 'none')
    if len(courses) < 200:
        sys.exit('too few courses; nothing written')
    json.dump({'term': term, 'checked': datetime.datetime.now().strftime('%Y-%m-%d %H:%M'), 'courses': courses},
              open(f'{data}/sections.json', 'w'), separators=(',', ':'), ensure_ascii=False)
    print('wrote', len(courses), 'courses')


if __name__ == '__main__':
    main()
