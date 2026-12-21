package manual

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/media"
	"github.com/deranjer/media-tidy/page"
	"github.com/deranjer/media-tidy/rules"
)

var specRe = regexp.MustCompile(`^(-|[A-Za-z0-9:.~_-]+)$`)

// Serve answers one page file request from HolyArrs.
func (m *Manager) Serve(ctx context.Context, path string) holyarrs.FileAnswer {
	// A long show may take more than one look the first time. What was read
	// is remembered; keep a second to draw the page in.
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	parts := strings.Split(strings.TrimSuffix(strings.TrimSuffix(path, ".html"), ".js"), "/")
	switch {
	case path == "index.html":
		return m.index()
	case len(parts) == 2 && parts[0] == "title":
		if tid, ok := atoi(parts[1]); ok {
			return m.title(ctx, tid, "")
		}
	case len(parts) == 2 && parts[0] == "progress":
		if tid, ok := atoi(parts[1]); ok {
			return page.Script(m.progress(tid))
		}
	case len(parts) == 4 && parts[0] == "apply":
		tid, ok1 := atoi(parts[1])
		fid, ok2 := atoi(parts[2])
		if ok1 && ok2 && len(parts[3]) <= 3000 && specRe.MatchString(parts[3]) {
			msg := ""
			if err := m.applyOne(ctx, tid, fid, parts[3]); err != nil {
				msg = err.Error()
			}
			return page.Script(map[string]string{"error": msg})
		}
	case len(parts) == 2 && parts[0] == "rules":
		if tid, ok := atoi(parts[1]); ok {
			return m.applyRules(ctx, tid)
		}
	case len(parts) == 3 && parts[0] == "undo":
		tid, ok1 := atoi(parts[1])
		fid, ok2 := atoi(parts[2])
		if ok1 && ok2 {
			msg := ""
			if err := m.Undo(ctx, fid); err != nil {
				msg = "Could not put the original back: " + err.Error()
			}
			return redirect(2, tid, msg)
		}
	}
	return holyarrs.FileAnswer{Status: 404}
}

// redirect sends the frame to the title page; depth is how many folders deep
// the current address is, so the relative link lands right.
func redirect(depth int, titleID int64, note string) holyarrs.FileAnswer {
	var b bytes.Buffer
	pageTmpl.ExecuteTemplate(&b, "redirect", map[string]any{
		"To": strings.Repeat("../", depth) + fmt.Sprintf("title/%d.html", titleID), "Note": note})
	return page.HTML(b.Bytes())
}

func (m *Manager) index() holyarrs.FileAnswer {
	m.mu.Lock()
	var recent []job
	for _, j := range m.jobs {
		recent = append(recent, *j)
	}
	m.mu.Unlock()
	var b bytes.Buffer
	if err := pageTmpl.ExecuteTemplate(&b, "index", map[string]any{"Jobs": recent}); err != nil {
		return holyarrs.FileAnswer{Status: 500}
	}
	return page.HTML(b.Bytes())
}

func (m *Manager) applyOne(ctx context.Context, titleID, fileID int64, spec string) error {
	files, err := m.cfg.Lib.Files(ctx, titleID)
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.ID != fileID {
			continue
		}
		if f.Path != "" {
			if _, err := apply.BackendFor(f.Path); err == nil {
				src, err := m.cfg.Probes.Probe(f.Path)
				if err == nil {
					_, err = rules.Explicit(src, spec)
				}
				if err != nil {
					return err
				}
			}
		}
		return m.Queue(titleID, f, spec)
	}
	return errors.New("That file is no longer part of this title.")
}

// jobView is what the page shows of a job.
type jobView struct {
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Error    string `json:"error"`
	Undo     bool   `json:"undo"`
}

// progress is where each change of a title stands, by file.
func (m *Manager) progress(titleID int64) map[string]jobView {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]jobView{}
	for id, j := range m.jobs {
		if j.TitleID == titleID {
			out[fmt.Sprint(id)] = jobView{j.Status, j.progress, j.Error, j.Backup != "" && (j.Status == stDone || j.Status == stFailed)}
		}
	}
	return out
}

func (m *Manager) applyRules(ctx context.Context, titleID int64) holyarrs.FileAnswer {
	files, err := m.cfg.Lib.Files(ctx, titleID)
	if err != nil {
		return redirect(1, titleID, err.Error())
	}
	n, unread := 0, 0
	var problems []string
	for _, f := range files {
		v := m.view(ctx, f)
		if v.Unread {
			unread++
		}
		if !v.Needs || !v.Ready {
			continue
		}
		if err := m.Queue(titleID, f, v.RulesSpec); err != nil {
			problems = append(problems, err.Error())
			continue
		}
		n++
	}
	if unread > 0 {
		problems = append(problems, fmt.Sprintf("%d files were not read in time. Press the button again for the rest.", unread))
	}
	note := ""
	if n == 0 && len(problems) == 0 {
		note = "Every file already matches your rules."
	}
	if len(problems) > 0 {
		note = strings.Join(problems, " ")
	}
	return redirect(1, titleID, note)
}

// trackView is one row of a file's table.
type trackView struct {
	media.Track
	Box page.Name
}

// fileView is one file on the title page.
type fileView struct {
	ID        int64
	Name      string
	Ready     bool   // can be changed here
	Why       string // why not
	Unread    bool   // there was no time to look
	Audio     []trackView
	Subs      []trackView
	Names     page.Names
	RulesSpec string
	Needs     bool // the rules would change it
}

func (m *Manager) view(ctx context.Context, f library.File) fileView {
	v := fileView{ID: f.ID, Name: f.Name}
	switch {
	case f.Path == "":
		v.Why = "Not in a folder you gave Media Tidy. Add its Library folder on the Plugins page."
	case f.LookOnly:
		v.Why = "Protected, or in a look-only Library folder."
	default:
		if _, err := apply.BackendFor(f.Path); err != nil {
			v.Why = "Only Matroska, MP4, M4V and MOV files can be changed."
			break
		}
		if ctx.Err() != nil {
			v.Unread, v.Why = true, "Not read yet. Reload this page."
			break
		}
		src, err := m.cfg.Probes.Probe(f.Path)
		if err != nil {
			v.Why = "Could not read its tracks: " + err.Error()
			break
		}
		var boxes []page.Name
		for _, t := range src.Tracks {
			tv := trackView{t, page.NewName(t, "", false)}
			switch t.Type {
			case media.Audio:
				v.Audio = append(v.Audio, tv)
			case media.Subtitle:
				v.Subs = append(v.Subs, tv)
			default:
				continue
			}
			boxes = append(boxes, tv.Box)
		}
		v.Names = page.NewNames(src, false, boxes...)
		plan := rules.Build(src, m.cfg.Rules)
		v.RulesSpec, v.Needs, v.Ready = rules.Spec(src, plan), !plan.IsNoop(src), true
	}
	return v
}

func (m *Manager) title(ctx context.Context, titleID int64, note string) holyarrs.FileAnswer {
	data := map[string]any{"TitleID": titleID, "Note": note}
	files, err := m.cfg.Lib.Files(ctx, titleID)
	if err != nil {
		data["Note"] = err.Error()
	}
	var views []fileView
	needs := 0
	for _, f := range files {
		m.adopt(titleID, f)
		v := m.view(ctx, f)
		if v.Needs {
			needs++
		}
		views = append(views, v)
	}
	data["Files"], data["Jobs"], data["Needs"], data["Days"] = views, m.progress(titleID), needs, m.cfg.BackupDays
	var b bytes.Buffer
	if err := pageTmpl.ExecuteTemplate(&b, "title", data); err != nil {
		m.cfg.Log.Error("page", "err", err)
		return holyarrs.FileAnswer{Status: 500}
	}
	return page.HTML(b.Bytes())
}
