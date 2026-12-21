// Package page holds what the plugin's pages share: the head with HolyArrs'
// theme, and the template helpers.
package page

import (
	"encoding/json"
	"fmt"
	"html/template"
	"path"
	"strings"

	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/media"
)

// Funcs are the template helpers.
var Funcs = template.FuncMap{
	"base":  path.Base,
	"codec": media.CodecName,
	"channels": func(n int) string {
		if s := media.ChannelName(n); s != "" {
			return s
		}
		return fmt.Sprintf("%dch", n)
	},
	"flags": func(t media.Track) string {
		var f []string
		if t.Commentary {
			f = append(f, "commentary")
		}
		if t.HearingImpaired {
			f = append(f, "SDH")
		}
		return strings.Join(f, ", ")
	},
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
}

// HTML answers a page file with b.
func HTML(b []byte) holyarrs.FileAnswer {
	return holyarrs.FileAnswer{Status: 200, Type: "text/html; charset=utf-8", Body: b}
}

// Script answers a script file that hands v to the page. Pages may not fetch
// anything, but they may load their own scripts, so this is how a page gets
// news without loading itself again. The page's load() reads it.
func Script(v any) holyarrs.FileAnswer {
	b, err := json.Marshal(v) // escapes <, > and &
	if err != nil {
		return holyarrs.FileAnswer{Status: 500}
	}
	return holyarrs.FileAnswer{Status: 200, Type: "text/javascript; charset=utf-8", Body: []byte("mm(" + string(b) + ");")}
}

// Live is the script side of Script. load(url, ok, fail) asks once;
// watch(url, show) asks every second while show returns true, and less often
// while HolyArrs doesn't answer. setBar fills a "bar" template.
const Live = `{{define "name"}}<input type="text" class="name" aria-label="Track name" placeholder="No name" maxlength="120" value="{{.Value}}" data-old="{{.Old}}" data-tidy="{{.Tidy}}" data-lang="{{.Lang}}"><small class="was muted" hidden></small>{{end}}
{{define "names"}}<div class="names"{{if not (or .Names .Chapter)}} hidden{{end}}><button class="tidy">Tidy names</button><button class="untidy" hidden>Use original names</button>
{{if .Chapter}}<label><input type="checkbox" class="chapters"{{if .Tidy}} checked{{end}}> Chapter names in English <span class="muted">({{.Chapter}} → {{.ChapterNew}})</span></label>{{end}}<span class="said muted" role="status"></span></div>{{end}}
{{define "live"}}<script>
// A track's name for the plugin: "t" for the tidy one, "~..." for one typed in.
// lang is the language picked for it, "" to keep its own.
function nameSpec(tr, lang) {
  var i = tr.querySelector(".name"), v = i.value.trim();
  if (v === i.dataset.old.trim()) return ["", ""];
  if (v && v === i.dataset.tidy && lang === i.dataset.lang) return ["t", ""];
  var s = "";
  new TextEncoder().encode(v).forEach(function (b) { s += String.fromCharCode(b); });
  return ["", "~" + btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "")];
}
function chapterSpec(card) { var c = card.querySelector(".chapters"); return c && c.checked ? ["c"] : []; }
// canTidy says whether a name box has a tidy name for the language now picked.
function canTidy(i) { var l = i.closest("tr").querySelector(".lang"); return !!i.dataset.tidy && (!l || l.value === i.dataset.lang); }
// namesOf keeps the line under a card's tracks and the hints under its name
// boxes up to date. Its answer has tidy() and original(), which fill the boxes
// and say whether anything changed, and refresh(text).
function namesOf(card) {
  var line = card.querySelector(".names"), boxes = Array.prototype.slice.call(card.querySelectorAll(".name"));
  var chap = card.querySelector(".chapters");
  function plural(n) { return n + " name" + (n === 1 ? "" : "s"); }
  function refresh(text) {
    if (!line) return;
    var left = 0, able = 0, changed = 0;
    boxes.forEach(function (i) {
      var was = i.parentNode.querySelector(".was"), other = i.value.trim() !== i.dataset.old.trim();
      was.hidden = !other;
      was.textContent = i.dataset.old ? "In the file: " + i.dataset.old : "No name in the file";
      if (other) changed++;
      if (canTidy(i)) { able++; if (i.value !== i.dataset.tidy) left++; }
    });
    if (chap) { able++; if (chap.checked) { changed++; } else { left++; } }
    line.hidden = !able && !changed;
    line.querySelector(".tidy").hidden = !able;
    line.querySelector(".tidy").disabled = !left;
    line.querySelector(".untidy").hidden = !changed;
    line.querySelector(".said").textContent = text || (able && !left ? "Names are already tidy." : "");
  }
  // set fills each box with what to(box) answers, and marks those it changed.
  function set(to, chapters, verb) {
    var n = 0, c = false;
    boxes.forEach(function (i) {
      var v = to(i);
      if (v === null || v === i.value) return;
      i.value = v; n++;
      i.classList.remove("flash"); void i.offsetWidth; i.classList.add("flash");
    });
    if (chap && chap.checked !== chapters) { chap.checked = chapters; c = true; }
    refresh(n || c ? verb + " " + (n ? plural(n) : "") + (n && c ? " and " : "") + (c ? "the chapter names" : "") + "." : "");
    return n > 0 || c;
  }
  boxes.forEach(function (i) { i.addEventListener("input", function () { refresh(); }); });
  if (chap) chap.addEventListener("change", function () { refresh(); });
  card.addEventListener("change", function (e) {
    if (!e.target.classList || !e.target.classList.contains("lang")) return;
    // A name tidied for one language is wrong for another.
    var i = e.target.closest("tr").querySelector(".name");
    if (i.value === i.dataset.tidy && !canTidy(i)) i.value = i.dataset.old;
    refresh();
  });
  refresh(boxes.some(function (i) { return i.value !== i.dataset.old; }) ? "Already tidied by your Track names setting." : "");
  return {
    refresh: refresh,
    tidy: function () { return set(function (i) { return canTidy(i) ? i.dataset.tidy : null; }, true, "Tidied"); },
    original: function () { return set(function (i) { return i.dataset.old; }, false, "Put back"); }
  };
}
</script><script>
var got;
function mm(d) { got = d; }
function load(url, ok, fail) {
  var s = document.createElement("script");
  s.onload = function () { var d = got; got = undefined; s.remove(); if (d === undefined) { fail && fail(); } else { ok(d); } };
  s.onerror = function () { s.remove(); fail && fail(); };
  s.src = url + "?n=" + Date.now();
  document.head.appendChild(s);
}
var watching = false;
// Every look is a few calls to HolyArrs, so none are made while nobody sees it.
function later(ask) {
  if (document.hidden) { document.addEventListener("visibilitychange", ask, {once: true}); } else { setTimeout(ask, 2000); }
}
function watch(url, show, lost) {
  if (watching) return;
  watching = true;
  var misses = 0;
  (function ask() {
    load(url, function (d) {
      misses = 0;
      if (show(d)) { later(ask); } else { watching = false; }
    }, function () {
      if (++misses < 8) { setTimeout(ask, 1000 * misses); } else { watching = false; lost(); }
    });
  })();
}
function setBar(el, step, percent) {
  el.hidden = false;
  el.querySelector(".step").textContent = step;
  el.querySelector(".pct").textContent = percent < 0 ? "" : percent + "%";
  var bar = el.querySelector(".bar");
  bar.classList.toggle("wait", percent < 0);
  if (percent < 0) { bar.removeAttribute("aria-valuenow"); } else { bar.setAttribute("aria-valuenow", percent); }
  bar.firstElementChild.style.width = percent < 0 ? "" : percent + "%";
}
</script>{{end}}
{{define "bar"}}<div class="prog" hidden><div class="line"><span class="step"></span><span class="pct"></span></div><div class="bar" role="progressbar" aria-label="Progress" aria-valuemin="0" aria-valuemax="100"><i></i></div></div>{{end}}
`

// Name is a track's name box: what it shows, what the file has, what Tidy
// names would put there, and the new language that tidy name belongs to.
type Name struct{ Value, Old, Tidy, Lang string }

// NewName fills the box for t, which gets language lang ("" keeps its own).
// With tidy on, a name in another language starts out tidied.
func NewName(t media.Track, lang string, tidy bool) Name {
	n := Name{Value: t.Name, Old: t.Name, Lang: lang}
	if lang == "" {
		if t.Untagged {
			return n
		}
		lang = t.Language
	}
	if s, ok := media.TidyName(t, lang, false); ok && s != t.Name {
		n.Tidy = s
		if _, sure := media.TidyName(t, lang, true); tidy && sure {
			n.Value = s
		}
	}
	return n
}

// Names is the line under a file's tracks: the Tidy names button, when some
// track has one, and the chapters' box, when some are in another language.
type Names struct {
	Names               bool
	Chapter, ChapterNew string
	Tidy                bool
}

// NewNames makes it for f and its name boxes.
func NewNames(f *media.File, tidyChapters bool, boxes ...Name) Names {
	n := Names{Chapter: f.ForeignChapter(), Tidy: tidyChapters}
	n.ChapterNew, _ = media.TidyChapter(n.Chapter)
	for _, b := range boxes {
		n.Names = n.Names || b.Tidy != ""
	}
	return n
}

// Head opens every page: theme handling and the shared style.
const Head = `{{define "head"}}<!doctype html><html><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Media Tidy</title>
<script>
(function () {
  function setTheme(t) { document.documentElement.dataset.theme = t; document.documentElement.style.colorScheme = t; }
  setTheme(new URLSearchParams(location.search).get("theme") === "dark" ? "dark" : "light");
  addEventListener("message", function (e) {
    if (e.source === parent && e.data && (e.data.theme === "light" || e.data.theme === "dark")) setTheme(e.data.theme);
  });
})();
</script>
<style>
:root { --fg: var(--ha-text, #1d1d1f); --muted: var(--ha-text-muted, #6e6e73); --card: var(--ha-surface, #f5f5f7);
  --line: var(--ha-line, #d2d2d7); --accent: var(--ha-accent-fill, #d42d24); --on: var(--ha-on-accent, #fff);
  --good: var(--ha-good, #1a7f37); --bad: var(--ha-bad, #c62828); --r: var(--ha-radius, 12px); }
:root[data-theme='dark'] { --fg: var(--ha-text, #f5f5f7); --muted: var(--ha-text-muted, #a1a1a6); --card: var(--ha-surface, #1c1c1e); --line: var(--ha-line, #38383a); }
body { margin: 0; padding: 24px; color: var(--fg); font: 14px/1.45 var(--ha-font, system-ui, sans-serif); }
h1 { font-size: 22px; font-weight: 600; font-family: var(--ha-font-title, inherit); margin: 0 0 4px; }
h1 .logo { width: 26px; height: 26px; margin-right: 10px; vertical-align: -5px; }
h2 { font-size: 15px; margin: 0 0 8px; word-break: break-all; }
h3 { font-size: 13px; margin: 12px 0 4px; color: var(--muted); text-transform: uppercase; letter-spacing: .04em; }
.card { background: var(--card); border: 1px solid var(--line); border-radius: var(--r); padding: 16px; margin: 16px 0; max-width: 960px; }
table { border-collapse: collapse; }
td, th { padding: 4px 8px; border-bottom: 1px solid var(--line); text-align: left; vertical-align: middle; }
th { font-weight: 500; color: var(--muted); font-size: 12px; }
tr.off td.info { opacity: .45; text-decoration: line-through; }
button, a.button { font: inherit; border: 1px solid var(--line); background: transparent; color: var(--fg); border-radius: 8px; padding: 4px 10px; cursor: pointer; text-decoration: none; display: inline-block; }
button.primary, a.primary { background: var(--accent); color: var(--on); border-color: transparent; }
button.mini { padding: 0 6px; }
select { font: inherit; color: var(--fg); background: var(--card); border: 1px solid var(--line); border-radius: 8px; padding: 3px 6px; max-width: 100%; }
input.name { font: inherit; color: var(--fg); background: transparent; border: 1px solid var(--line); border-radius: 8px; padding: 3px 8px; width: 270px; max-width: 100%; box-sizing: border-box; }
.was { display: block; margin: 2px 0 0 9px; font-size: 12px; max-width: 290px; overflow-wrap: anywhere; }
.flash { animation: flash 1.6s ease-out; }
@keyframes flash { from { border-color: var(--good); box-shadow: 0 0 0 3px color-mix(in srgb, var(--good) 45%, transparent); } }
.names { display: flex; flex-wrap: wrap; gap: 6px 14px; align-items: center; margin: 12px 0 0; }
summary { cursor: pointer; }
.muted { color: var(--muted); }
.note { padding: 8px 12px; border-radius: 8px; border: 1px solid var(--line); margin: 12px 0; max-width: 960px; }
.err { color: var(--bad); } .ok { color: var(--good); }
[hidden] { display: none !important; }
.prog { margin: 12px 0 0; }
.prog .line { display: flex; justify-content: space-between; font-size: 13px; margin-bottom: 6px; }
.pct { font-variant-numeric: tabular-nums; color: var(--muted); }
.bar { height: 6px; border-radius: 3px; background: var(--line); overflow: hidden; }
.bar i { display: block; height: 100%; width: 0; border-radius: 3px; background: var(--accent); transition: width .9s linear; }
.bar.wait i { width: 30%; transition: none; animation: slide 1.4s ease-in-out infinite; }
@keyframes slide { from { transform: translateX(-100%); } to { transform: translateX(334%); } }
@media (prefers-reduced-motion: reduce) { .bar i { transition: none; } .bar.wait i { animation: none; width: 100%; opacity: .5; } }
button:focus-visible, a:focus-visible, select:focus-visible, input:focus-visible, summary:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
button:disabled { opacity: .45; cursor: default; }
.actions { margin-top: 12px; display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
@media (max-width: 600px) {
  body { padding: 16px; }
  table, tbody { display: block; }
  tr { display: flex; flex-wrap: wrap; align-items: center; border-bottom: 1px solid var(--line); }
  td { border: 0; }
  td.nm { flex: 1 1 100%; order: 9; }
  input.name { width: 100%; }
}
</style></head><body>{{end}}`
