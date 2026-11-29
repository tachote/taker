package main

import (
	"encoding/base64"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Chapters are a flow's steps as a player's chapter list: a viewer jumps
// to the request, the code or the effect without scrubbing. The titles are
// the band's labels, already checked against the spec's needles.

// Chapter is one step's place in a pass of the flow.
type Chapter struct {
	Title   string `json:"title"`
	StartMS int    `json:"start_ms"`
	EndMS   int    `json:"end_ms"`
}

// flowChapters is one chapter per step, from the first frame to the last:
// a step's chapter runs to the next step's start, so the cards and the
// transitions around a step belong to it.
func flowChapters(steps []FlowStep, durationMS int) []Chapter {
	var out []Chapter
	for _, st := range steps {
		if st.StartMS == nil {
			continue
		}
		title := st.Label
		if len(st.Labels) > 0 {
			title = strings.Join(st.Labels, " → ")
		}
		if title == "" {
			title = fmt.Sprintf("%d", len(out)+1)
		}
		out = append(out, Chapter{Title: title, StartMS: *st.StartMS})
	}
	for i := range out {
		out[i].EndMS = durationMS
		if i+1 < len(out) {
			out[i].EndMS = out[i+1].StartMS
		}
	}
	if len(out) > 0 {
		out[0].StartMS = 0
	}
	return out
}

// ffmetadata is the chapters in ffmpeg's metadata format.
func ffmetadata(chapters []Chapter) string {
	esc := strings.NewReplacer(`\`, `\\`, "=", `\=`, ";", `\;`, "#", `\#`, "\n", " ")
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	for _, c := range chapters {
		fmt.Fprintf(&b, "[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n", c.StartMS, c.EndMS, esc.Replace(c.Title))
	}
	return b.String()
}

// muxChapters writes the chapters into the video at path: a copy of its
// streams with the chapter list added, swapped in for the file. The
// pictures are not encoded again.
func muxChapters(path string, chapters []Chapter) error {
	if len(chapters) < 2 {
		return nil // one chapter says nothing a player's bar does not
	}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errNoFFmpeg
	}
	dir := filepath.Dir(path)
	meta, err := os.CreateTemp(dir, ".taker-chapters-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(meta.Name())
	if _, err := meta.WriteString(ffmetadata(chapters)); err != nil {
		meta.Close()
		return err
	}
	meta.Close()
	tmp := filepath.Join(dir, ".taker-chapters-"+filepath.Base(path))
	defer os.Remove(tmp)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-i", path, "-f", "ffmetadata", "-i", meta.Name(),
		"-map", "0", "-map_metadata", "0", "-map_chapters", "1", "-c", "copy"}
	if isMP4(path) {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, "-y", tmp)
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg (chapters): %s", strings.TrimSpace(string(out)))
	}
	return os.Rename(tmp, path)
}

// htmlPage is the flow as one page that plays offline: the video, its
// captions and its chapters, with nothing loaded from anywhere.
func htmlPage(title, description, mime string, video []byte, vtt string, chapters []Chapter, foot string) string {
	var b strings.Builder
	e := html.EscapeString
	if title == "" {
		title = "taker flow"
	}
	fmt.Fprintf(&b, `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<style>
:root{color-scheme:dark}
body{margin:0;background:#111;color:#e6e6e6;font:16px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif}
main{max-width:1200px;margin:0 auto;padding:24px 16px 48px}
h1{font-size:22px;font-weight:600;margin:0 0 16px}
video{width:100%%;height:auto;border-radius:10px;background:#000;display:block}
nav{display:flex;flex-wrap:wrap;gap:8px;margin:14px 0}
nav button{font:inherit;color:#e6e6e6;background:#1f2a3a;border:1px solid #2f4466;border-radius:999px;padding:6px 14px;cursor:pointer}
nav button:hover,nav button.on{background:#0b63c5;border-color:#0b63c5}
nav button small{opacity:.7;margin-left:6px}
p{color:#b9b9b9;margin:12px 0}
footer{color:#7d7d7d;font-size:13px;margin-top:24px}
</style></head><body><main>
<h1>%s</h1>
<video id="v" controls playsinline src="data:%s;base64,%s">`, e(title), e(title), mime, base64.StdEncoding.EncodeToString(video))
	if vtt != "" {
		fmt.Fprintf(&b, `<track default kind="captions" srclang="und" label="Narration" src="data:text/vtt;base64,%s">`,
			base64.StdEncoding.EncodeToString([]byte(vtt)))
	}
	b.WriteString("</video>\n")
	if len(chapters) > 1 {
		b.WriteString("<nav>")
		for i, c := range chapters {
			fmt.Fprintf(&b, `<button data-t="%.3f" data-e="%.3f">%d. %s<small>%d:%02d</small></button>`,
				float64(c.StartMS)/1000, float64(c.EndMS)/1000, i+1, e(c.Title), c.StartMS/60000, c.StartMS/1000%60)
		}
		b.WriteString("</nav>\n")
	}
	if description != "" {
		fmt.Fprintf(&b, "<p>%s</p>\n", e(description))
	}
	if foot != "" {
		fmt.Fprintf(&b, "<footer>%s</footer>\n", e(foot))
	}
	b.WriteString(`</main><script>
const v=document.getElementById('v'),bs=[...document.querySelectorAll('nav button')];
bs.forEach(b=>b.onclick=()=>{v.currentTime=+b.dataset.t;v.play()});
v.ontimeupdate=()=>bs.forEach(b=>b.classList.toggle('on',v.currentTime>=+b.dataset.t&&v.currentTime<+b.dataset.e));
</script></body></html>
`)
	return b.String()
}

// writeHTML writes the flow's page beside it.
func writeHTML(path, video string, rep *reporter, title string, chapters []Chapter) error {
	data, err := os.ReadFile(video)
	if err != nil {
		return err
	}
	mime := "video/webm"
	if isMP4(video) {
		mime = "video/mp4"
	}
	vtt := ""
	if cues := flowCues(rep.rep.Steps); len(cues) > 0 {
		vtt = renderSubs(cues, false)
	}
	foot := "taker " + version + " · " + footDate(rep.rep.Generated)
	page := htmlPage(title, rep.rep.Description, mime, data, vtt, chapters, foot)
	return writeOutputFile(path, ".html", rep, func(tmp string) error { return os.WriteFile(tmp, []byte(page), 0o644) })
}
