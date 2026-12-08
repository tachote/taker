package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tachote/taker/render"
)

// A WebM is the flow for upload forms that take video and refuse GIF.
// taker draws the frames — the same frames a GIF holds, sampled at a fixed
// rate — and ffmpeg encodes them: VP9 in yuv420p, which every browser plays.
// taker hands ffmpeg raw pixels through a pipe and an argument list, never a
// shell; ffmpeg writes a temporary file next to -o that is renamed into
// place once it is complete, so a failed encode leaves nothing behind.

const (
	flowMinFPS  = 10
	flowMaxFPS  = 60
	webmWarnMiB = 20 // the usual cap of an evidence upload slot
)

// errNoFFmpeg is a WebM asked for on a machine without ffmpeg.
var errNoFFmpeg = errors.New("ffmpeg not found")

// isWebM reports whether path asks for a WebM.
func isWebM(path string) bool { return strings.EqualFold(filepath.Ext(path), ".webm") }

// isMP4 reports whether path asks for an MP4 (H.264): the format a README,
// a chat or a slide deck plays everywhere. An evidence slot takes WebM.
func isMP4(path string) bool { return strings.EqualFold(filepath.Ext(path), ".mp4") }

// isVideo reports whether path asks for a video, which ffmpeg encodes.
func isVideo(path string) bool { return isWebM(path) || isMP4(path) }

// videoKind is how messages name path's format.
func videoKind(path string) string {
	switch {
	case isMP4(path):
		return "MP4"
	case isWebM(path):
		return "WebM"
	}
	return "GIF"
}

// ffmpegArgs is the encoder's command line: raw RGBA on stdin, VP9 out.
// Text is what the viewer reads, so the quality is set for crisp glyph
// edges rather than a small file: constant quality, no bitrate cap.
func ffmpegArgs(w, h int, fps float64, lossless bool, meta [][2]string, out string, scale float64) []string {
	if isMP4(out) {
		return mp4Args(w, h, fps, meta, out, scale)
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostats",
		"-f", "rawvideo", "-pix_fmt", "rgba", "-s", strconv.Itoa(w) + "x" + strconv.Itoa(h),
		"-framerate", strconv.FormatFloat(fps, 'f', -1, 64), "-i", "pipe:0",
		"-an", "-c:v", "libvpx-vp9",
		// RGB to BT.709 with accurate rounding and full chroma
		// interpolation, tagged as such, so browsers convert it back to the
		// colours taker drew.
		"-vf", shrinkFilter(w, h, scale) + "scale=out_color_matrix=bt709:out_range=tv:flags=lanczos+accurate_rnd+full_chroma_int,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
		"-g", strconv.Itoa(max(1, int(2*fps))), "-row-mt", "1", "-tile-columns", "2",
		"-deadline", "good", "-cpu-used", "4",
	}
	if lossless {
		args = append(args, "-pix_fmt", "yuv444p", "-lossless", "1")
	} else {
		args = append(args, "-pix_fmt", "yuv420p", "-crf", "18", "-b:v", "0", "-tune-content", "screen", "-auto-alt-ref", "1", "-lag-in-frames", "25")
	}
	for _, kv := range meta {
		args = append(args, "-metadata", kv[0]+"="+kv[1])
	}
	return append(args, "-f", "webm", "-y", out)
}

// mp4Args is the encoder's command line for an MP4: H.264 in yuv420p, the
// one profile every player, browser and chat preview decodes. H.264 takes
// even sizes only, so an odd canvas gets one more row or column of its own
// edge. faststart puts the index first: the file plays while it loads.
func mp4Args(w, h int, fps float64, meta [][2]string, out string, scale float64) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostats",
		"-f", "rawvideo", "-pix_fmt", "rgba", "-s", strconv.Itoa(w) + "x" + strconv.Itoa(h),
		"-framerate", strconv.FormatFloat(fps, 'f', -1, 64), "-i", "pipe:0",
		"-an", "-c:v", "libx264",
		"-vf", shrinkFilter(w, h, scale) + "pad=ceil(iw/2)*2:ceil(ih/2)*2:0:0:color=black,scale=out_color_matrix=bt709:out_range=tv:flags=lanczos+accurate_rnd+full_chroma_int,setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709:range=tv",
		"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709", "-color_range", "tv",
		"-pix_fmt", "yuv420p", "-profile:v", "high", "-preset", "medium", "-crf", "17", "-x264-params", "deblock=-1,-1:aq-mode=2:aq-strength=0.8",
		"-g", strconv.Itoa(max(1, int(2*fps))), "-movflags", "+faststart",
	}
	for _, kv := range meta {
		args = append(args, "-metadata", kv[0]+"="+kv[1])
	}
	return append(args, "-f", "mp4", "-y", out)
}

// videoSize is the size a w x h video is written at for scale: scaled,
// then even, as yuv420p needs.
func videoSize(w, h int, scale float64) (int, int) {
	sw, sh := render.ScaledSize(w, h, scale)
	return sw + sw%2, sh + sh%2
}

// shrinkFilter is the ffmpeg filter (with its comma) that scales a w x h
// video down for scale, "" when it is written as rendered.
func shrinkFilter(w, h int, scale float64) string {
	sw, sh := videoSize(w, h, scale)
	if sw >= w && sh >= h {
		return ""
	}
	return "scale=" + strconv.Itoa(sw) + ":" + strconv.Itoa(sh) + ":flags=lanczos,"
}

// webmMeta is the provenance a WebM carries: a title and a comment that
// holds what a flow GIF's comment holds. The values are already scrubbed.
func webmMeta(title string, prov [][2]string) [][2]string {
	var c strings.Builder
	for i, kv := range prov {
		if i > 0 {
			c.WriteString("; ")
		}
		c.WriteString(kv[0] + "=" + strings.ReplaceAll(kv[1], "\n", " "))
	}
	if title == "" {
		title = "taker flow"
	}
	return [][2]string{{"title", title}, {"comment", c.String()}}
}

// muxVideoArgs is the single post-encode pass that copies the pictures,
// adds chapters, lays sound effects in time, and pads the sound to the
// video's duration.
func muxVideoArgs(video, sfxPath, metaPath, out string, durationMS int) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostats", "-i", video}
	input := 1
	chapterInput := -1
	if metaPath != "" {
		chapterInput = input
		args = append(args, "-f", "ffmetadata", "-i", metaPath)
		input++
	}
	sfxInput := -1
	if sfxPath != "" {
		sfxInput = input
		args = append(args, "-i", sfxPath)
	}
	pad := ""
	if durationMS > 0 {
		pad = fmt.Sprintf(",apad=whole_dur=%.3f", float64(durationMS)/1000)
	}
	audio := sfxInput >= 0
	if audio {
		args = append(args, "-filter_complex", fmt.Sprintf("[%d:a]aresample=48000,alimiter=limit=0.95%s[a]", sfxInput, pad))
	}
	args = append(args, "-map", "0:v", "-c:v", "copy", "-map_metadata", "0")
	if chapterInput >= 0 {
		args = append(args, "-map_chapters", strconv.Itoa(chapterInput))
	}
	if audio {
		args = append(args, "-map", "[a]")
		if isMP4(out) {
			args = append(args, "-c:a", "aac", "-b:a", "128k", "-ar", "48000")
		} else {
			args = append(args, "-c:a", "libopus", "-b:a", "96k", "-ar", "48000")
		}
	}
	if isMP4(out) {
		args = append(args, "-movflags", "+faststart")
	}
	return append(args, "-y", out)
}

// muxVideo writes chapters and sound effects into the video at path in one
// ffmpeg pass, leaving the encoded pictures untouched.
func muxVideo(path, sfxPath string, chapters []Chapter, durationMS int) error {
	if sfxPath == "" && len(chapters) < 2 {
		return nil
	}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errNoFFmpeg
	}
	dir := filepath.Dir(path)
	metaPath := ""
	if len(chapters) >= 2 {
		meta, err := os.CreateTemp(dir, ".taker-mux-chapters-*.txt")
		if err != nil {
			return err
		}
		metaPath = meta.Name()
		defer os.Remove(metaPath)
		if _, err := meta.WriteString(ffmetadata(chapters)); err != nil {
			meta.Close()
			return err
		}
		if err := meta.Close(); err != nil {
			return err
		}
	}
	tmp := filepath.Join(dir, ".taker-mux-"+filepath.Base(path))
	defer os.Remove(tmp)
	args := muxVideoArgs(path, sfxPath, metaPath, tmp, durationMS)
	if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg (mux): %s", lastLine(string(out)))
	}
	return os.Rename(tmp, path)
}

// lastLine is the last nonempty line of a command's output.
func lastLine(s string) string {
	lines := strings.Fields(strings.TrimSpace(s))
	if len(lines) == 0 {
		return "no output"
	}
	text := strings.TrimSpace(s)
	for i := len(text) - 1; i >= 0; i-- {
		if text[i] == '\n' {
			if line := strings.TrimSpace(text[i+1:]); line != "" {
				return line
			}
		}
	}
	return strings.Join(lines, " ")
}

// encodeWebM plays the story into ffmpeg and writes path through a
// temporary file. With dry, nothing runs: the frames are counted only.
func encodeWebM(path string, rep *reporter, cfg *render.StoryConfig, lossless, dry bool, meta [][2]string) (*render.StoryVideo, error) {
	if dry {
		v, err := render.RenderStoryVideo(cfg, func(int, int, float64) (io.Writer, error) { return nil, nil })
		if v != nil {
			v.Width, v.Height = videoSize(v.Width, v.Height, cfg.Scale)
		}
		return v, err
	}
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errNoFFmpeg
	}
	var v *render.StoryVideo
	err = writeOutputFile(path, strings.ToLower(filepath.Ext(path)), rep, func(tmp string) error {
		var cmd *exec.Cmd
		var stdin io.WriteCloser
		var stdinBuf *bufio.Writer
		var stderr bytes.Buffer
		v, err = render.RenderStoryVideo(cfg, func(w, h int, fps float64) (io.Writer, error) {
			cmd = exec.Command(bin, ffmpegArgs(w, h, fps, lossless, meta, tmp, cfg.Scale)...)
			cmd.Stdout = io.Discard
			cmd.Stderr = &stderr
			in, err := cmd.StdinPipe()
			if err != nil {
				return nil, err
			}
			stdin = in
			stdinBuf = bufio.NewWriterSize(in, 4<<20)
			if err := cmd.Start(); err != nil {
				return nil, fmt.Errorf("start ffmpeg: %w", err)
			}
			return stdinBuf, nil
		})
		if cmd == nil || cmd.Process == nil {
			return err
		}
		var flushErr error
		if stdinBuf != nil {
			flushErr = stdinBuf.Flush()
		}
		closeErr := stdin.Close()
		werr := cmd.Wait()
		if werr != nil {
			msg := strings.TrimSpace(stderr.String())
			if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
				msg = msg[i+1:]
			}
			if msg == "" {
				msg = werr.Error()
			}
			return fmt.Errorf("ffmpeg: %s", msg)
		}
		if err != nil {
			return err
		}
		if flushErr != nil {
			return fmt.Errorf("write frames to ffmpeg: %w", flushErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close ffmpeg input: %w", closeErr)
		}
		return nil
	})
	if v != nil {
		v.Width, v.Height = videoSize(v.Width, v.Height, cfg.Scale)
	}
	return v, err
}

// flowDescription is a caption for the evidence slot, built from what the
// narration says, one numbered part per stage of the band: "Paso 1
// Petición: ... Paso 2 Respuesta: ... Paso 3 Efecto: ...". A beat goes
// with the stage its moment plays in (its phase's stage), so the two
// stages of a sent request each get their own words. The narration is
// already scrubbed. Separators are plain ASCII (": " and ". "), and the
// characters upload forms refuse (guillemets, the ellipsis, backticks,
// dashes, arrows) are spelled out or dropped.
func flowDescription(steps []FlowStep, lang, verdict string) string {
	var parts []string
	for _, st := range flowStages(steps, lang) {
		parts = append(parts, st.caption)
	}
	body := strings.Join(parts, " ")
	v := strings.TrimSpace(verdict)
	if v == "" {
		return captionText(body, lang)
	}
	// The verdict is the point: when the whole is too long the stages
	// are cut, never the verdict.
	v = captionText(sentence(v), lang)
	return strings.TrimSpace(captionTextN(body, lang, captionMax-1-utf8.RuneCountInString(v)) + " " + v)
}

// flowStage is one stage of the band as the captions tell it: "Paso 2
// Respuesta: <its beats, each citing its marks>."
type flowStage struct {
	label   string
	caption string
}

// flowStages is every stage of the band, in order, each with the beats that
// start in it. The WebM's description and every keyframe's caption are cut
// from these, so they number, cite and word a stage the same way.
func flowStages(steps []FlowStep, lang string) []flowStage {
	word := "Paso"
	if lang != "es" {
		word = "Step"
	}
	type stage struct {
		label string
		what  string // the endpoint or status, in brackets after the label
		beats []string
	}
	var stages []stage
	for _, st := range steps {
		first := len(stages)
		labels := st.Labels
		if len(labels) == 0 {
			labels = []string{st.Label}
		}
		for _, l := range labels {
			stages = append(stages, stage{label: l})
		}
		// The request's stage names the endpoint, the response's the
		// status; one stage for both says both.
		req, res := &stages[first], &stages[len(stages)-1]
		switch {
		case req == res && st.target != "" && st.status != "":
			req.what = st.target + ", " + st.status
		case req == res:
			req.what = st.target + st.status
		default:
			req.what, res.what = st.target, st.status
		}
		if st.from > 0 {
			src := "value from step "
			if lang == "es" {
				src = "valor del paso "
			}
			if req.what != "" {
				req.what += ", "
			}
			req.what += src + strconv.Itoa(st.from)
		}
		// The stage each beat starts in, from the phase that starts it;
		// a beat no phase names stays with the step's first stage.
		at := make([]int, len(st.Narration))
		for _, ph := range st.Phases {
			if ph.Beat >= 0 && ph.Beat < len(at) && ph.Stage > 0 {
				at[ph.Beat] = min(max(ph.Stage-1-first, 0), len(labels)-1)
			}
		}
		for j, n := range st.Narration {
			if j < len(st.lines) && st.lines[j] > 0 {
				// A trace stop says its line first, so the text can be
				// followed in the code without the video.
				word := "Line"
				if lang == "es" {
					word = "Línea"
				}
				n = strings.TrimSpace(word + " " + strconv.Itoa(st.lines[j]) + ": " + n)
				n = strings.TrimSuffix(n, ":")
			}
			if j < len(st.cites) {
				if c := render.CiteMarks(lang, st.cites[j]); c != "" {
					n = strings.TrimRight(strings.TrimSpace(n), ".") + " " + c
				}
			}
			stages[first+at[j]].beats = append(stages[first+at[j]].beats, sentence(n))
		}
	}
	out := make([]flowStage, len(stages))
	for i, st := range stages {
		p := fmt.Sprintf("%s %d %s", word, i+1, strings.TrimSpace(st.label))
		if st.what != "" {
			p += " (" + st.what + ")"
		}
		if len(st.beats) > 0 {
			p += ": " + strings.Join(st.beats, " ")
		}
		out[i] = flowStage{label: st.label, caption: sentence(p)}
	}
	return out
}

// captionText makes s a caption an upload form takes: boxes spelled out in
// the flow's language (angle brackets read as markup to some forms), plain
// ASCII separators, none of the characters forms refuse (guillemets, the
// ellipsis, backticks), one line, at most 500 characters cut at a word.
func captionText(s, lang string) string { return captionTextN(s, lang, captionMax) }

// captionMax is the most characters an evidence description takes.
const captionMax = 500

// captionTextN is captionText cut at maxRunes.
func captionTextN(s, lang string, maxRunes int) string {
	box := "[redacted]"
	if lang == "es" {
		box = "[redactado]"
	}
	to := " a "
	if lang != "es" {
		to = " to "
	}
	s = redactedTagRe.ReplaceAllString(s, "["+strings.Trim(box, "[]")+"$1]")
	s = strings.NewReplacer("<redacted>", box, "…", "...", "«", "\"", "»", "\"", "`", "'", "\n", " ", "\r", " ", "\t", " ",
		"–", "-", "—", "-", " → ", to, "→", to, " ← ", to, "←", to, " ⇒ ", to, "⇒", to,
		"“", "\"", "”", "\"", "‘", "'", "’", "'", "·", "-").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes < 3 {
		return ""
	}
	if utf8.RuneCountInString(s) > maxRunes {
		r := []rune(s)[:maxRunes-3]
		cut := string(r)
		if i := strings.LastIndexByte(cut, ' '); i > maxRunes/2 {
			cut = cut[:i]
		}
		s = strings.TrimRight(cut, " ,;:.") + "..."
	}
	return s
}

// sentence ends s with a full stop unless it already ends a sentence.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "!") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "…") {
		return s
	}
	return s + "."
}

// writeKeyframes writes one PNG per stage, and per card, into dir, each
// with the metadata a taker PNG carries, and reports their paths.
// writeStoryboard writes the flow's key frames on one sheet. The sheet
// shows what the frames show, so it carries the flow's redaction count.
func writeStoryboard(path string, rep *reporter, o *flowOpts, keys []render.Keyframe, dry bool) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	rep.rep.Storyboard = abs
	if dry {
		return nil
	}
	theme := o.theme
	if theme == nil {
		theme = render.DefaultTheme
	}
	img := render.Storyboard(keys, theme.UI.ChromeBg, theme.UI.TabBorder)
	if img == nil {
		return fmt.Errorf("--storyboard: the flow has no key frames")
	}
	meta := [][2]string{
		{"taker:version", version},
		{"taker:generated", rep.rep.Generated},
		{"taker:mode", "flow-storyboard"},
		{"taker:redactions", strconv.Itoa(rep.rep.Redactions)},
	}
	return writeOutput(path, ".png", rep, func() ([]byte, error) { return pngWithMeta(img, meta) })
}

func writeKeyframes(dir string, rep *reporter, keys []render.Keyframe, steps []FlowStep, dry bool) ([]KeyframeReport, error) {
	if !dry {
		if fi, err := os.Stat(dir); err == nil && !fi.IsDir() {
			return nil, fmt.Errorf("%w: --keyframes %s is not a directory", errOutUsage, dir)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("--keyframes: %v", err)
		}
	}
	var out []KeyframeReport
	for _, k := range keys {
		path := filepath.Join(dir, k.Name+".png")
		beats := make([]int, len(k.Beats))
		for i, b := range k.Beats {
			beats[i] = b + 1
		}
		red := 0 // a card shows no evidence
		if k.Step >= 0 && k.Step < len(steps) && steps[k.Step].Redactions != nil {
			red = *steps[k.Step].Redactions
		}
		meta := [][2]string{
			{"taker:version", version},
			{"taker:generated", rep.rep.Generated},
			{"taker:mode", "flow-keyframe"},
		}
		if rep.rep.Command != "" {
			meta = append(meta, [2]string{"taker:command", rep.rep.Command})
		}
		meta = append(meta, [2]string{"taker:redactions", strconv.Itoa(red)})
		if k.Card != "" {
			meta = append(meta, [2]string{"taker:keyframe", fmt.Sprintf("card=%s at_ms=%d", k.Card, k.AtMS)})
		} else {
			meta = append(meta, [2]string{"taker:keyframe", fmt.Sprintf("step=%d stage=%d beats=%s at_ms=%d", k.Step+1, k.Stage+1, joinInts(beats), k.AtMS)})
		}
		for _, h := range rep.rep.SHA256 {
			meta = append(meta, [2]string{"taker:sha256:" + h.Name, h.Sum})
		}
		if !dry {
			img := k.Image
			err := writeOutput(path, ".png", rep, func() ([]byte, error) { return pngWithMeta(img, meta) })
			if err != nil {
				return out, err
			}
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = path
		}
		out = append(out, KeyframeReport{Path: abs, Step: k.Step + 1, Stage: k.Stage + 1, Beats: beats, Card: k.Card != "", AtMS: k.AtMS, Redactions: red})
	}
	return out, nil
}

// joinInts is "1,2", "" for none.
func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

// redactedTagRe is a box of the report's narration that names its value.
var redactedTagRe = regexp.MustCompile(`<redacted( S[0-9]+)>`)
