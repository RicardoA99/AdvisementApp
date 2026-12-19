"""Headless Firefox check of the whole site. Not for the live site: use a test copy.
Usage: python3 -I tools/ui_check.py http://127.0.0.1:18099/ <folder for screenshots>
Needs firefox and audit.pdf, a real degree report, in the project folder. The expected catalog years
below match that report. The screenshots show the student's courses, so delete them afterwards."""
import base64, json, os, shutil, socket, subprocess, sys, time
URL, OUT = sys.argv[1], sys.argv[2]
prof = os.path.expanduser('~/snap/firefox/common/advisor-ui-test')
shutil.rmtree(prof, ignore_errors=True); os.makedirs(prof)
with socket.socket() as s: s.bind(('127.0.0.1', 0)); port = s.getsockname()[1]
open(prof + '/user.js', 'w').write(f'user_pref("marionette.port", {port});user_pref("datareporting.policy.dataSubmissionEnabled", false);')
ff = subprocess.Popen(['firefox', '--headless', '--no-remote', '--marionette', '--profile', prof], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
try:
    end = time.time() + 60
    while True:
        try: sock = socket.create_connection(('127.0.0.1', port), 2); break
        except OSError:
            if time.time() > end or ff.poll() is not None: raise
            time.sleep(.2)
    sock.settimeout(40); f = sock.makefile('rb'); n = 0
    def recv():
        l = b''
        while (c := f.read(1)) != b':':
            if not c: raise EOFError('browser closed')
            l += c
        return json.loads(f.read(int(l)))
    recv()
    def cmd(name, **p):
        global n; n += 1
        m = json.dumps([0, n, name, p]).encode(); sock.sendall(str(len(m)).encode() + b':' + m)
        r = recv()
        if r[2]: raise RuntimeError(r[2]['message'])
        return r[3]
    js = lambda s: cmd('WebDriver:ExecuteScript', script=s, args=[])['value']
    def until(expr):
        end = time.time() + 15
        while not js('return !!(' + expr + ')'):
            if time.time() > end: raise TimeoutError(expr + ' | page error: ' + str(js('return document.querySelector("#error").textContent')))
            time.sleep(.05)
    def shot(name): open(f'{OUT}/{name}.png', 'wb').write(base64.b64decode(cmd('WebDriver:TakeScreenshot', full=True)['value']))
    def check(label, ok): print('ok  ' if ok else 'FAIL', label)
    cmd('WebDriver:NewSession', capabilities={})
    cmd('WebDriver:SetWindowRect', width=1200, height=900)
    cmd('WebDriver:Navigate', url=URL)
    until('document.querySelector("#plan .card")')
    check('fresh page shows 0 units', js('return document.querySelector("#progress h2").textContent') == '0 of 120 units earned')
    setc = '''const set=(id,s,g)=>{const a=document.querySelector(`[aria-label="Status of ${id}"]`);a.value=s;a.dispatchEvent(new Event('change'));
      if(g){const b=document.querySelector(`[aria-label="Grade for ${id}"]`);b.value=g;b.dispatchEvent(new Event('change'))}};'''
    js('document.querySelector("[data-tab=courses]").click()')
    js(setc + 'set("COMP 110/L","done","A");set("MATH 150A","done","B");set("PHIL 230","done","B+");set("COMP 182/L","ip")')
    js('const i=document.querySelector("#courses input[type=search]");i.value="engl 115";i.dispatchEvent(new Event("input"))')
    js(setc + 'set("ENGL 115","done","A-")')
    until('document.querySelector("#progress h2").textContent.startsWith("15 of")')
    check('units after entering courses', js('return document.querySelector("#progress").textContent.includes("4 in progress")'))
    shot('courses')
    js('document.querySelector("[data-tab=progress]").click()'); shot('progress')
    js('document.querySelector("[data-tab=map]").click()')
    js('document.querySelector(`#map g[aria-label^="COMP 380/L"]`).dispatchEvent(new Event("click"))')
    check('map shows what is missing', 'Still needed' in js('return document.querySelector(".detail").textContent'))
    check('finished course is marked done', js('return document.querySelector(`#map g[aria-label^="COMP 110/L"]`).classList.contains("done")'))
    shot('map')
    js('document.querySelector("[data-tab=plan]").click()')
    before = js('return document.querySelector("#plan h2").textContent')
    js('const s=[...document.querySelectorAll("#plan label")].find(l=>l.textContent.startsWith("Units")).querySelector("select");s.value="9";s.dispatchEvent(new Event("change"))')
    until('document.querySelector("#plan h2").textContent!==' + json.dumps(before))
    print('     plan:', before, '->', js('return document.querySelector("#plan h2").textContent')); shot('plan')
    cmd('WebDriver:Refresh'); until('document.querySelector("#plan .card")')
    check('courses survive a reload', js('return document.querySelector("#progress h2").textContent').startswith('15 of'))
    js('const s=document.querySelector("#program");s.value="2020-2021/bs-computer-science";s.dispatchEvent(new Event("change"))')
    until('document.querySelector("#progress").textContent.includes("Plan G")')
    check('switching to 2020 keeps entered courses', js('return document.querySelector("#progress h2").textContent').startswith('15 of'))
    check('2020 GE areas shown', js('return document.querySelector("#progress").textContent.includes("A2 Written Communication")'))
    check('no Ethnic Studies rule in 2020', not js('return document.querySelector("#progress").textContent.includes("Ethnic Studies")'))
    check('retired COMP 424 can still be entered', js('return [...document.querySelectorAll("#courses .pick")].some(r=>r.textContent.includes("COMP 424")&&r.textContent.includes("no longer offered"))'))
    check('plan does not offer retired choices', not js('return document.querySelector("#plan .tools").textContent.includes("MATH 341")'))
    js('document.querySelector("[data-tab=progress]").click()'); shot('p2020')
    js('document.querySelector("[data-tab=plan]").click()'); shot('plan2020')
    js('document.querySelector("[data-tab=courses]").click()')
    el=cmd('WebDriver:FindElement', using='css selector', value='input[type=file]')['value']
    cmd('WebDriver:ElementSendKeys', id=list(el.values())[0], text=os.path.expanduser('~/AssignmentApp/audit.pdf'))
    until('[...document.querySelectorAll("#courses button")].some(b=>b.textContent==="Use this report")')
    print('     upload says:', js('return document.querySelector("#courses [aria-live] p").textContent'))
    js('[...document.querySelectorAll("#courses button")].find(b=>b.textContent==="Use this report").click()')
    until('document.querySelector("#progress").textContent.includes("Your degree report says")')
    check('totals match the report', js('return document.querySelector("#progress").textContent.includes("This matches.")'))
    check('major 2024 with GE 2020 selected', js('return document.querySelector("#program").value+"|"+document.querySelector("#geyear").value') == '2024-2025/bs-computer-science|2020-2021')
    check('says nothing is missing', 'Every major requirement is done or in progress' in js('return document.querySelector("#progress").textContent'))
    check('moved to Progress', js('return !document.querySelector("#progress").hidden'))
    shot('dpr_progress')
    js('document.querySelector("[data-tab=plan]").click()'); shot('dpr_plan')
    cmd('WebDriver:Refresh'); until('document.querySelector("#progress").textContent.includes("This matches.")')
    check('report survives a reload', True)
    js('document.querySelector("[data-tab=schedule]").click()'); until('document.querySelector("#schedule .items")'); shot('sched_report')
    js('document.querySelector("[data-tab=courses]").click()')
    check('outside credit is listed', 'Other credit' in js('return document.querySelector("#courses").textContent'))
    js('window.confirm=()=>true;[...document.querySelectorAll("#courses button")].find(b=>b.textContent==="Clear all").click()')
    until('document.querySelector("#progress h2").textContent.startsWith("0 of")')
    js('document.querySelector("[data-tab=plan]").click()')
    where='const at=x=>[...document.querySelectorAll("#plan .card")].findIndex(c=>c.textContent.includes(x));const n=i=>document.querySelectorAll("#plan .card h3")[i].textContent;'
    r=js(where+'const a=at("COMP 490/L"),b=at("COMP 491/L");return [n(a),n(b),b-a]')
    check('490 and 491 back to back: '+str(r), r[0].startswith('Fall') and r[1].startswith('Spring') and r[2]==1)
    check('pair advice shown', 'same time slot' in js('return document.querySelector("#plan").textContent'))
    shot('plan_seasons')
    js('document.querySelector("[data-tab=map]").click()')
    js('document.querySelector(`#map g[aria-label^="COMP 490/L"]`).dispatchEvent(new Event("click"))')
    check('history shown', 'Ran in 4 of 4 falls and 0 of 4 springs' in js('return document.querySelector(".detail").textContent'))
    js('document.querySelector("[data-tab=courses]").click()')
    js(setc + '["COMP 110/L","COMP 122/L","COMP 182/L","COMP 222","COMP 256/L","COMP 282","MATH 150A","MATH 150B","PHIL 230"].forEach(c=>set(c,"done","B"))')
    js('document.querySelector("[data-tab=schedule]").click()')
    until('document.querySelector("#progress h2").textContent.startsWith("34 of")||document.querySelector("#progress h2").textContent.startsWith("3")')
    check('tab names the term', js('return document.querySelector("[data-tab=schedule]").textContent') == 'Spring 2027 schedule')
    until('document.querySelector("#schedule form input")')
    lock = 'const i=document.querySelector("#schedule form input");i.value=%s;document.querySelector("#schedule form button").click()'
    js(lock % '"comp 322"')
    until('document.querySelector(".lock select")&&document.querySelectorAll(".lock select option").length>1')
    js('const s=document.querySelector(".lock select");s.value=s.options[s.options.length-1].value;window.want=s.value;s.dispatchEvent(new Event("change"))')
    until('document.querySelector("#schedule .items .tag.ip")')
    check('locked section stays in every option', js("""const ok=[];const n=document.querySelectorAll('.choices button').length;
      for(let k=0;k<n;k++){document.querySelectorAll('.choices button')[k].click();ok.push(window.want.split('-').every(c=>document.querySelector('.items').textContent.includes('class '+c)))}
      document.querySelectorAll('.choices button')[0].click();return n>0&&ok.every(Boolean)"""))
    js(lock % '"xyz 1"'); check('unknown course is refused', 'not in the Spring 2027' in js('return document.querySelector("#error").textContent'))
    js('const l=[...document.querySelectorAll("#schedule .days label")].find(x=>x.textContent.includes("Fri"));const c=l.querySelector("input");c.checked=true;c.dispatchEvent(new Event("change"))')
    until('JSON.parse(localStorage.advisor).timetable.daysOff.includes("Fr")')
    time.sleep(1); shot('sched')
    print('     schedule:', js('return [...document.querySelectorAll(".choices button")].map(b=>b.textContent).join(" | ")'))
    js('window.old=document.querySelector("#schedule .items").textContent;window.cls=document.querySelector("#schedule .items .row:last-child .muted").textContent.match(/class (\\d+)/)[1];const m=document.querySelector("#schedule .items .row:last-child .mark");m.value="full";m.dispatchEvent(new Event("change"))')
    until('document.querySelector("#schedule .marks")&&!document.querySelector("#schedule .items").textContent.includes("class "+window.cls)')
    check('a section marked full is left out of every option', js("""const ok=[];const n=document.querySelectorAll('.choices button').length;
      for(let k=0;k<n;k++){document.querySelectorAll('.choices button')[k].click();ok.push(!document.querySelector('.items').textContent.includes('class '+window.cls))}
      document.querySelectorAll('.choices button')[0].click();return ok.every(Boolean)"""))
    check('no seat counts on the page', not js('return /\\d+ seats?\\b/.test(document.querySelector("#schedule").textContent)'))
    js('document.querySelector(".use").click()')
    until('document.querySelector("#plan .card.picked")')
    ids = js('return [...document.querySelectorAll("#schedule .items .row strong")].map(e=>e.textContent)')
    js('document.querySelector("[data-tab=plan]").click()')
    first = js('return document.querySelector("#plan .card").textContent')
    check('plan starts with the picked schedule: ' + ', '.join(ids), first.startswith('Spring 2027') and all(i in first for i in ids))
    check('next term follows', js('return document.querySelectorAll("#plan .card h3")[1].textContent').startswith('Fall 2027'))
    shot('plan_picked')
    js('document.querySelector("[data-tab=schedule]").click()'); shot('sched_picked')
    cmd('WebDriver:Refresh'); until('document.querySelector("#schedule .items")')
    check('picked schedule survives a reload', js('return !!document.querySelector("#schedule .card.picked")&&document.querySelector("#plan .card").classList.contains("picked")'))
    check('lock survives a reload', js('return document.querySelector(".lock strong").textContent') == 'COMP 322/L')
    cmd('WebDriver:SetWindowRect', width=450, height=800)
    for t in ['progress', 'courses', 'map', 'schedule', 'plan']:
        js(f'document.querySelector("[data-tab={t}]").click()')
        check(f'{t}: no sideways scrolling at {js("return innerWidth")}px', js('return document.documentElement.scrollWidth<=innerWidth'))
    js('document.querySelector("[data-tab=schedule]").click()'); shot('phone')
    cmd('WebDriver:SetWindowRect', width=1200, height=900)
    js('[...document.querySelectorAll("#schedule .card.picked button")].find(b=>b.textContent==="Remove from plan").click()')
    until('!document.querySelector("#plan .card.picked")'); check('schedule can be removed from the plan', True)
    cmd('Marionette:Quit', flags=['eForceQuit'])
finally:
    try: ff.wait(10)
    except subprocess.TimeoutExpired: ff.terminate(); ff.wait()
    shutil.rmtree(prof, ignore_errors=True)
