"""Optional developer check. Requires Python 3.10+ and Playwright Chromium.

Build the native binary and offline page first. No requests leave the machine.
Run from the module root, e.g. python tests/browser_smoke.py QueueWeave.exe QueueWeave.html
Use --chrome to supply an installed Chromium executable.
"""
from argparse import ArgumentParser
from contextlib import contextmanager
from pathlib import Path
import csv
import io
import json
import subprocess
import urllib.request

from playwright.sync_api import expect, sync_playwright


@contextmanager
def serve(exe):
    proc = subprocess.Popen(
        [exe, "serve", "-port", "0"], stdout=subprocess.PIPE, text=True,
        creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0)
    )
    try:
        assert proc.stdout.readline().startswith("QueueWeave ")
        url = proc.stdout.readline().strip()
        assert url.startswith("http://127.0.0.1:")
        yield url
    finally:
        if proc.poll() is None:
            proc.terminate()
        proc.wait(timeout=10)


def download(page, kind):
    page.locator("#export").click()
    with page.expect_download() as capture:
        page.locator("#exports [data-dl=%s]" % kind).click()
    return capture.value.path().read_bytes()


def load(page, data):
    page.locator("#file").set_input_files(
        {"name": "trace.json", "mimeType": "application/json", "buffer": data}
    )


def expect_private(page):
    page.locator("#share").click()
    expect(page.locator("#privateNote")).to_be_visible()
    expect(page.locator("#shareText")).to_have_value("")
    expect(page.locator("#copyLink")).to_be_hidden()
    expect(page.locator("#copyResult")).to_be_hidden()
    page.keyboard.press("Escape")


def replay_checks(page, target, offline, screenshots):
    page.goto(target)
    expect(page.locator("#lab")).to_be_visible(timeout=25000)
    expect(page.locator("#error")).to_be_hidden()
    expect(page.locator("#kpis")).to_contain_text("83.1%")
    expect(page.locator("#tenantTable")).to_contain_text("2,589 ms")
    assert page.locator("[data-nav=live]").is_visible() != offline
    if offline and screenshots:
        page.screenshot(path=screenshots / "console.png", full_page=True)
    page.locator("#chart").focus()
    page.keyboard.press("ArrowRight")
    page.keyboard.press("Enter")
    expect(page.locator("#detail")).to_be_visible()
    expect(page.locator("#detail tbody tr")).to_have_count(3)
    page.keyboard.press("Escape")
    page.locator("#play").click()
    page.wait_for_function("Number(document.getElementById('scrub').value)<1000")
    page.locator("#play").click()
    page.locator("#zoom").select_option("4")
    expect(page.locator("#timeWindow")).to_contain_text("s")
    page.locator("#later").click()
    page.locator("#earlier").click()
    page.locator("[data-p=rr]").click()
    expect(page.locator("#kpis")).to_contain_text("18.1%")
    page.locator("[data-p=drr]").click()
    page.locator("[data-go=log]").click()
    page.locator("#next").click()
    expect(page.locator("#pageNum")).to_have_text("2 / 6")
    page.locator("#search").fill("C-001")
    expect(page.locator("#records tbody tr")).to_have_count(1)
    page.locator("#records [data-sort=first]").click()
    page.locator("#records [data-row]").first.click()
    page.locator("#detail .link").click()
    expect(page.locator("#selected")).to_contain_text("C-001")
    page.locator("#lang").click()
    expect(page.locator("#lab h1")).to_have_text("Scheduling lab")
    page.locator("#reset").click()
    page.locator("#scenario").select_option("azure")
    expect(page.locator("#sample")).to_contain_text("3,784", timeout=20000)
    page.locator("#n-workers").fill("12")
    page.locator("#n-workers").press("Enter")
    expect(page.locator("#kpis")).to_contain_text("47.1%", timeout=20000)
    page.locator("#workersPage").select_option("1")
    page.locator("#zoom").select_option("64")
    page.locator("#estimate").select_option("azure-pooled")
    expect(page.locator("#kpis")).to_contain_text("40.9%", timeout=20000)
    page.locator("#estimate").select_option("azure-oracle")
    expect(page.locator("#kpis")).to_contain_text("42.1%", timeout=20000)
    md = download(page, "md").decode("utf-8")
    assert "CC BY 4.0" in md and "hindsight" in md.lower()
    page.locator("#loadCase").click()
    expect(page.locator("#caseNotice")).to_contain_text("457",timeout=20000)
    expect(page.locator("#caseNotice")).to_contain_text("108")
    expect(page.locator("#kpis")).to_contain_text("41.9%")
    if offline and screenshots:
        page.screenshot(path=screenshots/"validation.png",full_page=True)
    page.locator("#w0").fill("1")
    page.locator("#w0").press("Tab")
    expect(page.locator("#kpis")).to_contain_text("43.6%",timeout=20000)
    expect(page.locator("#caseNotice")).to_contain_text("chat hits -149")
    page.locator("#swapWeight").click()
    expect(page.locator("#caseNotice")).to_contain_text("chat hits +463", timeout=20000)
    expect(page.locator("#w0")).to_have_value("24")
    page.locator("#reset").click()
    expect(page.locator("#sample")).to_contain_text("83 requests")
    original = json.loads(download(page, "json"))
    frozen = download(page, "input")
    load(page, frozen)
    expect(page.locator("#scenario")).to_have_value("custom")
    restored = json.loads(download(page, "json"))
    assert original["runs"] == restored["runs"]
    assert original["trace_sha256"] == restored["trace_sha256"]
    expect_private(page)
    # Apply a real CSV template in both modes, then try to replace it with
    # an incomplete call. The previous valid replay must remain available.
    with page.expect_download() as capture:
        page.locator("#csvTemplate").click()
    template = capture.value.path().read_bytes()
    assert capture.value.suggested_filename == "timings.csv"
    def import_csv(body):
        page.locator("#file").set_input_files(
            {"name": "timing.CSV", "mimeType": "text/csv", "buffer": body}
        )
    import_csv(template)
    expect(page.locator("#sample")).to_contain_text("5 requests")
    example = json.loads(download(page, "input"))
    assert example["trace"][1] == {
        "id":"req-2","tenant":"tenant-1","at_ms":3,
        "service_ms":180,"first_ms":20,"deadline_ms":0,"cost":36
    }
    for field, value in (("workers","1"), ("queue","4"), ("target_ms","65")):
        page.locator("#n-"+field).fill(value)
        page.locator("#n-"+field).press("Enter")
    if not page.locator("#n-quantum").is_visible():
        page.locator("#advanced summary").click()
    # Check synchronously during the debounce window. Waiting for a rounded
    # rate alone can select a previous experiment with the same rate.
    expect(page.locator("#export")).to_be_enabled()
    assert page.evaluate("""() => {
        const field = document.getElementById('n-quantum');
        field.value = '4';
        field.dispatchEvent(new Event('change'));
        return ['export', 'share', 'swapWeight'].every(id => document.getElementById(id).disabled);
    }""")
    expect(page.locator("#export")).to_be_enabled()
    expect(page.locator("#kpis")).to_contain_text("60.0%")
    tuned = json.loads(download(page, "json"))
    assert {k:tuned["config"][k] for k in ("workers","queue","target_ms","quantum")} == {
        "workers":1, "queue":4, "target_ms":65, "quantum":4
    }, tuned["config"]
    assert [r["overall"]["completed"] for r in tuned["runs"]] == [2,2,5]
    expect_private(page)
    import_csv(template.replace(b"completed", b"cancelled"))
    expect(page.locator("#error")).to_contain_text("CSV line 3")
    previous = json.loads(download(page, "json"))
    assert previous == tuned, (previous["config"],tuned["config"])
    # Imported identifiers are plain text. Quoted CSV also protects formula-like labels.
    row = {"id":'=A1,"<canvas>"', "tenant":"__proto__", "service_ms":3, "cost":4,
           "first_ms":2, "at_ms":0, "deadline_ms":1}
    load(page, json.dumps([row]).encode())
    expect(page.locator("#selected")).to_contain_text(row["id"])
    assert page.locator("#selected canvas").count() == 0
    expect_private(page)
    expect(page.locator("#kpis .kpi-main strong").nth(1)).to_have_text("—")
    log = list(csv.DictReader(io.StringIO(download(page, "csv").decode("utf-8-sig"))))
    assert len(log) == 3 and all(r["id"] == "'" + row["id"] and r["status"] == "timeout" for r in log)
    load(page, b'{"workers":2,"workers":5}')
    expect(page.locator("#error")).to_be_visible()
    expect(page.locator("#selected")).to_contain_text(row["id"])
    page.locator("#reset").click()
    expect(page.locator("#error")).to_be_hidden()
    page.locator("[data-nav=log]").click()
    expect(page.locator("#search")).to_have_value("")
    page.locator("[data-nav=guide]").click()
    page.locator("#tryDemo").click()
    expect(page.locator("#sample")).to_contain_text("5 requests")
    page.locator("#reset").click()
    expect(page.locator("#kpis")).to_contain_text("83.1%")
    page.locator("#lang").click()
    for width in (320, 390, 768, 1024, 1440):
        page.set_viewport_size({"width": width, "height": 920})
        assert page.evaluate("document.documentElement.scrollWidth <= innerWidth"), width


def share_checks(page, target):
    # Use the local app in place of the public host. Never touch the system clipboard.
    public = "https://zfen0061-lang.github.io/queueweave-llm/"
    case = "#replay=azure-later&lang=en&workers=12&chat=24"
    page.set_viewport_size({"width": 320, "height": 740})
    page.goto(target + "?private-referrer=local" + case)
    expect(page.locator("#caseNotice")).to_contain_text("chat hits +463", timeout=25000)
    expect(page.locator("#swapWeight")).to_be_in_viewport()
    page.evaluate("""() => Object.defineProperty(navigator, 'clipboard', {
        configurable: true, value: {writeText: async text => {window.copied = text}}
    }) && true""")
    page.locator("#share").click()
    share = page.locator("#shareText")
    text = share.input_value()
    assert text.endswith("\n\n"+public+case) and "private-referrer" not in text
    assert all(s in text for s in ("simulated", "1,644 vs 1,187", "1,500 vs 1,037",
                                   "291 vs 183", "9,019 ms vs 4,215 ms"))
    page.locator("#copyLink").click()
    assert page.evaluate("window.copied") == public+case
    page.locator("#copyResult").click()
    assert page.evaluate("window.copied") == text
    page.evaluate("() => {delete navigator.clipboard; Object.defineProperty(navigator,'clipboard',{value:null})}")
    page.locator("#copyLink").click()
    expect(page.locator("#copyStatus")).to_contain_text("Text selected")
    assert share.evaluate("t => t.value.slice(t.selectionStart,t.selectionEnd)") == public+case
    page.locator("#closeShare").click()
    assert public+case in download(page, "md").decode()
    page.locator("#swapWeight").click()
    expect(page.locator("#caseNotice")).to_contain_text("chat hits -149", timeout=20000)
    assert page.url.endswith(case.replace("chat=24", "chat=1"))
    page.locator("#lang").click()
    page.locator("#share").click()
    assert "模拟服务时长" in share.input_value() and "lang=zh" in share.input_value()
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")
    page.keyboard.press("Escape")

    # A link specifies the experiment, not a particular policy's saved scores.
    custom = ("#replay=deadline&lang=en&policy=rr&workers=3&queue=15&target_ms=74"
              "&per_tenant=4&quantum=5&seed=0&chat=2&search=7&batch=3")
    page.goto(target + "?private-referrer=local" + custom)
    expect(page.locator("#scenario")).to_have_value("deadline")
    expect(page.locator("[data-p=rr]")).to_have_attribute("aria-pressed", "true")
    expect(page.locator("#caseNotice")).to_be_hidden()
    original = json.loads(download(page, "json"))
    assert original["config"] == dict(scenario="deadline", seed=0, workers=3, queue=15,
                                      target_ms=74, per_tenant=4, quantum=5,
                                      weights=dict(chat=2, search=7, batch=3))
    page.locator("#share").click()
    link = share.input_value().splitlines()[-1]
    assert link == public+custom
    page.goto(target+link.removeprefix(public))
    expect(page.locator("#lab")).to_be_visible(timeout=25000)
    assert json.loads(download(page, "json")) == original
    for invalid in ("custom", "steady&workers=0", "steady&workers=3&workers=4", "steady&chat=65",
                    "steady&target_ms=4e3", "steady&trace=1", "steady&__proto__=1", "steady&x="+"2"*400):
        page.goto(target+"#replay="+invalid)
        expect(page.locator("#error")).to_contain_text("Invalid replay link")
        expect(page.locator("#scenario")).to_have_value("deadline")
    page.goto(target + case)
    expect(page.locator("#sample")).to_contain_text("3,921", timeout=20000)
    # Imported settings can name a built-in preset and carry arbitrary weight keys.
    load(page, b'{"scenario":"burst","workers":6,"weights":{"private-label":2}}')
    expect(page.locator("#n-workers")).to_have_value("6")
    expect_private(page)
    assert "#" not in page.url and public not in download(page, "md").decode()
    page.locator("#scenario").select_option("steady")
    expect(page.locator("#sample")).to_contain_text("110 requests")
    expect_private(page)
    page.locator("#reset").click()
    page.locator("#share").click()
    assert share.input_value().endswith(public+"#replay=burst&lang=en")
    assert "#" not in page.url
    page.keyboard.press("Escape")
    page.set_viewport_size({"width": 1440, "height": 1000})
    page.locator("#lang").click()
    print("Public replay links, private imports, mobile layout and clipboard fallback passed")


def compare_engines(page, exe, base):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    cases = [{"scenario": scenario, "workers": 12 if scenario.startswith("azure") else 4}
             for scenario in ("burst", "steady", "deadline", "skew", "azure",
                              "azure-pooled", "azure-oracle", "azure-later")]
    root = Path(__file__).resolve().parents[1]
    cases.extend(json.loads(p.read_text(encoding="utf-8")) for p in sorted((root/"examples").glob("*.json")))
    for config in cases:
        wire = json.dumps(config)
        cmd = subprocess.run([exe, "replay", "-in", "-", "-format", "json"], input=wire.encode(),
                             check=True, capture_output=True, timeout=60)
        ref = json.loads(cmd.stdout)
        req = urllib.request.Request(base+"api/replay",data=wire.encode(),
                                     headers={"Content-Type":"application/json"})
        with opener.open(req, timeout=60) as r:
            assert json.load(r) == ref
        wasm = page.evaluate("wire => window.queueWeaveReplay(wire)", wire)
        assert json.loads(wasm) == ref
    sample = root / "examples" / "timings.csv"
    source = sample.read_bytes()
    ref = json.loads(subprocess.check_output([exe, "replay", "-in", str(sample), "-format", "json"], timeout=30))
    req = urllib.request.Request(base+"api/replay",data=source,headers={"Content-Type":"text/csv"})
    with opener.open(req, timeout=30) as r:
        assert json.load(r) == ref
    assert json.loads(page.evaluate("s => window.queueWeaveReplay(s,'csv')", source.decode())) == ref
    print("CLI, HTTP and WebAssembly match on", len(cases)+1, "complete reports")


def live_checks(page, screenshots):
    page.locator("[data-nav=live]").click()
    page.locator("#liveStart").click()
    expect(page.locator("#live tr[data-state=active]")).to_have_count(4)
    expect(page.locator("#live tr[data-state=pending]")).to_have_count(1)
    if screenshots:
        page.wait_for_timeout(500)
        page.screenshot(path=screenshots / "streams.png", full_page=True)
    page.locator("#liveRow0 button").click()
    expect(page.locator("#liveRow0")).to_have_attribute("data-state", "canceled")
    page.locator("#lang").click()
    expect(page.locator("#liveRow0")).to_have_attribute("data-state", "canceled")
    expect(page.locator("#liveStart")).to_be_enabled(timeout=15000)
    expect(page.locator("#live tr[data-state=done]")).to_have_count(4)
    page.locator("#liveDeadline").select_option("1000")
    page.locator("#liveStart").click()
    expect(page.locator("#liveStart")).to_be_enabled(timeout=10000)
    expect(page.locator("#live tr[data-state=timeout],#live tr[data-state=queue_timeout]")).to_have_count(5)
    snapshot = page.evaluate("async ()=>(await fetch('/v1/stats')).json()")
    assert snapshot["waiting"] == snapshot["active"] == 0
    assert (snapshot["completed"],snapshot["canceled"],snapshot["timed_out"]) == (4,1,5)
    print("Live SSE outcomes:", snapshot)


def main():
    ap = ArgumentParser()
    ap.add_argument("binary", type=Path)
    ap.add_argument("page", type=Path)
    ap.add_argument("--chrome", type=Path)
    ap.add_argument("--screenshots", type=Path)
    args = ap.parse_args()
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    exe = str(args.binary.resolve())
    with serve(exe) as base, sync_playwright() as pw:
        browser = pw.chromium.launch(executable_path=str(args.chrome) if args.chrome else None)
        for offline, url in ((True, args.page.resolve().as_uri()), (False, base)):
            page = browser.new_page(viewport={"width":1440, "height":1000})
            errors = []
            page.on("pageerror", lambda e:errors.append(str(e)))
            page.on("request", lambda r: errors.append(r.url[:70]) if
                    r.url.startswith(("http:", "https:")) and (offline or not r.url.startswith(base)) else None)
            replay_checks(page, url, offline, args.screenshots)
            share_checks(page, url)
            if offline:
                compare_engines(page, exe, base)
            else:
                live_checks(page, args.screenshots)
            assert not errors,errors
            page.close()
            print("PASS", "offline" if offline else "native")
        browser.close()


if __name__ == "__main__":
    main()
