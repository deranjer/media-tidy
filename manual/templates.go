package manual

import (
	"html/template"

	"github.com/deranjer/media-tidy/page"
)

var pageTmpl = template.Must(template.New("").Funcs(page.Funcs).Parse(templates))

const templates = page.Head + page.Live + `
{{define "redirect"}}{{template "head"}}<p class="muted">{{if .Note}}{{.Note}}{{else}}Working…{{end}}</p>
<script>
(function () {
  var to = {{.To}};
  var note = {{.Note}};
  var q = location.search;
  if (note) { q += (q ? "&" : "?") + "note=" + encodeURIComponent(note); }
  location.replace(to + q);
})();
</script></body></html>{{end}}

{{define "index"}}{{template "head"}}
<script>
(function () {
  var p = new URLSearchParams(location.search), id = p.get("title_id");
  if (id && /^[0-9]+$/.test(id)) location.replace("title/" + id + ".html" + location.search);
})();
</script>
<h1><img class="logo" src="icon.svg" alt="">Tracks</h1>
<p class="muted">Open a movie or show in the Library and choose <b>More → Tracks</b> to pick its audio and subtitle tracks.</p>
{{if .Jobs}}<div class="card"><h2>Recent changes</h2><table><tr><th>File</th><th>State</th></tr>
{{range .Jobs}}<tr><td>{{base .Name}}</td><td>{{.Status}}{{if .Error}} <span class="err">{{.Error}}</span>{{end}}</td></tr>{{end}}
</table></div>{{end}}
</body></html>{{end}}

{{define "track"}}<tr data-sel="{{.T.Selector}}"{{if .Keep}}{{else}} class="off"{{end}}>
<td><input type="checkbox" class="keep" title="Keep" checked></td>
<td><button class="mini up" title="Move up">▲</button><button class="mini down" title="Move down">▼</button></td>
<td class="info">{{.T.Language}}</td><td class="info">{{codec .T.Codec}}{{if .T.Channels}} {{channels .T.Channels}}{{end}} <span class="muted">{{flags .T.Track}}</span></td>
<td class="nm">{{template "name" .T.Box}}</td>
<td><label><input type="radio" class="def" name="{{.Group}}"{{if .T.Default}} checked{{end}}> default</label></td>
{{if .Sub}}<td><label><input type="checkbox" class="forced"{{if .T.Forced}} checked{{end}}{{if .T.ForcedReadOnly}} disabled title="This subtitle format has no editable whole-track forced flag"{{end}}> forced</label></td>{{end}}
</tr>{{end}}

{{define "title"}}{{template "head"}}
<h1><img class="logo" src="../icon.svg" alt="">Tracks</h1>
<p class="muted">Changes rewrite the file without re-encoding. The original goes to <code>.media-tidy-trash</code> at the top of its Library folder for {{.Days}} days, and can be put back here.</p>
<p id="note" class="note err" hidden></p>
{{if .Note}}<p class="note err">{{.Note}}</p>{{end}}
{{if gt .Needs 0}}<div class="actions"><a class="button primary" href="../rules/{{.TitleID}}.html" data-keepq>Apply my rules to {{.Needs}} file{{if gt .Needs 1}}s{{end}}</a></div>{{end}}
{{range .Files}}{{$f := .}}
<div class="card file" id="f{{.ID}}" data-fid="{{.ID}}" data-rules="{{.RulesSpec}}">
<h2>{{.Name}}</h2>
{{template "bar"}}
<p class="state" hidden></p>
<div class="edit">
{{if not .Ready}}<p class="muted">{{.Why}}</p>{{else}}
<h3>Audio</h3><table><tbody class="audio">
{{range .Audio}}{{template "track" (dict "T" . "Group" (printf "a%d" $f.ID) "Sub" false "Keep" true)}}{{end}}
</tbody></table>
{{if .Subs}}<h3>Subtitles</h3>
<p><label><input type="radio" class="nodef" name="s{{.ID}}"> no default subtitle</label></p>
<table><tbody class="subs">
{{range .Subs}}{{template "track" (dict "T" . "Group" (printf "s%d" $f.ID) "Sub" true "Keep" true)}}{{end}}
</tbody></table>{{end}}
{{template "names" .Names}}
<div class="actions">
<button class="primary apply">Apply</button>
{{if .Needs}}<button class="userules">Use my rules</button>{{else}}<span class="muted">Already matches your rules.</span>{{end}}
</div>{{end}}
</div>
</div>{{end}}
{{template "live"}}
<script>
(function () {
  "use strict";
  var tid = {{.TitleID}};
  var params = new URLSearchParams(location.search);
  var q = "?theme=" + (params.get("theme") === "dark" ? "dark" : "light") + "&title_id=" + tid;
  var shown = params.get("note");
  if (shown) { var n = document.getElementById("note"); n.textContent = shown; n.hidden = false; }
  document.querySelectorAll("a[data-keepq]").forEach(function (a) { a.href = a.getAttribute("href") + q; });

  function rows(card, kind) { var b = card.querySelector("tbody." + kind); return b ? Array.prototype.slice.call(b.rows) : []; }
  function refresh(tr) { tr.className = tr.querySelector(".keep").checked ? "" : "off"; }
  function spec(card) {
    var out = [], audio = 0;
    rows(card, "audio").forEach(function (tr) {
      if (!tr.querySelector(".keep").checked) return;
      audio++;
      var n = nameSpec(tr, "");
      out.push(tr.dataset.sel + (tr.querySelector(".def").checked ? "d" : "") + n[0] + n[1]);
    });
    rows(card, "subs").forEach(function (tr) {
      if (!tr.querySelector(".keep").checked) return;
      var n = nameSpec(tr, "");
      out.push(tr.dataset.sel + (tr.querySelector(".def").checked ? "d" : "") + (tr.querySelector(".forced").checked ? "f" : "") + n[0] + n[1]);
    });
    out = out.concat(chapterSpec(card));
    return audio === 0 ? null : out.join(".");
  }
  function useRules(card) {
    var want = {}, order = [], chapters = card.querySelector(".chapters");
    if (chapters) chapters.checked = false;
    (card.dataset.rules || "").split(".").forEach(function (s) {
      if (s === "c" && chapters) chapters.checked = true;
      var m = /^([as][0-9]+)([dft]*)$/.exec(s);
      if (m) { want[m[1]] = m[2]; order.push(m[1]); }
    });
    ["audio", "subs"].forEach(function (kind) {
      var body = card.querySelector("tbody." + kind);
      if (!body) return;
      var all = rows(card, kind);
      order.forEach(function (sel) { all.forEach(function (tr) { if (tr.dataset.sel === sel) body.appendChild(tr); }); });
      all.forEach(function (tr) {
        var f = want[tr.dataset.sel];
        if (f === undefined) { body.appendChild(tr); }
        tr.querySelector(".keep").checked = f !== undefined;
        tr.querySelector(".def").checked = !!f && f.indexOf("d") >= 0;
        var forced = tr.querySelector(".forced");
        if (forced) forced.checked = !!f && f.indexOf("f") >= 0;
        var name = tr.querySelector(".name");
        name.value = f && f.indexOf("t") >= 0 ? name.dataset.tidy : name.dataset.old;
        refresh(tr);
      });
    });
    var nodef = card.querySelector(".nodef");
    if (nodef) nodef.checked = !rows(card, "subs").some(function (tr) { return tr.querySelector(".def").checked; });
  }
  document.querySelectorAll(".card.file").forEach(function (card) {
    var nodef = card.querySelector(".nodef"), names = namesOf(card);
    if (nodef && !rows(card, "subs").some(function (tr) { return tr.querySelector(".def").checked; })) nodef.checked = true;
    card.addEventListener("click", function (e) {
      var t = e.target, tr = t.closest && t.closest("tr");
      if (t.classList.contains("up") && tr && tr.previousElementSibling) { tr.parentNode.insertBefore(tr, tr.previousElementSibling); }
      else if (t.classList.contains("down") && tr && tr.nextElementSibling) { tr.parentNode.insertBefore(tr.nextElementSibling, tr); }
      else if (t.classList.contains("keep") && tr) { refresh(tr); }
      else if (t.classList.contains("tidy")) { names.tidy(); }
      else if (t.classList.contains("untidy")) { names.original(); }
      else if (t.classList.contains("userules")) { useRules(card); names.refresh(); }
      else if (t.classList.contains("apply")) {
        var s = spec(card);
        if (!s) { var n = document.getElementById("note"); n.textContent = "Keep at least one audio track."; n.hidden = false; return; }
        t.disabled = true;
        load("../apply/" + tid + "/" + card.dataset.fid + "/" + s + ".js", function (a) {
          t.disabled = false;
          if (a.error) { state(card, "err", a.error); } else { state(card); setBar(card.querySelector(".prog"), "Waiting to start", -1); follow(); }
        }, function () { t.disabled = false; state(card, "err", "HolyArrs didn't answer. Refresh the page and try again."); });
      }
    });
  });
  // Only the parts about a running change are touched, so the page stays put.
  var ran = {};
  function link(p, text, go) { var a = document.createElement("a"); a.href = go; a.textContent = text; p.append(" ", a); }
  function state(card, kind, text) { var p = card.querySelector(".state"); p.hidden = !text; p.className = "state " + (kind || ""); p.textContent = text || ""; return p; }
  function show(jobs) {
    var busy = false;
    document.querySelectorAll(".card.file").forEach(function (card) {
      var fid = card.dataset.fid, j = jobs[fid], prog = card.querySelector(".prog"), edit = card.querySelector(".edit");
      if (!j) return;
      var on = j.status === "queued" || j.status === "working";
      edit.hidden = on;
      if (on) {
        busy = ran[fid] = true;
        state(card);
        setBar(prog, j.status === "queued" ? "Waiting to start" : j.progress < 100 ? "Rewriting the file" : "Checking the new file", j.status === "queued" || j.progress >= 100 ? -1 : j.progress);
        return;
      }
      prog.hidden = true;
      var p = state(card, j.status === "failed" ? "err" : j.status === "done" ? "ok" : "muted", j.status === "failed" ? "Failed: " + j.error : j.status === "done" ? "Done." : "Original put back.");
      if (ran[fid] && j.status === "done") { edit.hidden = true; link(p, "Show the new tracks", "../title/" + tid + ".html" + q + "&n=" + Date.now() + "#f" + fid); }
      if (j.undo) { link(p, "Put the original back", "../undo/" + tid + "/" + fid + ".html" + q); }
    });
    return busy;
  }
  function follow() {
    watch("../progress/" + tid + ".js", show, function () { var n = document.getElementById("note"); n.textContent = "The change is still running. Refresh the page to see it."; n.hidden = false; });
  }
  if (show({{.Jobs}})) follow();
})();
</script>
</body></html>{{end}}
`
