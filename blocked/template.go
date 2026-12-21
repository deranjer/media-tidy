package blocked

import (
	"html/template"

	"github.com/deranjer/media-tidy/page"
)

var tmpl = template.Must(template.New("").Funcs(page.Funcs).Parse(page.Head + page.Live + `
{{define "row"}}{{$t := .T}}<tr data-sel="{{$t.Selector}}" data-has="{{$t.Has}}">
<td><input type="checkbox" class="keep" title="Keep" aria-label="Keep this track" checked></td>
<td class="move"><button class="mini up" title="Move up" aria-label="Move up">▲</button><button class="mini down" title="Move down" aria-label="Move down">▼</button></td>
<td><select class="lang" aria-label="Language"><option value="">{{$t.Now}}</option>{{range .Languages}}<option value="{{.Code}}"{{if eq .Code $t.Guess}} selected{{end}}>{{.Name}}</option>{{end}}</select></td>
<td class="info">{{codec $t.Codec}}{{if $t.Channels}} {{channels $t.Channels}}{{end}} <span class="muted">{{flags $t.Track}}</span></td>
<td class="nm">{{template "name" $t.Box}}</td>
<td><label><input type="radio" class="def" name="{{.Group}}"{{if .Def}} checked{{end}}> default</label></td>
{{if .Sub}}<td><label><input type="checkbox" class="forced"{{if $t.Forced}} checked{{end}}{{if $t.ForcedReadOnly}} disabled title="This subtitle format has no editable whole-track forced flag"{{end}}> forced</label></td>{{end}}
</tr>{{end}}

{{define "art"}}<div class="art"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 4h16v16H4zM8 4v16M16 4v16M4 9h4M4 15h4M16 9h4M16 15h4" fill="none" stroke="currentColor" stroke-width="1.3"/></svg>{{if .}}<img loading="lazy" src="poster/{{.}}.jpg" alt="" onerror="this.remove()">{{end}}</div>{{end}}

{{define "tile"}}<div class="tile"><span class="muted">{{.Label}}</span><b title="{{.C.Name}}">{{.C.Name}}</b><span>{{.C.Size}} · {{.C.Audio}}</span></div>{{end}}

{{define "index"}}{{template "head"}}
<style>
.top { max-width: 960px; }
.tabs { display: flex; gap: 8px; margin: 16px 0; }
.tabs button { border-radius: 99px; padding: 6px 14px; border-color: transparent; color: var(--muted); white-space: nowrap; }
.tabs button[aria-selected=true] { color: var(--fg); background: var(--line); }
.item { display: grid; grid-template-columns: 92px minmax(0, 1fr); gap: 16px; background: var(--card); border: 1px solid var(--line); border-radius: var(--r); padding: 14px; margin: 0 0 12px; max-width: 960px; box-sizing: border-box; }
.art { position: relative; width: 100%; aspect-ratio: 2/3; border-radius: 8px; overflow: hidden; background: var(--line); color: var(--muted); display: grid; place-items: center; align-self: start; }
.art svg { width: 32px; opacity: .6; }
.art img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
.item header { display: flex; gap: 10px; align-items: flex-start; justify-content: space-between; }
.item header + p { font-size: 13px; }
.item h2 { font-size: 16px; margin: 0; word-break: break-word; }
.item p { margin: 4px 0 0; }
.item .sum { margin-top: 8px; }
.chip { flex: none; font-size: 12px; font-weight: 600; padding: 2px 9px; border-radius: 99px; border: 1px solid currentColor; color: var(--muted); }
.chip.good { color: var(--good); } .chip.pick { color: var(--ha-warn, #9a6700); } .chip.bad { color: var(--bad); }
.tiles { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; margin-top: 10px; }
.tile { border: 1px solid var(--line); border-radius: 8px; padding: 8px 10px; font-size: 13px; min-width: 0; }
.tile span, .tile b { display: block; }
.tile b { font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
details { margin-top: 10px; }
summary { color: var(--muted); width: fit-content; }
.item h3 { margin: 10px 0 2px; }
.item td { font-size: 13px; }
.move { white-space: nowrap; }
[data-base=bad] .fix:disabled { display: none; }
.recent { grid-template-columns: 48px minmax(0, 1fr) auto; align-items: center; padding: 10px 14px; }
.recent .art svg { width: 20px; }
@media (max-width: 600px) {
  .item header { flex-wrap: wrap; gap: 4px 10px; }
  .item { grid-template-columns: 64px minmax(0, 1fr); gap: 12px; padding: 12px; }
  .item details, .item .actions { grid-column: 1 / -1; }
  .item tr { gap: 2px 0; padding: 4px 0; }
  .recent { grid-template-columns: 48px minmax(0, 1fr); }
  .recent button { grid-column: 2; justify-self: start; }
}
</style>
<div class="top"><h1><img class="logo" src="icon.svg" alt="">Fix blocked imports</h1>
<p class="muted">Downloads HolyArrs didn't import because of their audio. Fixing one never changes the download itself.</p>
<p id="note" class="note err" hidden></p>
{{if .Error}}<p class="note err">{{.Error}}</p>{{end}}</div>
<div class="tabs" role="tablist"><button role="tab" id="t-fix" aria-controls="p-fix" aria-selected="true">To fix (<span>0</span>)</button><button role="tab" id="t-recent" aria-controls="p-recent" aria-selected="false">Recent fixes (<span>0</span>)</button></div>
{{$langs := .Languages}}
<section id="p-fix" role="tabpanel" aria-labelledby="t-fix">
{{range .Items}}{{$v := .}}
<article class="item" data-key="{{.SlotID}}-{{.DownloadID}}" data-slot="{{.SlotID}}" data-dl="{{.DownloadID}}" data-title="{{.TitleID}}"{{if .Ready}} data-old="{{.ReplaceID}}" data-need="{{.Need}}" data-any="{{.Any}}" data-base="{{if .Unlikely}}bad{{else}}pick{{end}}"{{end}}>
{{template "art" .TitleID}}
<div class="main">
<header><h2>{{.Name}}</h2><span class="chip {{if .Good}}good{{else if and .Ready (not .Unlikely)}}pick{{else}}bad{{end}}">{{if .Good}}Ready to fix{{else if and .Ready (not .Unlikely)}}Pick a language{{else}}Can't fix{{end}}</span></header>
<p class="muted"{{if .Reason}} title="{{.Reason}}"{{end}}>{{if .Reason}}HolyArrs: {{.Said}}{{else}}HolyArrs refused it without telling plugins why.{{end}}</p>
<div class="plan">
<p class="sum">{{.Why}}</p>
{{if and .Ready .Current}}<div class="tiles">{{template "tile" (dict "Label" "In your Library" "C" .Current)}}{{template "tile" (dict "Label" "This download" "C" .Incoming)}}</div>{{end}}
</div>
{{template "bar"}}
<p class="state" hidden></p>
{{if .Ready}}<div class="plan">
<details{{if not (or .Good .Unlikely)}} open{{end}}><summary>Edit tracks</summary>
<h3>Audio</h3><table><tbody class="audio">
{{range .Audio}}{{template "row" (dict "T" . "Languages" $langs "Group" (printf "a%d" $v.SlotID) "Def" .First "Sub" false)}}{{end}}
</tbody></table>
{{if .Subs}}<h3>Subtitles</h3>
<p><label><input type="radio" class="nodef" name="s{{.SlotID}}"> no default subtitle</label></p>
<table><tbody class="subs">
{{range .Subs}}{{template "row" (dict "T" . "Languages" $langs "Group" (printf "s%d" $v.SlotID) "Def" .Default "Sub" true)}}{{end}}
</tbody></table>{{end}}
{{template "names" .Names}}
</details>
<div class="actions"><button class="primary fix"{{if not .Good}} disabled{{end}}>{{if .Current}}Fix and replace{{else}}Fix{{end}}</button>{{if .Current}}<span class="muted">Your current file goes to Recently deleted.</span>{{end}}</div>
</div>{{end}}
<div class="actions" hidden><button class="open">Open in Library</button></div>
</div>
</article>{{end}}
{{if not (or .Items .Error)}}<p class="muted">Nothing here that Media Tidy can fix.</p>{{end}}
</section>
<section id="p-recent" role="tabpanel" aria-labelledby="t-recent" hidden></section>
<template id="recent"><article class="item recent">{{template "art" 0}}<div><h2></h2><p></p></div><button class="open">Open in Library</button></article></template>
{{template "live"}}
<script>
(function () {
  "use strict";
  function $(id) { return document.getElementById(id); }
  function all(el, sel) { return Array.prototype.slice.call(el.querySelectorAll(sel)); }
  function say(text) { var n = $("note"); n.textContent = text; n.hidden = !text; if (text) n.scrollIntoView({block: "nearest"}); }
  function openTitle(id) { parent.postMessage({id: 1, open: "/library/" + id}, "*"); }

  ["fix", "recent"].forEach(function (name, i, names) {
    $("t-" + name).addEventListener("click", function () {
      names.forEach(function (n) { $("p-" + n).hidden = n !== name; $("t-" + n).setAttribute("aria-selected", n === name); });
    });
  });

  function rows(card, kind) { return all(card, "tbody." + kind + " tr"); }
  function kept(tr) { return tr.querySelector(".keep").checked; }
  function item(tr) {
    var forced = tr.querySelector(".forced"), lang = tr.querySelector(".lang").value, n = nameSpec(tr, lang);
    return tr.dataset.sel + (tr.querySelector(".def").checked ? "d" : "") + (forced && forced.checked ? "f" : "") + n[0] + (lang ? ":" + lang : "") + n[1];
  }
  function chip(card, kind, text) { var c = card.querySelector(".chip"); c.className = "chip " + kind; c.textContent = text; }
  function state(card, kind, text) { var p = card.querySelector(".state"); p.className = "state " + kind; p.textContent = text; p.hidden = !text; }
  // The same question the plugin asks before it starts: would the kept audio
  // have the languages HolyArrs wants?
  function check(card) {
    if (!card.dataset.base) return;
    var langs = rows(card, "audio").filter(kept).map(function (tr) { return tr.querySelector(".lang").value || tr.dataset.has; });
    var need = card.dataset.need ? card.dataset.need.split(",") : [];
    var hit = function (n) { return langs.indexOf(n) >= 0; };
    var good = langs.length > 0 && (!need.length || (card.dataset.any === "true" ? need.some(hit) : need.every(hit)));
    card.querySelector(".fix").disabled = !good;
    chip(card, good ? "good" : card.dataset.base, good ? "Ready to fix" : card.dataset.base === "bad" ? "Can't fix" : "Pick a language");
  }
  all(document, "#p-fix .item").forEach(function (card) {
    var nodef = card.querySelector(".nodef"), names = namesOf(card);
    if (nodef && !rows(card, "subs").some(function (tr) { return tr.querySelector(".def").checked; })) nodef.checked = true;
    card.addEventListener("change", function () {
      check(card);
      var sum = card.querySelector(".sum");
      if (sum) sum.textContent = "Uses your track choices below.";
    });
    card.addEventListener("click", function (e) {
      var t = e.target, tr = t.closest("tr"), c = t.classList;
      if (c.contains("up") && tr.previousElementSibling) { tr.parentNode.insertBefore(tr, tr.previousElementSibling); card.dispatchEvent(new Event("change")); }
      else if (c.contains("down") && tr.nextElementSibling) { tr.parentNode.insertBefore(tr.nextElementSibling, tr); card.dispatchEvent(new Event("change")); }
      else if (c.contains("tidy")) { if (names.tidy()) card.dispatchEvent(new Event("change")); }
      else if (c.contains("untidy")) { if (names.original()) card.dispatchEvent(new Event("change")); }
      else if (c.contains("keep")) { tr.className = t.checked ? "" : "off"; }
      else if (c.contains("open")) { openTitle(card.dataset.title); }
      else if (c.contains("fix")) {
        t.disabled = true;
        state(card, "", "");
        var spec = rows(card, "audio").concat(rows(card, "subs")).filter(kept).map(item).concat(chapterSpec(card)).join(".");
        load("fix/" + card.dataset.slot + "/" + card.dataset.dl + "/" + card.dataset.old + "/" + spec + ".js", function (a) {
          t.disabled = false;
          if (a.error) { state(card, "err", a.error); return; }
          card.dataset.ran = "1";
          running(card, {status: "queued"});
          follow();
        }, function () { t.disabled = false; state(card, "err", "HolyArrs didn't answer. Refresh the page and try again."); });
      }
    });
  });

  function plan(card, on) { all(card, ".plan").forEach(function (p) { p.hidden = !on; }); }
  function running(card, j) {
    var writing = j.status === "working" && j.percent < 100;
    plan(card, false);
    state(card, "", "");
    chip(card, "", "Fixing");
    setBar(card.querySelector(".prog"), j.status === "queued" ? "Waiting to start" : writing ? "Writing corrected copy" : j.status === "working" ? "Checking the copy" : "Importing", writing ? j.percent : -1);
  }
  // Only what changed is touched, so the page never jumps.
  var shown = "";
  function show(jobs) {
    var busy = false, past = [], left = 0, cards = {};
    all(document, "#p-fix .item").forEach(function (c) { cards[c.dataset.key] = c; });
    jobs.forEach(function (j) {
      var on = j.status === "queued" || j.status === "working" || j.status === "importing", card = cards[j.key];
      busy = busy || on;
      if (!on && (j.status === "done" || !card)) past.push(j);
      if (!card || (!on && card.dataset.at === String(j.at))) return;
      if (on) { card.dataset.ran = "1"; running(card, j); return; }
      card.dataset.at = j.at;
      card.querySelector(".prog").hidden = true;
      if (j.status === "failed") {
        plan(card, true);
        check(card);
        state(card, "err", "Fix failed: " + j.text);
      } else if (card.dataset.ran) {
        card.dataset.done = "1";
        chip(card, "good", "Fixed");
        state(card, "", j.text);
        card.querySelector(".open").parentNode.hidden = false;
      }
    });
    for (var k in cards) if (!cards[k].dataset.done) left++;
    $("t-fix").querySelector("span").textContent = left;
    $("t-recent").querySelector("span").textContent = past.length;
    var now = past.map(function (j) { return j.key + j.at; }).join();
    if (now !== shown || !past.length) {
      shown = now;
      var box = $("p-recent");
      box.textContent = past.length ? "" : "No fixes yet.";
      box.className = past.length ? "" : "muted";
      past.forEach(function (j) {
        var el = $("recent").content.firstElementChild.cloneNode(true), img = new Image();
        img.loading = "lazy"; img.alt = ""; img.onerror = function () { img.remove(); }; img.src = "poster/" + j.title + ".jpg";
        el.querySelector(".art").append(img);
        el.querySelector("h2").textContent = j.name;
        var p = el.querySelector("p");
        p.className = j.status === "failed" ? "err" : "muted";
        p.textContent = (j.status === "failed" ? "Failed: " : "") + j.text + " " + new Date(j.at).toLocaleString([], {dateStyle: "medium", timeStyle: "short"});
        el.querySelector(".open").onclick = function () { openTitle(j.title); };
        box.append(el);
      });
    }
    return busy;
  }
  function follow() { watch("progress.js", show, function () { say("The fix is still running. Refresh the page to see it."); }); }
  if (show({{.Jobs}})) follow();
})();
</script>
</body></html>{{end}}
`))
