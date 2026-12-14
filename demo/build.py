"""Build the portable presentation. Install sql.js@1.17.0 in a separate directory."""
import base64, json, sqlite3, sys
from pathlib import Path
from html import escape

here = Path(__file__).resolve().parent
repo = here.parent
sqljs = Path(sys.argv[1])
assert json.loads((sqljs / "package.json").read_text())["version"] == "1.17.0"
fonts = repo / "web/node_modules/@fontsource-variable/onest/files"
assets = repo / "web/public"
quality = repo / "testdata/quality"
def read(file):
    return [json.loads(row) for row in file.read_text().splitlines()]
def data(file):
    return base64.b64encode(file.read_bytes()).decode()
def js(value):
    return json.dumps(value,ensure_ascii=False).replace("<",r"\u003c")

cases = read(quality / "support-cases.jsonl")
before, after = [read(quality / "results-2026-12-14" / (f+".jsonl")) for f in ("baseline","candidate")]
assert len(cases)==len(before)==len(after)==50
assert all(c["id"]==a["id"]==b["id"] for c,a,b in zip(cases,before,after))
assert [sum(r["grade"]=="pass" for r in run) for run in (before,after)]==[40,48]
records = [dict(id=c["id"],q=c["question"],expected=c["expected"],old=a["grade"],previous=a["answer"],grade=b["grade"],
                answer=b["answer"],seconds=b["seconds"]) for c,a,b in zip(cases,before,after)]
results=json.loads((here / "transcript.json").read_text())
assert len(results)==6
with sqlite3.connect("file:"+str(here/"orders.sqlite")+"?mode=ro",uri=True) as db:
    assert db.execute("SELECT COUNT(*) FROM orders").fetchone()==(3,)
template=(here / "presentation.html.in").read_text()
for key,value in {
    "logo":data(assets/"mark.svg"),"glass":data(assets/"glass.webp"),
    "latin":data(fonts/"onest-latin-wght-normal.woff2"),
    "cyr":data(fonts/"onest-cyrillic-wght-normal.woff2"),
    "wasm":data(sqljs/"dist/sql-wasm-browser.wasm"),
    "db":data(here/"orders.sqlite"),
    "sqljs":(sqljs/"dist/sql-wasm-browser.js").read_text().replace("</script",r"<\/script"),
    "cases":js(records),"transcript":js(results),
    "licenses":escape((assets/"licenses/onest.txt").read_text()+"\n\nSQL.js\n"+(sqljs/"LICENSE").read_text())
}.items():
    assert "@@"+key+"@@" in template
    template=template.replace("@@"+key+"@@",value)
(here/"CloserAI.html").write_text(template)
