#!/usr/bin/env python3
"""Record which courses ran in which terms, from CSUN's public class search.
Usage: python3 -I gen_offerings.py <cache dir> <output.json> <first fall year> <last spring year>
Searches run one at a time with a pause. Finished searches are cached, so a rerun only fetches new terms."""
import collections, datetime, html, http.cookiejar, json, os, re, sys, time, urllib.parse, urllib.request

URL = 'https://cmsweb.csun.edu/psc/CNRPRD/EMPLOYEE/SA/c/NR_SSS_COMMON_MENU.NR_SSS_SOC_BASIC_C.GBL'
SUBJECTS = ['COMP', 'MATH', 'PHIL', 'BIOL', 'CHEM', 'GEOG', 'GEOL', 'PHYS']
PAUSE = 5  # seconds between searches, to go easy on the server


def attrs(tag):
    return {k.lower(): html.unescape(v) for k, _, v in re.findall(r'([\w$-]+)\s*=\s*(["\'])(.*?)\2', tag)}


def search(term, subject, number='', match='E'):
    """Return the result page as plain text."""
    op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    op.addheaders = [('User-Agent', 'Mozilla/5.0 (compatible; course-project)')]

    def get(data=None):
        body = urllib.parse.urlencode(data).encode() if data else None
        return op.open(URL, body, timeout=90).read().decode('utf-8', 'replace')
    page = get()
    if 'NR_SSS_SOC_NWRK_STRM' not in page:
        page = get()  # the first visit only sets cookies
    form = {}
    for tag in re.findall(r'<input\b[^>]*>', page, re.I):
        a = attrs(tag)
        kind = a.get('type', 'text').lower()
        if 'name' in a and (kind in ('hidden', 'text') or kind == 'checkbox' and a.get('checked') == 'checked'):
            form[a['name']] = a.get('value', '')
    for m in re.finditer(r'<select\b([^>]*)>(.*?)</select>', page, re.S | re.I):
        chosen = re.search(r'<option[^>]*value=["\']([^"\']*)["\'][^>]*selected', m[2])
        form[attrs(m[1])['name']] = html.unescape(chosen[1]) if chosen else ''
    form.update(ICAction='NR_SSS_SOC_NWRK_BASIC_SEARCH_PB', NR_SSS_SOC_NWRK_STRM=term, NR_SSS_SOC_NWRK_SUBJECT=subject)
    if number:
        form.update(NR_SSS_SOC_NWRK_NR_SRCH_MATCH=match, NR_SSS_SOC_NWRK_CATALOG_NBR_SRCH=number)
    page = get(form)
    if f'value="{term}" selected' not in re.sub(r"'", '"', page) and not re.search(rf'value=["\']{term}["\'][^>]*selected', page):
        raise RuntimeError('the search did not keep the chosen term')
    text = re.sub(r'<(script|style)\b.*?</\1>', '', page, flags=re.S | re.I)
    return re.sub(r'\s+', ' ', html.unescape(re.sub(r'<[^>]+>', ' ', text)))


def courses(text, subject):
    found = sorted(set(re.findall(rf'\b{re.escape(subject)} (\d{{2,3}}[A-Z]*) - ', text)))
    total = re.search(r'First (\d+)-(\d+) of (\d+)', text)
    return found, total and int(total[2]), total and int(total[3])


def main():
    cache, out, first, last = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
    os.makedirs(cache, exist_ok=True)
    terms = []
    for y in range(first, last):
        terms += [(f'Fall {y}', f'2{y % 100:02d}7'), (f'Spring {y + 1}', f'2{(y + 1) % 100:02d}3')]
    ran, problems = collections.defaultdict(list), []
    for name, code in terms:
        for subject in SUBJECTS:
            path = f'{cache}/{code}_{subject}.txt'
            if not os.path.exists(path):
                for attempt in range(3):
                    try:
                        text = search(code, subject)
                        break
                    except Exception as e:
                        if attempt == 2:
                            problems.append(f'{name} {subject}: {e}')
                            text = None
                        time.sleep(PAUSE * 2)
                time.sleep(PAUSE)
                if text is None:
                    continue
                open(path, 'w', encoding='utf-8').write(text)
            found, shown, total = courses(open(path, encoding='utf-8').read(), subject)
            print(name, subject, len(found), 'of', total, flush=True)
            if not found or len(found) != total or shown != total:
                problems.append(f'{name} {subject}: found {len(found)}, page shows {shown} of {total}')
            for n in found:
                ran[f'{subject} {n}'].append(name)
    print('problems:', problems or 'none')
    if not problems:
        json.dump({'source': 'CSUN class search', 'checked': str(datetime.date.today()), 'subjects': SUBJECTS,
                   'terms': [t for t, _ in terms], 'courses': dict(sorted(ran.items()))}, open(out, 'w'), indent=0)
        print('wrote', out)


if __name__ == '__main__':
    main()
