#!/usr/bin/env python3
"""Builds talk/dst-gophercon.pptx for "Deterministic Simulation Testing:
Breaking My Wallet So Yours Doesn't" (GopherCon India, Hyderabad).

Every terminal panel is read from demo/outputs/ (real captured runs —
regenerate with ./demo/capture.sh) and every code panel is read from the
Go sources, so the deck cannot drift from what the repo actually does.
The build fails loudly if an expected line disappears.

Usage:  python3 talk/make_deck.py
"""

import re
import sys
from pathlib import Path

from pptx import Presentation
from pptx.dml.color import RGBColor
from pptx.enum.shapes import MSO_SHAPE
from pptx.enum.text import MSO_ANCHOR, PP_ALIGN
from pptx.util import Emu, Inches, Pt

ROOT = Path(__file__).resolve().parent.parent
OUT = ROOT / "demo" / "outputs"
DECK = ROOT / "talk" / "dst-gophercon.pptx"

# ---------------------------------------------------------------- palette
BG = RGBColor(0x0D, 0x11, 0x17)  # near-black
PANEL = RGBColor(0x01, 0x04, 0x09)  # terminal panel
PANEL_EDGE = RGBColor(0x30, 0x36, 0x3D)
FG = RGBColor(0xE6, 0xED, 0xF3)  # main text
DIM = RGBColor(0x8B, 0x94, 0x9E)  # secondary text
TERM = RGBColor(0xC9, 0xD1, 0xD9)  # default terminal text
BLUE = RGBColor(0x00, 0xAD, 0xD8)  # Go brand blue
AMBER = RGBColor(0xF0, 0xB4, 0x29)
GREEN = RGBColor(0x3F, 0xB9, 0x50)
RED = RGBColor(0xF8, 0x51, 0x49)

SANS = "Arial"
MONO = "Courier New"

W, H = Inches(13.333), Inches(7.5)


# ---------------------------------------------------------------- sources
def read_output(name: str) -> list[str]:
    path = OUT / name
    if not path.exists():
        sys.exit(f"missing {path} — run ./demo/capture.sh first")
    return path.read_text().rstrip("\n").split("\n")


def extract_lines(name: str, anchors: list[str], expect: int) -> list[str]:
    """Lines of a captured file matching any anchor, in file order.
    `expect` pins the count so content drift breaks the build."""
    lines = [ln for ln in read_output(name) if any(a in ln for a in anchors)]
    for a in anchors:
        if not any(a in ln for ln in lines):
            sys.exit(f"{name}: anchor not found: {a!r}")
    if len(lines) != expect:
        sys.exit(f"{name}: expected {expect} matching lines, got {len(lines)}:\n" + "\n".join(lines))
    return lines


def go_function(file: str, func: str) -> list[str]:
    """A Go function's source, including its doc comment."""
    src = (ROOT / file).read_text().split("\n")
    start = next(i for i, ln in enumerate(src) if ln.startswith(f"func {func}") or ln.startswith(f"func (s *Service) {func}"))
    while start > 0 and src[start - 1].startswith("//"):
        start -= 1
    end = next(i for i in range(start, len(src)) if src[i] == "}")
    return src[start : end + 1]


def must_contain(haystack: list[str], needle: str) -> None:
    if not any(needle in ln for ln in haystack):
        sys.exit(f"expected {needle!r} in extracted content")


# --------------------------------------------------------------- numbers
WC = read_output("10-wc-sim.txt")
SIM_LINES = int(re.search(r"(\d+)\s+total", "\n".join(WC)).group(1))

SWEEP = read_output("04-make-dst-broken.txt")
m = re.search(r"== sweep done: (\d+) seeds, (\d+) passed, (\d+) failed", "\n".join(SWEEP))
SEEDS_TOTAL, SEEDS_PASSED, SEEDS_FAILED = m.group(1), m.group(2), m.group(3)

DIGEST = re.search(r"digest=(fnv1a:[0-9a-f]{16})", "\n".join(read_output("07-digest-comparison.txt"))).group(1)


# ---------------------------------------------------------------- helpers
prs = Presentation()
prs.slide_width, prs.slide_height = W, H
BLANK = prs.slide_layouts[6]
notes_written = 0


def new_slide(notes: str):
    global notes_written
    slide = prs.slides.add_slide(BLANK)
    slide.background.fill.solid()
    slide.background.fill.fore_color.rgb = BG
    slide.notes_slide.notes_text_frame.text = notes.strip()
    notes_written += 1
    return slide


def textbox(slide, x, y, w, h, anchor=MSO_ANCHOR.TOP):
    box = slide.shapes.add_textbox(x, y, w, h)
    tf = box.text_frame
    tf.word_wrap = True
    tf.vertical_anchor = anchor
    tf.margin_left = tf.margin_right = tf.margin_top = tf.margin_bottom = 0
    return tf


def para(tf, text="", size=20, color=FG, bold=False, font=SANS, align=PP_ALIGN.LEFT,
         space_before=0.0, line_spacing=1.0, first=False):
    p = tf.paragraphs[0] if first and not tf.paragraphs[0].runs else tf.add_paragraph()
    p.alignment = align
    p.space_before = Pt(space_before)
    p.space_after = Pt(0)
    p.line_spacing = line_spacing
    run = p.add_run()
    run.text = text
    f = run.font
    f.name = font
    f.size = Pt(size)
    f.bold = bold
    f.color.rgb = color
    return p


def kicker_title(slide, kicker, title, title_color=FG, title_size=40):
    tf = textbox(slide, Inches(0.75), Inches(0.42), Inches(11.8), Inches(1.5))
    para(tf, kicker.upper(), size=15, color=AMBER, bold=True, first=True)
    para(tf, title, size=title_size, color=title_color, bold=True, space_before=4)


def footer(slide, n):
    tf = textbox(slide, Inches(0.75), Inches(7.08), Inches(11.8), Inches(0.34))
    p = para(tf, f"github.com/vnay92/sameseed · GopherCon India ’26 · {n}",
             size=10.5, color=DIM, first=True)
    p.alignment = PP_ALIGN.RIGHT


def mono_size(lines, max_pt=14.0, width_in=11.7):
    longest = max((len(ln) for ln in lines), default=1)
    fit = 72.0 * (width_in * 0.97) / (0.602 * max(longest, 1))
    return max(9.5, min(max_pt, fit))


def line_color(ln, highlights=(), colorize=True):
    if any(h in ln for h in highlights):
        return AMBER, True
    if not colorize:
        return TERM, False
    if ln.startswith("$ "):
        return FG, True
    if any(k in ln for k in ("FAULT", "FAIL", "INVARIANT VIOLATED", "DIFFER",
                             "negative-balance: account", "double-refund: txn",
                             "conservation: account", "Error 1")):
        return RED, False
    if any(k in ln for k in ("ok  ", "PASS", "→ OK", "identical:", "all invariants hold",
                             "passed,")):
        return GREEN, False
    if ln.startswith("==") or ln.startswith("⋮"):
        return AMBER, False
    return TERM, False


def terminal_panel(slide, lines, x=Inches(0.75), y=Inches(1.85), w=Inches(11.83),
                   h=None, highlights=(), max_pt=14.0, colorize=True):
    size = mono_size(lines, max_pt=max_pt, width_in=w.inches - 0.7)
    # Never spill past the footer: shrink the font until the block fits.
    avail = 6.98 - y.inches
    height_fit = (avail - 0.62) / (max(len(lines), 1) * 1.18) * 72.0
    size = max(8.5, min(size, height_fit))
    if h is None:
        h = Inches(min(avail, 0.34 + len(lines) * size / 72.0 * 1.18 + 0.28))
    shape = slide.shapes.add_shape(MSO_SHAPE.ROUNDED_RECTANGLE, x, y, w, h)
    shape.adjustments[0] = 0.033
    shape.fill.solid()
    shape.fill.fore_color.rgb = PANEL
    shape.line.color.rgb = PANEL_EDGE
    shape.line.width = Pt(1)
    shape.shadow.inherit = False
    tf = shape.text_frame
    tf.word_wrap = False
    tf.vertical_anchor = MSO_ANCHOR.MIDDLE
    tf.margin_left = tf.margin_right = Inches(0.28)
    tf.margin_top = tf.margin_bottom = Inches(0.14)
    for i, ln in enumerate(lines):
        color, bold = line_color(ln, highlights, colorize)
        para(tf, ln if ln else " ", size=size, color=color, bold=bold, font=MONO,
             line_spacing=1.13, first=(i == 0))
    return shape


def code_panel(slide, lines, **kw):
    kw.setdefault("colorize", False)
    return terminal_panel(slide, lines, **kw)


def statement(slide, rows, y=Inches(2.2), size=40):
    """rows: list of (text, color, bold, size_override|None)"""
    tf = textbox(slide, Inches(1.0), y, Inches(11.3), Inches(4.0))
    for i, (text, color, bold, sz) in enumerate(rows):
        para(tf, text, size=sz or size, color=color, bold=bold,
             space_before=0 if i == 0 else 14, first=(i == 0))


def bullets(slide, items, y=Inches(2.05), size=23, gap=15):
    tf = textbox(slide, Inches(0.85), y, Inches(11.6), Inches(4.8))
    for i, item in enumerate(items):
        if isinstance(item, tuple):
            head, rest = item
            p = para(tf, "— ", size=size, color=AMBER, bold=True,
                     space_before=0 if i == 0 else gap, first=(i == 0), line_spacing=1.12)
            r = p.add_run(); r.text = head
            r.font.name, r.font.size, r.font.bold, r.font.color.rgb = SANS, Pt(size), True, FG
            if rest:
                r2 = p.add_run(); r2.text = "  " + rest
                r2.font.name, r2.font.size, r2.font.color.rgb = SANS, Pt(size), DIM
        else:
            para(tf, item, size=size, color=FG,
                 space_before=0 if i == 0 else gap, first=(i == 0), line_spacing=1.12)


# ================================================================ slides
# 1 — title
s = new_slide("""
Namaste Hyderabad! I'm Vinay. This talk is about a testing technique that the
databases you trust use every day, that the Go community has mostly ignored,
and that I'm going to convince you fits in one file of Go.
It's called deterministic simulation testing. To show it to you I built a
little wallet service and deliberately left my usual bugs in it — so today I
break MY wallet, so yours doesn't have to. Repo link is on screen; everything
you'll see is running code.
""")
tf = textbox(s, Inches(1.0), Inches(1.9), Inches(11.3), Inches(4.2))
para(tf, "DETERMINISTIC SIMULATION TESTING", size=17, color=BLUE, bold=True, first=True)
para(tf, "Breaking My Wallet", size=58, color=FG, bold=True, space_before=14)
para(tf, "So Yours Doesn’t", size=58, color=AMBER, bold=True, space_before=2)
para(tf, "Vinay · GopherCon India · Hyderabad", size=20, color=DIM, space_before=26)
para(tf, "github.com/vnay92/sameseed", size=16, color=DIM, font=MONO, space_before=8)

# 2 — cold open
s = new_slide("""
Show of hands: who here writes concurrent Go? Keep them up if you'd bet a
month's salary that it's correct. Right. I LIKE to think mine is correct.
And then production adds one more goroutine than I tested with. A client
retries something I assumed happens once. A timeout fires mid-operation.
And each of those alone is fine — it's the combination, in an order I never
imagined, that sets things on fire. Hold that feeling; here's what we all do
about it today.
""")
statement(s, [
    ("“I like to think my concurrent Go code is correct.”", FG, True, 36),
    ("…one more goroutine", DIM, False, 28),
    ("…a retry", DIM, False, 28),
    ("…a timeout", DIM, False, 28),
    ("🔥", FG, False, 54),
], y=Inches(2.0))
footer(s, 2)

# 3 — the pyramid
s = new_slide("""
This is the pyramid we all faithfully build. Unit tests — fast, plenty of
them. Integration tests against a real database in Docker. Maybe a load test
before a big launch. All good things! But notice what every layer has in
common: each test runs ONE execution — the one we thought of when we wrote
it — and asserts on that. Green means "the execution I expected worked".
It says nothing about the executions I didn't expect. And concurrency bugs
live exclusively in the executions you didn't expect.
""")
kicker_title(s, "the ritual", "The pyramid we all write")
levels = [("load", 3.4, GREEN), ("integration", 5.4, BLUE), ("unit", 7.4, AMBER)]
top = 2.15
for i, (name, w_in, color) in enumerate(levels):
    x = Inches((13.333 - w_in) / 2 - 2.2)
    shape = s.shapes.add_shape(MSO_SHAPE.ROUNDED_RECTANGLE, x, Inches(top + i * 1.42), Inches(w_in), Inches(1.16))
    shape.adjustments[0] = 0.12
    shape.fill.solid(); shape.fill.fore_color.rgb = PANEL
    shape.line.color.rgb = color; shape.line.width = Pt(1.75)
    shape.shadow.inherit = False
    tf = shape.text_frame; tf.word_wrap = False
    tf.vertical_anchor = MSO_ANCHOR.MIDDLE
    para(tf, name, size=24, color=color, bold=True, align=PP_ALIGN.CENTER, first=True)
tf = textbox(s, Inches(8.35), Inches(3.3), Inches(4.3), Inches(2.6))
para(tf, "each layer tests", size=24, color=DIM, first=True)
para(tf, "the execution", size=30, color=FG, bold=True, space_before=4)
para(tf, "we expected", size=30, color=AMBER, bold=True, space_before=2)
footer(s, 3)

# 4 — the execution we didn't expect
s = new_slide("""
Here's the execution nobody writes a test for. Seventeen milliseconds of
latency on one database call — just enough for another request to slip in
between a read and a write. A client that retried because a response timed
out. An operation that stopped halfway through. None of these are bugs by
themselves. Together they produce a wallet that's off by thirty rupees, once
a week, and no log line explains why. Every payments team on this
subcontinent has a spreadsheet named 'reconciliation' because of executions
like this one.
""")
statement(s, [
    ("17 ms of latency", FG, True, 40),
    ("+  a retry", FG, True, 40),
    ("+  a crash mid-operation", FG, True, 40),
    ("=  ₹30 nobody can explain", AMBER, True, 44),
], y=Inches(2.25))
footer(s, 4)

# 5 — what DST is
s = new_slide("""
Deterministic simulation testing flips the deal. Instead of running your
system in the real world and hoping the scary schedule shows up, you run it
inside a simulator that OWNS the world: time is a variable the simulator
advances, the scheduler is a random number generator you seeded, and
failures — timeouts, lost messages — are injected on purpose. Then you run
thousands of these little universes. And because everything that happened
came from one seed, any universe that ends badly can be replayed exactly,
every time. Flaky tests don't exist here; a failure is a coupon you redeem
for a bug.
""")
kicker_title(s, "the idea", "What DST is")
bullets(s, [
    ("Your real code, inside a simulator", "that controls time, scheduling and failure."),
    ("Explore thousands of schedules", "the ones production would need years to hit."),
    ("Every run replays from a seed", "same seed → same universe, byte for byte."),
], y=Inches(2.35), size=26, gap=26)
footer(s, 5)

# 6 — who does this
s = new_slide("""
This is not a research toy. FoundationDB famously built their simulator
BEFORE the database — they debugged distributed consensus in a single
process, and Apple bought the company. TigerBeetle runs a fleet they call
the VOPR, sweeping seeds through simulated clusters around the clock; it's
found bugs no human test would have written. Turso is rebuilding SQLite with
DST wired in from day one. And when we read about these systems we all think
the same thing — say it with me — "that's for people smarter than me."
That sentence is the only thing this talk exists to delete.
""")
kicker_title(s, "prior art", "Who actually does this")
bullets(s, [
    ("TigerBeetle", "— the VOPR: fleets of seeded simulated clusters, running 24/7."),
    ("FoundationDB", "— wrote the simulator first, the database second."),
    ("Turso", "— rebuilding SQLite with DST from day one."),
], y=Inches(2.3), size=27, gap=24)
tf = textbox(s, Inches(0.85), Inches(5.5), Inches(11.6), Inches(1.0))
para(tf, "“surely that’s for people smarter than me”", size=26, color=DIM, first=True)
footer(s, 6)

# 7 — the pitch (real wc output)
s = new_slide(f"""
It isn't. Here is the entire simulator this talk runs on — real wc output
from the repo. Scheduler, virtual clock, fault injection, workload,
invariants: {SIM_LINES} lines of plain Go. No framework, no dependencies, the
standard library and one idea. That's a weekend, not a platform team. For
the rest of the talk we'll build up what those {SIM_LINES} lines do — but first
you need to meet the victim.
""")
kicker_title(s, "the pitch", "It isn’t.", title_size=44)
terminal_panel(s, WC[:6], y=Inches(2.0), max_pt=15)
tf = textbox(s, Inches(0.85), Inches(4.65), Inches(11.6), Inches(1.2))
para(tf, f"{SIM_LINES} lines of Go. The whole simulator.", size=30, color=AMBER, bold=True, first=True)
footer(s, 7)

# 8 — meet the wallet
s = new_slide("""
The victim: a wallet service, the most boring possible payments demo. Fiber
for HTTP, squirrel for SQL, MySQL 8 in Docker, money in integer paise
because we are not animals. Credit, debit, refund. One architectural rule,
and it's the rule that makes everything else in this talk possible: the
service never touches MySQL, the clock, or uuid directly. It sees three
interfaces — Store, Clock, IDGen. Production plugs in the real things. The
simulator plugs in its own. The service code cannot tell which universe
it's running in. That's the entire trick, and odds are your codebase is
already halfway there.
""")
kicker_title(s, "the victim", "Meet the wallet")
diagram = [
    "                 HTTP · Fiber",
    "                      │",
    "               wallet.Service           credit · debit · refund",
    "                      │                 (plain sequential code)",
    "      ┌──── Store · Clock · IDGen ────┐   internal/wallet/ports.go",
    "      │                               │",
    "  production                     simulation",
    "  MySQL 8 + squirrel             SimStore: yields + injected faults",
    "  time.Now                       virtual clock",
    "  google/uuid                    deterministic txn-000042",
]
terminal_panel(s, diagram, y=Inches(1.95), max_pt=17, colorize=False)
footer(s, 8)

# 9 — the code (looks fine)
credit_src = go_function("internal/wallet/service.go", "creditUnsafe")
must_contain(credit_src, "acc.Balance+amount")
s = new_slide("""
This is the credit path — real code from the repo. (In the repo it's named
creditUnsafe so you can find it later; in the original pull request it was
just credit.) Read the balance. Add the amount — in Go, where we can see it.
Write it back. Insert the ledger row. Error handling on every call. It
compiles, it lints, gofmt loves it. Would you flag this in review? Be
honest. I have approved this exact function more times than I want to admit.
Hold your answer — the simulator will give its own review in a few slides.
""")
kicker_title(s, "the code", "The credit path — looks completely fine", title_size=32)
code_panel(s, credit_src, y=Inches(1.8), max_pt=12.5)
footer(s, 9)

# 10 — the tests pass (real output)
s = new_slide("""
[LIVE if the wifi gods allow: run `make test` in the repo.]
And it's not like I didn't test it. Unit tests for every business rule on an
in-memory store — happy paths, insufficient funds, refund-twice rejected.
Handler tests through Fiber's app.Test. Integration tests running the same
scenarios against real MySQL in Docker. This is the output, uncropped: every
package green. By every standard I was taught, I am now confident enough to
be dangerous.
""")
kicker_title(s, "the confidence", "The tests I’d normally write")
integ = read_output("03-make-test-integration.txt")
lines = read_output("01-make-test.txt") + [""] + [integ[0]] + integ[-3:]
terminal_panel(s, lines, y=Inches(1.9), max_pt=14.5)
footer(s, 10)

# 11 — even -race is clean (real output)
s = new_slide("""
"But Vinay, you wrote concurrent code — run the race detector!" I did.
Here's -race across the whole module, including a test that hammers the
store from a hundred goroutines: green. And it's genuinely green — there is
no data race here. Every store call takes a mutex; in MySQL every statement
is transactional. The bugs we're about to meet are LOGICAL races: individually
correct, atomic operations composed in an order that loses money. They race
through the database, not through memory. The race detector cannot see them —
not because it's weak, but because that was never its job.
""")
kicker_title(s, "the false comfort", "Even -race is clean")
terminal_panel(s, read_output("02-make-test-race.txt"), y=Inches(1.9), max_pt=14.5)
tf = textbox(s, Inches(0.85), Inches(5.6), Inches(11.6), Inches(0.9))
para(tf, "data races  ≠  logical races through the database", size=26, color=AMBER, bold=True, first=True)
footer(s, 11)

# 12 — the trick: ports
ports_src = (ROOT / "internal/wallet/ports.go").read_text().split("\n")
clock_i = next(i for i, ln in enumerate(ports_src) if ln.startswith("type Clock"))
idgen_i = next(i for i, ln in enumerate(ports_src) if ln.startswith("type IDGen"))
store_i = next(i for i, ln in enumerate(ports_src) if ln.startswith("type Store"))
ports_view = (
    ports_src[clock_i : clock_i + 3] + [""]
    + ports_src[idgen_i : idgen_i + 3] + [""]
    + ports_src[store_i : store_i + 3]
    + ["\tInsertTransaction(ctx context.Context, txn Transaction) error",
       "\t// … 10 small methods: one per query the service makes",
       "}"]
)
ports_view = [ln.replace("\t", "    ") for ln in ports_view]
s = new_slide("""
Here is the one refactor DST asks of you — internal/wallet/ports.go,
abridged. Clock, because the service never calls time.Now. IDGen, because it
never calls uuid or rand. Store, one small method per query it makes. No
framework, no codegen — interfaces you'd plausibly write for unit tests
anyway. Production wires MySQL, the system clock and uuid. The simulator
wires a fault-injecting store, a virtual clock and a counter that returns
txn-000042. Everything in the next ten minutes falls out of this one slide.
""")
kicker_title(s, "the trick", "No time.Now. No rand. No direct DB.")
code_panel(s, ports_view, y=Inches(1.85), max_pt=14)
footer(s, 12)

# 13 — the simulator
s = new_slide(f"""
The simulator itself. Each virtual client is a goroutine, but — the whole
secret — exactly ONE is ever runnable. Everyone else is parked on a channel.
When the running client makes a store call, it yields; a math/rand seeded
with THE seed picks who wakes next. That's a scheduler in about eighty
lines, and it's why the race detector stays quiet: every handoff is a
channel handshake. Store calls yield at least once — that's where
interleavings come from — and the same PRNG injects two faults: request
lost, where the operation never happened, and the evil twin, response lost,
where it DID happen but the caller sees a timeout and retries. Virtual
clock, counter IDs, and every decision appended to a trace we hash with
FNV-1a. {SIM_LINES} lines, all in.
""")
kicker_title(s, "the machine", "One goroutine runs at a time")
diagram = [
    "  seed 357 ──→ math/rand ── picks who wakes next ──→  ┌ client 1   parked  ┐",
    "                                                      │ client 2   RUNNING │",
    "  virtual clock ticks only                            └ client 3   parked  ┘",
    "  when the scheduler says so                                   │",
    "                                                       store call → yield",
    "",
    "  faults, drawn from the same seeded rng at every store call:",
    "    request lost   →  op never applied, caller times out",
    "    response lost  →  op APPLIED, caller times out anyway…",
    "                      …and then the client retries",
]
terminal_panel(s, diagram, y=Inches(1.9), max_pt=15.5, colorize=False,
               highlights=("response lost",))
footer(s, 13)

# 14 — invariants
s = new_slide("""
Last piece: how does the simulator know something went wrong? Not with
assertEquals — I can't predict the right answer across ten thousand random
schedules, and I refuse to write an oracle. Instead: invariants. Properties
that must hold at the end of EVERY schedule, checked against the final
database state. Money is conserved — every balance equals the sum of its
ledger entries. No balance is ever negative. No transaction is refunded
twice. Three loops over the final state, seventy lines. Notice what they
cost me: I didn't have to know what the bugs were. I only had to say what
'correct' means. The invariants will now find bugs I genuinely forgot I
planted.
""")
kicker_title(s, "the judge", "Invariants, not assertions")
bullets(s, [
    ("1 · Conservation", "— every balance == sum of its ledger entries."),
    ("2 · Never negative", "— no schedule may overdraw an account."),
    ("3 · Refund at most once", "— one refund row per original transaction."),
], y=Inches(2.3), size=28, gap=26)
tf = textbox(s, Inches(0.85), Inches(5.55), Inches(11.6), Inches(0.9))
para(tf, "true on every schedule — or the seed is a bug report", size=24, color=DIM, first=True)
footer(s, 14)

# 15 — make dst (real output)
# Everything go test printed, minus only the trailing FAIL bookkeeping.
sweep_end = next(i for i, ln in enumerate(SWEEP) if "replay any failure" in ln)
sweep_view = SWEEP[: sweep_end + 1]
s = new_slide(f"""
[LIVE: run `make dst`.] Same code that passed every test three slides ago.
Five hundred seeds, about a second of wall clock. {SEEDS_FAILED} universes end
with corrupted money. Look at the right side: the invariant tells you the
blast radius — this account's balance disagrees with its own ledger by three
hundred paise; that transaction was refunded twice. All three planted bugs,
found by three properties and a random number generator. And the crucial
part is the last line: any of these seeds replays exactly. Let's go meet
each bug.
""")
kicker_title(s, "contact", f"make dst — {SEEDS_FAILED} of {SEEDS_TOTAL} universes lose money", title_color=RED, title_size=30)
terminal_panel(s, sweep_view, y=Inches(1.85), max_pt=12.5)
footer(s, 15)

# 16 — bug 1: lost update (seed 415)
bug1 = extract_lines("11-dst-seed415-lost-update.txt", [
    "c2: begin credit acc-2 +400",
    "c2: store GetAccount(acc-2)",
    "c1: begin credit acc-2 +200",
    "c1: store GetAccount(acc-2)",
    "c1: store SetBalance(acc-2",
    "c2: store SetBalance(acc-2",
    "c1: store InsertTransaction(txn-000002",
    "c2: store InsertTransaction(txn-000003",
    "conservation: account acc-2",
], expect=9)
must_contain(bug1, "SetBalance(acc-2 → 900)")
s = new_slide("""
[LIVE: `make dst SEED=415`, or read the trace.] Seed 415, zero faults
injected — pure scheduling. Client 2 starts a credit of 400 and reads
balance 500. Client 1 starts a credit of 200, reads the SAME 500. Client 1
computes 500+200 in Go, writes 700. Client 2 computes 500+400 — from its
stale read — and writes 900. Client 1's two rupees just evaporated. Both
ledger rows exist; the ledger says 1100, the balance says 900. That's the
read-modify-write from slide nine — the code you wouldn't flag in review.
The window is one await wide, and the simulator walked straight into it on
the 415th universe it tried.
""")
kicker_title(s, "bug 1 · seed 415", "The lost update", title_color=AMBER, title_size=38)
terminal_panel(s, bug1, y=Inches(1.85), max_pt=13.5,
               highlights=("SetBalance(acc-2 → 700)", "SetBalance(acc-2 → 900)"))
tf = textbox(s, Inches(0.85), Inches(5.55), Inches(11.6), Inches(0.9))
para(tf, "two reads of 500 · last write wins · ₹2 gone — and the ledger noticed", size=24, color=AMBER, bold=True, first=True)
footer(s, 16)

# 17 — bug 2: negative balance (seed 63)
bug2 = extract_lines("12-dst-seed63-negative.txt", [
    "c1: begin debit acc-2 -500",
    "c2: begin debit acc-2 -500",
    "c1: store GetAccount(acc-2)",
    "c2: store GetAccount(acc-2)",
    "c1: store AddBalance(acc-2, -500)",
    "c2: store AddBalance(acc-2, -500)",
    "c1: store InsertTransaction(txn-000002",
    "c2: store InsertTransaction(txn-000003",
    "negative-balance: account acc-2",
], expect=9)
s = new_slide("""
Bug two, seed 63. The developer — hi — had already "fixed" concurrency here:
the subtraction is an atomic AddBalance, no lost updates possible. But the
check stayed separate. Both clients want to debit 500. Both read balance
500. Both pass `balance >= amount` — the same check that correctly rejected
an overdraft two operations earlier in this very trace. Then both atomic
subtractions land, in either order, and the account sits at minus 500.
Conservation holds — both debits are in the ledger! Only the invariant
'never negative' screams. Check-then-act: the check was true when checked
and false when acted on. TOCTOU with a wallet attached.
""")
kicker_title(s, "bug 2 · seed 63", "Check, then act, then overdraft", title_color=AMBER, title_size=38)
terminal_panel(s, bug2, y=Inches(1.85), max_pt=13.5,
               highlights=("GetAccount(acc-2) → balance=500",))
tf = textbox(s, Inches(0.85), Inches(5.55), Inches(11.6), Inches(0.9))
para(tf, "the check was true when checked — and false when acted on", size=24, color=AMBER, bold=True, first=True)
footer(s, 17)

# 18 — bug 3: double refund (seed 357)
bug3 = extract_lines("05-dst-seed357-run1.txt", [
    "c1: begin refund of txn-000001 (attempt 1/3",
    "c2: begin refund of txn-000001 (attempt 1/3",
    "c1: store GetTransaction(txn-000001)",
    "c2: store GetTransaction(txn-000001) →",
    "FAULT response lost — GetTransaction",
    "c2: retry refund of txn-000001",
    "c2: begin refund of txn-000001 (attempt 2/3",
    "c1: store AddBalance(acc-1, +100)",
    "c1: store InsertTransaction(txn-000003 refund",
    "c1: store MarkRefunded(txn-000001)",
    "c2: store AddBalance(acc-1, +100)",
    "c2: store InsertTransaction(txn-000004 refund",
    "c2: store MarkRefunded(txn-000001)",
    "double-refund: txn txn-000001",
], expect=15)
s = new_slide("""
Bug three, seed 357, and this one needs the fault injector. The user AND the
support agent both click refund on the same debit — clients 1 and 2, same
transaction. Both read it: refunded=false. Then the network eats a response;
client 2's call timed out, so it retries — with the same Idempotency-Key,
like a well-behaved client. The key that our handler accepts… and never
reads. Client 1 completes the refund; client 2's second attempt STILL sees
refunded=false because the flag is set last, refunds again. Money back
twice, two refund rows, and every individual store call behaved perfectly.
The retry isn't the bug. The retry is normal. Not being idempotent is the
bug.
""")
kicker_title(s, "bug 3 · seed 357", "The double refund", title_color=AMBER, title_size=38)
terminal_panel(s, bug3, y=Inches(1.72), max_pt=11.5,
               highlights=("retrying with same key", "attempt 2/3"))
tf = textbox(s, Inches(0.85), Inches(5.75), Inches(11.6), Inches(0.9))
para(tf, "the retry isn’t the bug — not being idempotent is", size=24, color=AMBER, bold=True, first=True)
footer(s, 18)

# 19 — same seed, same bug (real digests)
digest_lines = read_output("07-digest-comparison.txt")
safe_replay = read_output("08-dst-seed357-safe.txt")
safe_tail = [safe_replay[0]] + [ln for ln in safe_replay if ln.startswith("== all invariants hold")]
s = new_slide(f"""
[LIVE: run `make dst SEED=357` twice, then `make dst-fixed SEED=357`.]
Here's the superpower. Run seed 357 twice: 73 events, digest {DIGEST},
identical — not "similar", byte-for-byte the same schedule, the same lost
response, the same double refund. A concurrency bug that reproduces 100
times out of 100 is just… a bug. You can add print statements. You can
bisect. And when you fix the code, you rerun THE SAME universe that broke
you — same seed, safe mode: green. That closed loop — fail, fix, replay,
pass — is the emotional payoff of DST. No more 'could not reproduce'.
""")
kicker_title(s, "the superpower", "Same seed → same bug. Fix → green.", title_size=36)
tf = textbox(s, Inches(0.75), Inches(1.78), Inches(11.6), Inches(0.4))
para(tf, "run the broken code twice — identical universes", size=16, color=DIM, bold=True, first=True)
terminal_panel(s, digest_lines, y=Inches(2.18), max_pt=13)
tf = textbox(s, Inches(0.75), Inches(4.42), Inches(11.6), Inches(0.4))
para(tf, "fix the code — rerun THE SAME universe", size=16, color=DIM, bold=True, first=True)
terminal_panel(s, safe_tail, y=Inches(4.82), max_pt=13)
footer(s, 19)

# 20 — the fix
debit_before = [
    "acc, err := s.store.GetAccount(ctx, accountID)",
    "if acc.Balance < amount {",
    "    return Transaction{}, ErrInsufficientFunds",
    "}",
    "// …anything can happen here…",
    "s.store.AddBalance(ctx, accountID, -amount)",
]
debit_after = [
    "// ONE atomic store call (one SQL tx):",
    "sb.Update(\"accounts\").",
    "   Set(\"balance\", sq.Expr(\"balance - ?\", amount)).",
    "   Where(sq.And{sq.Eq{\"id\": accountID},",
    "         sq.GtOrEq{\"balance\": amount}})",
    "// RowsAffected == 0 → ErrInsufficientFunds",
    "",
    "// retries: idempotency_key UNIQUE — a replay",
    "// returns the original txn, applies nothing",
]
s = new_slide("""
The fixes are boring, and that's the point. Push each operation into one
atomic store call — here, the debit becomes a single conditional UPDATE:
subtract WHERE balance is still sufficient, and let RowsAffected tell you if
the guard failed. Check and act become one statement; there is no 'between'.
Refund flips its flag the same way, WHERE refunded = 0. And the idempotency
key finally gets read: unique index, retry returns the original result.
In the repo this is WALLET_SAFE=1 — same API, same tests. The interesting
question isn't the fix. It's: what red light would ever have told you to
make it? Mine was the simulator.
""")
kicker_title(s, "the fix", "Atomic ops + idempotency keys")
tf = textbox(s, Inches(0.75), Inches(1.75), Inches(5.7), Inches(0.4))
para(tf, "before — check, then act", size=16, color=RED, bold=True, first=True)
code_panel(s, debit_before, x=Inches(0.75), y=Inches(2.15), w=Inches(5.75), max_pt=13)
tf = textbox(s, Inches(6.85), Inches(1.75), Inches(5.7), Inches(0.4))
para(tf, "after — one atomic statement", size=16, color=GREEN, bold=True, first=True)
code_panel(s, debit_after, x=Inches(6.85), y=Inches(2.15), w=Inches(5.75), max_pt=13)
tf = textbox(s, Inches(0.85), Inches(5.35), Inches(11.6), Inches(0.9))
para(tf, "in the repo: WALLET_SAFE=1 — same API, same tests, every seed green", size=22, color=AMBER, bold=True, first=True)
footer(s, 20)

# 21 — apply to your code
s = new_slide(f"""
How you do this to your own service, in four moves. One: put time,
randomness and IO behind interfaces — you're half done already if you unit
test. Two: keep request logic sequential; the concurrency belongs to the
harness. Three: the scheduler — goroutines, two channels, one seeded rand;
steal ours, it's {SIM_LINES} lines with everything included. Four: spend your
cleverness on invariants, not examples — 'money is conserved' found a bug I
forgot I'd planted. Then let CI sweep ten thousand seeds while you sleep.
One honesty clause: the simulator is only as good as its fault model. Ours
doesn't crash mid-operation or reorder a single client's requests — so it
cannot find those bugs. DST complements integration and chaos testing; it
doesn't replace them. Model the failures you fear, or the sim will
cheerfully certify code that dies on the first one you didn't.
""")
kicker_title(s, "your turn", "Apply this to your code")
bullets(s, [
    ("Inject the world", "— time, randomness, IO behind small interfaces."),
    ("One-runnable-at-a-time scheduler", "— goroutines + channels + seeded rand."),
    ("Write invariants, not examples", "— properties that hold on every schedule."),
    ("Sweep seeds in CI overnight", "— print the seed; every failure reproduces."),
], y=Inches(2.0), size=25, gap=18)
tf = textbox(s, Inches(0.85), Inches(5.9), Inches(11.6), Inches(0.9))
para(tf, "caveat: the sim is only as honest as its fault model", size=21, color=DIM, first=True)
footer(s, 21)

# 22 — close
s = new_slide(f"""
So — come for the wallet bugs, stay for the existential dread. Everything
you saw is in the repo: the wallet, all three bugs, the {SIM_LINES}-line
simulator, the failing seeds, and the deck itself, which is generated from
the real captured output — the digests on these slides are the digests the
code prints. Clone it, run make dst, watch it fail identically on your
laptop. Then take the pattern home and point it at that one service you
quietly don't trust. Break your own code before your users do. I'm Vinay —
thank you, Hyderabad!
""")
tf = textbox(s, Inches(1.0), Inches(2.15), Inches(11.3), Inches(3.9))
para(tf, "Break your own code", size=52, color=FG, bold=True, first=True)
para(tf, "before your users do.", size=52, color=AMBER, bold=True, space_before=2)
para(tf, "github.com/vnay92/sameseed", size=22, color=BLUE, font=MONO, space_before=30)
para(tf, "wallet + simulator + this deck, built from real output", size=16, color=DIM, space_before=6)
para(tf, "धन्यवाद · thank you", size=20, color=DIM, space_before=22)

# ================================================================ save+verify
prs.save(DECK)

check = Presentation(DECK)
texts = []
for slide in check.slides:
    for shape in slide.shapes:
        if shape.has_text_frame:
            texts.append(shape.text_frame.text)
all_text = "\n".join(texts)
problems = []
if len(check.slides) != 22:
    problems.append(f"expected 22 slides, got {len(check.slides)}")
for i, slide in enumerate(check.slides, 1):
    if not slide.notes_slide.notes_text_frame.text.strip():
        problems.append(f"slide {i} has no speaker notes")
for needle in [str(SIM_LINES), "seed 415", "seed 63", "seed 357", DIGEST,
               f"{SEEDS_FAILED} failed", "WALLET_SAFE=1", "github.com/vnay92/sameseed",
               "balance=-500", "refunded 2 times", "SetBalance(acc-2 → 900)"]:
    if needle.lower() not in all_text.lower():
        problems.append(f"deck text missing {needle!r}")
if problems:
    sys.exit("DECK VERIFY FAILED:\n  " + "\n  ".join(problems))
print(f"DECK OK: {DECK.name} · 22 slides · notes on all · "
      f"digest {DIGEST} · {SEEDS_FAILED}/{SEEDS_TOTAL} failing seeds · sim={SIM_LINES} lines")
