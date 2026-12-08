package render

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// A story is a flow whose steps play out instead of popping in: an HTTP
// request fills its pane, crosses to the server and the response streams
// back; a transcript's commands are typed; marks pop when the rows that hold
// them are in. A narration band under the evidence says what each moment
// shows.
//
// The rule that keeps it evidence: every pixel of the evidence area comes
// from images the normal renderer drew, redaction included — the step as
// written (Final), the same layout before its marks (NoMarks) and with empty
// rows (Blank). Typing and streaming are crops of those images, never text
// drawn again; a partial render of a line could show the first half of a
// secret that the redaction pattern only matches whole. What is drawn on top
// — the cursor, the send arrow, the status chip, a mark's ripple — is chrome
// in the theme's UI colours, kept off the evidence text once the step
// settles.

// Animation is how a step enters.
type Animation string

const (
	AnimNone   Animation = "none"   // the image as is
	AnimReveal Animation = "reveal" // rows arrive top to bottom, marks pop
	AnimSend   Animation = "send"   // HTTP: request, the send, the response
	AnimType   Animation = "type"   // transcript: commands typed, output printed
)

// RedactRune stands for a redacted span in narration. It is drawn as a black
// box of a fixed width — not the secret's width, which would say how long
// the secret is. Written as a number, not an escape: it is a sentinel, never
// drawn as a glyph, and the icon test reads escapes as font codepoints.
const RedactRune = rune(0xE000)

// NarrationMaxLines bounds one beat in the narration card: a third line
// is a paragraph nobody reads while the evidence moves. A callout bubble
// takes CalloutMaxLines.
const (
	NarrationMaxLines = 2
	CalloutMaxLines   = 3
)

const (
	narrSizePt      = 17.0 // the narrator's sans, ~17px at 1x
	chipSizePt      = 12.0 // the stage chip
	calloutSizePt   = 13.5
	badgeSizePt     = 10.0 // a mark's letter, a card's stage number
	bandSizePt      = 13.0 // the band's labels and numbers
	bandTitlePt     = 14.0 // the band's title
	redactSizePt    = 11.0 // the band's redaction badge
	stampSizePt     = 11.5 // the honesty stamp at the canvas foot
	stampPadY       = 7
	narrPadY        = 20
	narrPadR        = chromeMargin
	narrChipGap     = 24
	chipPadX        = 16
	narrBoxRune     = 6 // cells a redaction box takes in wrapNarration
	calloutMaxW     = 640
	storyFadeFrames = 6
	calloutPad      = 18

	// Narration pace: typed at narrCPS, then held long enough to read. The
	// eye reads while the words come in, so the hold after the typing is
	// the reading time less part of the typing (narrReadOverlap of it).
	narrCPS         = 45.0
	narrReadMinMS   = 1200.0
	narrReadWordMS  = 290.0
	narrReadOverlap = 0.6
	caretBlinkMS    = 530.0

	storyTickMS = 40.0  // 25fps while anything moves
	storyProgMS = 120.0 // progress bar step during a still moment
)

// BeatFX is how a beat points at the evidence.
type BeatFX struct {
	// Pin is the mark the beat speaks of, 1 for the step's first: its
	// letter leads the line and the mark pulses as the beat starts. A
	// whole-line highlight is not a mark here (see Geometry.Pinnable).
	Pin int
	// Callout puts the beat in a bubble beside the mark (the pinned one,
	// or all the step's marks) instead of the narration card.
	Callout bool
	// Focus dims everything but the marks while the beat plays; a pin or
	// a callout focuses too.
	Focus bool
	// Zoom eases in on the marks, holds, and eases back out. On a trace
	// stop the camera follows the execution pointer instead.
	Zoom bool
	// Line makes the beat a trace stop: the execution pointer of a
	// paused debugger rests on this source line (as numbered in the
	// file) while the beat plays. 0 for none.
	Line int
	// Pane is the pane Line is read in, from 1 (a request and response
	// each number their lines from 1); 0 is the step's only or first pane.
	Pane int
}

// StoryStep is one step of a story.
type StoryStep struct {
	Label string
	// Labels, when given, name the step's stages in the band: two for a
	// sent request whose response is a stage of its own — the band moves
	// to the second as the request crosses. Empty means one stage, Label.
	Labels []string
	// Theme supplies the UI colours of what is drawn over this step: an
	// HTTP step's chip and ripple use the Burp palette its panes are in.
	Theme *Theme
	// Final is the step as the normal command writes it. NoMarks and Blank
	// are the same render without marks and without rows (see Variant);
	// with Geo they let the step play out. Without them the step shows
	// Final from its first frame.
	Final, NoMarks, Blank *image.NRGBA
	Geo                   *Geometry
	Animate               Animation
	// TypeLines are the transcript lines that are commands, typed rather
	// than printed.
	TypeLines map[int]bool
	// Beats are the narration, one per moment, already scrubbed: a
	// redacted span is RedactRune.
	Beats []string
	// BeatAt names the moment each beat starts at (a phase name: request,
	// send, response, reveal, marks, show, hold, cmd:N). "" or a short
	// slice plays the beat in order, at the next moment no beat claimed.
	BeatAt []string
	// Status is what the chip says when the response arrives ("200 OK");
	// ElapsedMS, when >= 0, is added to it.
	Status    string
	ElapsedMS int
	// StatusChip puts the chip on the response pane as it arrives even
	// when the request was not sent on screen (a response-only capture).
	StatusChip bool
	// Lang picks the chip's words: "es" or "en".
	Lang string
	// BeatFX, one per beat (a short slice leaves the rest plain).
	BeatFX []BeatFX
	// BeatVars are a trace stop's watch values, one list per beat, already
	// scrubbed (see TraceVar).
	BeatVars [][]TraceVar
	// WatchInline shows a stop's values in a pill after its line, not in
	// the watch panel beside the code.
	WatchInline bool
	// Morph walks into this step from the step before by moving the rows
	// the two share (see storymorph.go): one version of the code turning
	// into the next. It then opens with its rows in place.
	Morph bool
	// WatchTitle is the watch panel's head; "" is "Variables".
	WatchTitle string
	// Redactions is how many boxes the step's evidence carries, shown
	// in the band while it plays; with RedactAsked, a count of 0 is shown
	// too, so the step does not pass for an unmasked capture.
	Redactions  int
	RedactAsked bool
	// Tags name the value each box of the evidence hides; a beat names
	// the value of its RedactRune by the TagRune after it. None leaves the
	// render's black boxes as they are.
	Tags []BoxTag
	// Links are the values this step shares with another: underlined,
	// and on the later step labelled with where they came from.
	Links []ValueLink
	// Card sets a render with no window of its own (an HTTP exchange's
	// panes) as an inset card: cardMargin of surface around it, rounded
	// corners and a soft shadow, as a code or terminal window already is.
	Card bool
}

// fx is beat b's effects.
func (st *StoryStep) fx(b int) BeatFX {
	if b >= 0 && b < len(st.BeatFX) {
		return st.BeatFX[b]
	}
	return BeatFX{}
}

// StoryConfig is one animated story.
type StoryConfig struct {
	Steps      []StoryStep
	Title      string // drawn at the band's left edge
	Theme      *Theme // band, canvas and narration colours
	Transition Transition
	Speed      float64 // 1 is the default pace; 2 plays twice as fast
	HoldMS     int     // the still moment that ends a step
	LastHoldMS int
	Loop       int
	// FPS is a video's frame rate (RenderStoryVideo; 30 when unset).
	FPS int
	// Keyframes keeps one frame of the video per stage, and the cards'
	// settled frames: each stage's last settled frame, the evidence in full
	// with no zoom, dimming or bubble, and its narration typed.
	Keyframes bool
	// Warn, when set, hears what the story changed to keep the evidence
	// clear (a callout said in the card for want of room).
	Warn func(msg string)
	// Intro and Outro are the optional title and recap cards.
	Intro, Outro *StoryCard
	// Scale shrinks the frames written (0 or 1: as rendered; 0.5: half
	// the width and height): a lighter file for a README or a chat. Key
	// frames stay at full size: they are the evidence.
	Scale float64
	// Stamp is a small muted line at the foot of every frame and key frame
	// ("Replay of a captured exchange"); "" leaves the foot out.
	Stamp string

	// observe, in tests, sees every frame before it is quantized, with the
	// mask of pixels drawn by an overlay.
	observe func(fr *image.NRGBA, overlay *image.Alpha, info frameInfo)
}

// BeatError is a beat tied to a moment its step does not have.
type BeatError struct {
	Step, Beat int
	At         string
	Moments    []string
}

func (e *BeatError) Error() string {
	return fmt.Sprintf("step %d beat %d: no moment %q in this step (it has %s)", e.Step+1, e.Beat+1, e.At, strings.Join(e.Moments, ", "))
}

type frameInfo struct {
	step       int
	transition bool
	from, to   *image.NRGBA // a transition's end frames
	// A step frame's band position, the stage its narration chip names
	// (both in the flow), the beat whose text the card shows (-1 none)
	// and whether the status chip shows the response's status.
	band   float64
	chip   int
	text   int
	status bool
}

// StoryLayout is the canvas of a story, known before a frame is drawn.
type StoryLayout struct {
	Width, Height int
	BandH         int
	ContentH      int
	NarrH         int // 0 when no step narrates
	NarrLines     int
	NarrX         int // where the narration's text starts, right of the stage chip
	FootH         int // the stamp's strip at the canvas foot, 0 without one
}

// NarrationError is a beat that does not fit: the card takes
// NarrationMaxLines, a callout CalloutMaxLines.
type NarrationError struct {
	Step, Beat, Lines, Max int
	Callout                bool
}

func (e *NarrationError) Error() string {
	where := "the narration card"
	if e.Callout {
		where = "a callout"
	}
	return fmt.Sprintf("step %d beat %d wraps to %d lines in %s, past %d", e.Step+1, e.Beat+1, e.Lines, where, e.Max)
}

// StoryGIF is an encoded story and its timeline.
type StoryGIF struct {
	FlowGIF
	Steps     []StepTiming
	Keyframes []Keyframe // with cfg.Keyframes
}

// StepTiming is when a step plays, in ms from the start of the GIF.
type StepTiming struct {
	StartMS, EndMS int
	Phases         []PhaseTiming
	// Marks are the marks a beat can point at, each with its letter.
	Marks []MarkTiming
	// Beats say, per beat, when it plays, what it points at and how.
	Beats []BeatTiming
}

// MarkTiming is one lettered mark: Index is its place in Geometry.Marks.
type MarkTiming struct {
	Letter string
	Index  int
}

// BeatTiming is one beat as played.
type BeatTiming struct {
	Moment string // the phase it starts with
	Pin    string // the pinned mark's letter, "" for none
	// Cites are the marks the beat points at: its pin, or every mark of
	// the step for a focus, zoom or callout beat.
	Cites []string
	// Style is "card" or "callout", as asked; Fallback, a callout said in
	// the card for want of room beside the mark.
	Style          string
	Fallback       bool
	StartMS, EndMS int
}

// PhaseTiming is one moment of a step.
type PhaseTiming struct {
	Name           string
	StartMS, EndMS int
	Beat           int // index of the beat that starts here, -1 for none
	// Stage is the band position the phase starts at, 0 for the first
	// stage of the story: the "Paso N" the chip shows.
	Stage int
}

// ── Narration ────────────────────────────────────────────────────────────────

// cells is how many character cells s takes in wrapNarration.
func narrCells(s string) int {
	n := 0
	for _, r := range s {
		if r == RedactRune {
			n += narrBoxRune
		} else if TagOf(r) > 0 {
			continue
		} else {
			n++
		}
	}
	return n
}

// wrapNarration is wrapBy in character cells.
func wrapNarration(text string, cols int) []string { return wrapBy(text, cols, narrCells, 1) }

// storyFonts are the sans sizes a story draws with.
type storyFonts struct {
	narr, chip, callout, badge, stamp, redact *uiFont
}

var storyFontsFor = sync.OnceValues(func() (*storyFonts, error) {
	var f storyFonts
	var err error
	for _, x := range []struct {
		dst  **uiFont
		size float64
	}{{&f.narr, narrSizePt}, {&f.chip, chipSizePt}, {&f.callout, calloutSizePt}, {&f.badge, badgeSizePt}, {&f.stamp, stampSizePt}, {&f.redact, redactSizePt}} {
		if *x.dst, err = uiFontFor(x.size); err != nil {
			return nil, fmt.Errorf("load the story font: %w", err)
		}
	}
	return &f, nil
})

// pinW is the room the pin badge takes at the start of a narration line.
func (f *storyFonts) pinW() int { return f.badgesW(1) }

// badgesW is the room n mark badges take at the start of a narration line,
// a small gap between them.
func (f *storyFonts) badgesW(n int) int {
	if n <= 0 {
		return 0
	}
	d := f.narr.ascent + f.narr.descent
	return n*d + (n-1)*badgeGap + 10
}

// badgeGap is the gap between two mark badges in the card.
const badgeGap = 4

// maxCardBadges is the most mark badges the card shows before a beat; a
// beat that cites more says them in the caption only.
const maxCardBadges = 3

// cardCites is how many mark badges the card shows before beat b: its pin,
// or every mark of the step when it focuses, zooms or calls out without
// one, as cites names them; none past maxCardBadges.
func (st *StoryStep) cardCites(b int) int {
	n := 0
	if st.Geo != nil {
		n = len(st.Geo.Pinnable())
	}
	fx := st.fx(b)
	switch {
	case fx.Pin > 0 && fx.Pin <= n:
		return 1
	case fx.Line > 0:
		return min(len(st.lineMarks(b)), maxCardBadges)
	case !fx.Focus && !fx.Zoom && !fx.Callout, n > maxCardBadges:
		return 0
	}
	return n
}

// lines wraps beat text for a callout, or for the card (maxW wide) after
// badges mark badges.
func (f *storyFonts) lines(text string, maxW int, callout bool, badges int) []string {
	if callout {
		c := f.callout
		return wrapBy(text, calloutMaxW-2*calloutPad, func(s string) int { return c.width(s, false) }, c.runeW(' ', false))
	}
	maxW -= f.badgesW(badges)
	n := f.narr
	return wrapBy(text, maxW, func(s string) int { return n.width(s, false) }, n.runeW(' ', false))
}

// stageChip is what the chip left of the narration says: "Paso 2 · Respuesta".
func stageChip(lang string, n int, label string) string {
	word := "Step"
	if lang == "es" {
		word = "Paso"
	}
	head := word + " " + strconv.Itoa(n)
	// An unlabelled step falls back to "Step N"; repeating it would read
	// "Step 1 · Step 1".
	if label == "" || label == head || label == "Step "+strconv.Itoa(n) {
		return head
	}
	return head + " · " + label
}

// lineChip is a stage chip while a trace stop speaks: the line it is at,
// as a debugger names it.
func lineChip(chip string, line int, pane string) string {
	if pane != "" {
		return chip + " · " + pane + " L" + strconv.Itoa(line)
	}
	return chip + " · L" + strconv.Itoa(line)
}

// linePane is the pane a stop's chip names: the title of the pane its
// line is in, when the step has two and the stage's label is the other.
func (st *StoryStep) linePane(fx BeatFX, label string) string {
	if st.Geo == nil || len(st.Geo.Panels) < 2 || fx.Pane < 1 || fx.Pane > len(st.Geo.Panels) {
		return ""
	}
	if t := st.Geo.Panels[fx.Pane-1].Title; t != label {
		return t
	}
	return ""
}

// beatMS is how long a beat needs: typed, then held to finish reading.
// Reading starts with the first word typed, so the hold is the reading
// time (narrReadWordMS a word) less narrReadOverlap of the typing, and at
// least narrReadMinMS.
func beatMS(text string, speed float64) float64 {
	runes := 0
	for _, r := range text {
		if r != '\n' && TagOf(r) == 0 {
			runes++
		}
	}
	words := len(strings.Fields(text))
	typeMS := float64(runes) * 1000 / narrCPS
	return (typeMS + math.Max(narrReadMinMS, narrReadWordMS*float64(words)-narrReadOverlap*typeMS)) / speed
}

// ── Layout ───────────────────────────────────────────────────────────────────

// LayoutStory sizes the canvas: the band, the largest step, and a narration
// card tall enough for the longest beat. A beat that does not fit is a
// *NarrationError.
func LayoutStory(steps []StoryStep) (StoryLayout, error) {
	lay := StoryLayout{BandH: flowBandH}
	narrates := false
	for _, s := range steps {
		if s.Final == nil {
			return lay, fmt.Errorf("a step has no image")
		}
		b := s.Final.Bounds()
		if s.Card {
			b = b.Inset(-cardMargin)
		}
		if m, ext := traceRoom(&s), watchExt(&s); m > 0 || ext > 0 {
			// Room beside the window for the trace's pointer, and for
			// the watch panel right of it.
			b.Min.X -= m
			b.Max.X += max(m, ext)
		}
		lay.Width, lay.ContentH = max(lay.Width, b.Dx()), max(lay.ContentH, b.Dy())
		narrates = narrates || len(s.Beats) > 0
	}
	if !narrates {
		lay.Height = lay.BandH + lay.ContentH
		return lay, nil
	}
	f, err := storyFontsFor()
	if err != nil {
		return lay, err
	}
	chipW, stage := 0, 0
	for _, s := range steps {
		for _, l := range s.stages() {
			stage++
			chipW = max(chipW, f.chip.width(stageChip(s.Lang, stage, l), true)+2*chipPadX)
			for _, fx := range s.BeatFX {
				if fx.Line > 0 {
					chipW = max(chipW, f.chip.width(lineChip(stageChip(s.Lang, stage, l), fx.Line, s.linePane(fx, l)), true)+2*chipPadX)
				}
			}
		}
	}
	lay.NarrX = chromeMargin + chipW + narrChipGap
	maxW := lay.Width - lay.NarrX - narrPadR
	lines := 1
	for i, s := range steps {
		for j, b := range s.Beats {
			fx := s.fx(j)
			ls := f.lines(b, maxW, fx.Callout, s.cardCites(j))
			limit := NarrationMaxLines
			if fx.Callout {
				limit = CalloutMaxLines
			}
			if len(ls) > limit {
				return lay, &NarrationError{Step: i, Beat: j, Lines: len(ls), Max: limit, Callout: fx.Callout}
			}
			if fx.Callout {
				// The card says it too: in a keyframe, or when no room
				// beside the mark is free.
				ls = f.lines(b, maxW, false, s.cardCites(j))
				if len(ls) > CalloutMaxLines {
					return lay, &NarrationError{Step: i, Beat: j, Lines: len(ls), Max: CalloutMaxLines}
				}
			}
			lines = max(lines, len(ls))
		}
	}
	lay.NarrLines = lines
	lay.NarrH = 2*narrPadY + lines*f.narr.lineH
	lay.Height = lay.BandH + lay.ContentH + lay.NarrH
	return lay, nil
}

// ── Story state ──────────────────────────────────────────────────────────────

// contentState is everything that decides the evidence area of a frame.
// It is comparable, so a frame that would come out the same is not drawn.
type contentState struct {
	done, partial int   // rows of the reveal order shown, cells of the next
	marks         uint8 // bit p: panel p shows its marks
	ripple        int8  // panel+1 whose marks ripple, 0 none
	rippleK       int16 // ripple progress, 0..s.rippleSteps()
	arrowK        int16 // send arrow progress, -1 none
	bandK         int16 // 0..s.bandSteps(): how far the band moved to the step's second stage
	chip          int8  // 0 none, 1 sending, 2 status
	spin          int8  // spinner frame
	press         int16 // send button: 0 none, 1 idle, 2.. pressed (s.pressSteps())
	ms            int32 // the sending chip's live count, -1 none
	cursor        bool
}

type narrState struct {
	beat, chars int
	caret       bool
	caretA      uint8 // 0..255; a soft pulse in a video, 230 or 0 in a GIF
}

const (
	rippleSteps = 12
	rippleMS    = 520.0
	arrowSteps  = 16
	arrowMS     = 620.0
	pulseMS     = 260.0
	spinMS      = 80.0
	pressMS     = 460.0
	pressSteps  = 12
)

// The GIF keeps its coarse frame counts. A video samples motion at its own
// rate, never coarser than those counts, so a slow render at 60fps still
// moves every frame instead of jumping in GIF-sized steps.
func (s *story) rippleSteps() int {
	if s.fps == 0 {
		return rippleSteps
	}
	return max(rippleSteps, int(math.Round(rippleMS/s.speed/s.tick)))
}

func (s *story) arrowSteps() int {
	if s.fps == 0 {
		return arrowSteps
	}
	return max(arrowSteps, int(math.Round(arrowMS/s.speed/s.tick)))
}

func (s *story) pressSteps() int {
	if s.fps == 0 {
		return pressSteps
	}
	return max(pressSteps, int(math.Round(pressMS/s.speed/s.tick)))
}

func (s *story) bandSteps() int {
	if s.fps == 0 {
		return arrowSteps
	}
	return max(arrowSteps, int(math.Round(bandInMS*2/s.speed/s.tick)))
}

// phase is one moment of a step. motion gives the evidence state at t ms
// into the phase; past anim it must return the phase's settled state.
type phase struct {
	name   string
	anim   float64
	beat   int
	motion func(t float64) contentState
	dur    float64
	start  float64
	key    bool // sent as a whole frame: the step has settled
	follow bool // carries on the moment before it: starts no beat
	live   bool // motion keeps moving past anim (the spinner of a send that waits)
}

type storyStep struct {
	StoryStep
	idx    int
	ox, oy int   // where the step sits inside the content area
	order  []int // Geo.Rows indices in reveal order
	narr   [][]string
	phases []phase
	dur    float64
	beatAt []float64     // start of each beat in step time
	split  bool          // two stages: the band moves on as the request crosses
	badges []image.Point // where each mark's number sits, in step coordinates
	// callouts are the placed bubbles; a callout beat without one (no free
	// room) is said in the card, noted, its mark pulsing.
	callouts map[int]calloutPlace
	noted    map[int]bool
	// foot is each beat as the narration card wraps it: what the card
	// shows of a callout beat once its bubble has gone.
	foot [][]string
	// beatStage is the stage (0 or 1 of a split step) each beat starts in;
	// switchAt, when a split step's second stage starts (dur if never).
	beatStage []int
	switchAt  float64
	bandN     int16 // how finely this step's band move is sampled
	// sendAt is when the Send button is pressed on a split step: the first
	// stage's beats settle before it, not at the second stage's switch.
	sendAt float64
	// pins are the Geo.Marks a beat can point at (Pin n is pins[n-1]);
	// letter0 is the flow-wide letter of the first.
	pins    []int
	letter0 int
	// pulseAt is when each beat's ring plays: at the beat, or once its
	// marks are on screen if they come later.
	pulseAt []float64
	// carry is the box that flies in from the step before; it waits at
	// its place until the row it is in is shown.
	carry *carry
	// stops are the trace's stops by beat, stopBeats their beats in order;
	// the pointer's tip sits at arrowTip when hasArrow. lead is how long
	// each beat's words wait (a stop's pointer travel and landing), trWin
	// the camera's window at each stop of a zooming run.
	stops     map[int]*traceStop
	stopBeats []int
	arrowTip  int
	hasArrow  bool
	lead      []float64
	trWin     map[int][4]float64
	// fit is the step's own framing when it is much smaller than the
	// area (z 1 or less: the whole area).
	fit zoomView
	// barePx is where Final and Blank share their RGB, one entry per step
	// pixel: the only surface the trace's band may tint.
	barePx []bool
	// watchAt is where the watch panel starts, in step coordinates.
	watchAt  image.Point
	hasWatch bool
}

// pulseTimes is when each beat's ring may play: its start, or the first
// moment after it that every panel its marks are in shows them (+Inf when
// none in its span does). A ring never circles a box that is not there.
func (s *story) pulseTimes(st *storyStep) []float64 {
	out := make([]float64, len(st.Beats))
	for b := range out {
		out[b] = st.beatAt[b]
		need := st.markPanels(b)
		if need == 0 || st.Animate == AnimNone || math.IsInf(out[b], 0) {
			continue
		}
		// Marks that never show in the beat get no ring at all.
		_, end := st.beatSpan(b)
		at := math.Inf(1)
		for t := out[b]; t < end; t += s.tick {
			if st.marksAt(t)&need == need {
				at = t
				break
			}
		}
		out[b] = at
	}
	return out
}

// markPanels is the panels (as bits) the marks beat b points at are in.
func (st *storyStep) markPanels(b int) uint8 {
	reg := st.region(b)
	var need uint8
	if st.Geo == nil || reg.Empty() {
		return 0
	}
	for _, m := range st.Geo.Marks {
		if m.Rect.Overlaps(reg) && m.Panel < 8 {
			need |= 1 << m.Panel
		}
	}
	return need
}

// marksAt is the panels whose marks are up at step time t.
func (st *storyStep) marksAt(t float64) uint8 {
	for _, ph := range st.phases {
		if t >= ph.start && t < ph.start+ph.dur {
			mt := t - ph.start
			if !ph.live {
				mt = math.Min(mt, ph.anim)
			}
			return ph.motion(mt).marks
		}
	}
	return 0xff
}

// letter is the letter of pinnable mark j (from 0).
func (st *storyStep) letter(j int) string { return MarkLetter(st.letter0 + j) }

// cites are the letters of the marks beat b points at: its pin, or every
// mark of the step when it focuses, zooms or calls out without one.
func (st *storyStep) cites(b int) []string {
	fx := st.fx(b)
	if fx.Pin > 0 && fx.Pin <= len(st.pins) {
		return []string{st.letter(fx.Pin - 1)}
	}
	if fx.Line > 0 {
		// A trace stop speaks of the marks on its line.
		var out []string
		for _, j := range st.lineMarks(b) {
			out = append(out, st.letter(j))
		}
		return out
	}
	if !fx.Focus && !fx.Zoom && !fx.Callout {
		return nil
	}
	var out []string
	for j := range st.pins {
		out = append(out, st.letter(j))
	}
	return out
}

// lineMarks is the pinnable marks (as indices into Pinnable) on trace
// stop b's line.
func (st *StoryStep) lineMarks(b int) []int {
	n := st.fx(b).Line
	if n <= 0 || st.Geo == nil {
		return nil
	}
	var out []int
	for j, m := range st.Geo.Pinnable() {
		for _, r := range st.Geo.Rows {
			if !r.Gap && r.Line == n && onPane(r, st.fx(b).Pane) && r.Rect.Overlaps(st.Geo.Marks[m].Rect) {
				out = append(out, j)
				break
			}
		}
	}
	return out
}

// CiteMarks is how a caption names the marks it speaks of: "(marca A)",
// "(marcas B y C)"; "" for none.
func CiteMarks(lang string, letters []string) string {
	if len(letters) == 0 {
		return ""
	}
	one, many, and := "mark", "marks", " and "
	if lang == "es" {
		one, many, and = "marca", "marcas", " y "
	}
	if len(letters) == 1 {
		return "(" + one + " " + letters[0] + ")"
	}
	return "(" + many + " " + strings.Join(letters[:len(letters)-1], ", ") + and + letters[len(letters)-1] + ")"
}

// stages is how many circles of the band the step takes.
func (st *StoryStep) stages() []string {
	if len(st.Labels) > 0 {
		return st.Labels
	}
	return []string{st.Label}
}

type story struct {
	// scaled is the last area applyFX scaled, kept until the area is
	// composed again.
	scaled struct {
		ok  bool
		v   zoomView
		of  *image.NRGBA
		pix []byte
	}
	// flat plays a step in the whole area, its framing left out: how a
	// key frame is cut.
	flat   bool
	cfg    *StoryConfig
	lay    StoryLayout
	f      *flow
	m      *metrics
	fonts  *storyFonts
	cards  *cardFonts
	ui     UIColors
	steps  []*storyStep
	stage  []int // the band position each step starts at
	speed  float64
	titleX int
	title  string
	titleF *uiFont
	cardBG *image.NRGBA // the cards' surface, made once
	// tick and progMS are how often a moving and a still moment are
	// sampled; fps, for a video, sets the frame count of a transition.
	tick, progMS, fps float64
	keys              []Keyframe
	// climax is the last step's red peak (nil: none).
	climax *climaxPlan
}

// RenderStory composes and encodes a story.
func RenderStory(cfg *StoryConfig) (*StoryGIF, error) {
	s, err := newStory(cfg)
	if err != nil {
		return nil, err
	}
	w, h := ScaledSize(s.lay.Width, s.lay.Height, cfg.Scale)
	fs := newFrameSink(w, h)
	fs.pins = s.surfaces()
	var sink storySink = gifSink{fs}
	if w != s.lay.Width || h != s.lay.Height {
		sink = scaleSink{to: sink, w: w, h: h}
	}
	timing, _ := s.run(sink)
	g, err := fs.encode(cfg.Loop)
	if err != nil {
		return nil, err
	}
	return &StoryGIF{FlowGIF: *g, Steps: timing, Keyframes: s.keys}, nil
}

// run plays every step into sink and returns the timeline and its length.
func (s *story) run(sink storySink) ([]StepTiming, float64) {
	buf := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.Height))
	s.drawStamp(buf) // the foot is never drawn over: it stays
	var timing []StepTiming
	clock := 0.0
	n := len(s.steps)
	var prevLast *image.NRGBA
	if s.cfg.Intro != nil {
		clock += s.playCard(sink, buf, s.cfg.Intro, false, clock, 0)
		prevLast = cloneNRGBA(buf)
	}
	for i, st := range s.steps {
		if i > 0 {
			// The box that flies in is drawn by the flight, not faded in
			// at its place before it lands.
			c := st.carry
			st.carry = nil
			first := s.firstFrame(st)
			st.carry = c
			clock += s.transition(sink, prevLast, first, s.lastStage(i-1), s.stage[i], s.steps[i-1], st, 1)
		} else if prevLast != nil {
			clock += s.transition(sink, prevLast, s.firstFrame(st), -1, 0, nil, st, 1)
		}
		tm := StepTiming{StartMS: int(math.Round(clock))}
		for _, ph := range st.phases {
			tm.Phases = append(tm.Phases, PhaseTiming{
				Name: ph.name, Beat: ph.beat, Stage: s.stage[i] + st.phaseStage(ph),
				StartMS: int(math.Round(clock + ph.start)), EndMS: int(math.Round(clock + ph.start + ph.dur)),
			})
		}
		for j := range st.pins {
			tm.Marks = append(tm.Marks, MarkTiming{Letter: st.letter(j), Index: st.pins[j]})
		}
		for b := range st.Beats {
			bt := BeatTiming{Cites: st.cites(b), Style: "card", Fallback: st.noted[b]}
			if fx := st.fx(b); fx.Pin > 0 && fx.Pin <= len(st.pins) {
				bt.Pin = st.letter(fx.Pin - 1)
			}
			if st.fx(b).Callout || st.noted[b] {
				bt.Style = "callout"
			}
			for _, ph := range st.phases {
				if ph.beat == b {
					bt.Moment = ph.name
				}
			}
			from, to := st.beatSpan(b)
			bt.StartMS, bt.EndMS = int(math.Round(clock+from)), int(math.Round(clock+to))
			tm.Beats = append(tm.Beats, bt)
		}
		s.play(sink, buf, st, clock)
		clock += st.dur
		tm.EndMS = int(math.Round(clock))
		timing = append(timing, tm)
		prevLast = cloneNRGBA(buf)
	}
	last, lastPos, lastStep := prevLast, s.lastStage(n-1), s.steps[n-1]
	if s.cfg.Outro != nil {
		total := s.lastStage(n-1) + 1
		took, t0 := s.cardIn(sink, prevLast, s.cfg.Outro, true, lastPos, total, lastStep)
		clock += took
		clock += s.playCard(sink, buf, s.cfg.Outro, true, clock, t0)
		last, lastPos, lastStep = cloneNRGBA(buf), total, nil
	}
	// A GIF loops back to the start; a video ends on the last scene.
	if s.cfg.Loop == 0 && (n > 1 || s.cfg.Intro != nil || s.cfg.Outro != nil) && s.fps == 0 {
		if s.cfg.Intro != nil {
			clock += s.transition(sink, last, s.cardFrame(s.cfg.Intro, false, 0), lastPos, -1, lastStep, nil, -1)
		} else {
			clock += s.transition(sink, last, s.firstFrame(s.steps[0]), lastPos, 0, lastStep, s.steps[0], -1)
		}
	}
	return timing, clock
}

// lastStage is the band position step i ends at.
func (s *story) lastStage(i int) int { return s.stage[i] + len(s.steps[i].stages()) - 1 }

func cloneNRGBA(img *image.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(img.Rect)
	copy(out.Pix, img.Pix)
	return out
}

func newStory(cfg *StoryConfig) (*story, error) { return newStoryAtFPS(cfg, 0) }

// newStoryVideo is newStory with the video's frame rate known before any
// phase or motion closure is planned.
func newStoryVideo(cfg *StoryConfig, fps float64) (*story, error) {
	if fps <= 0 {
		fps = 30
	}
	return newStoryAtFPS(cfg, fps)
}

func newStoryAtFPS(cfg *StoryConfig, fps float64) (*story, error) {
	n := len(cfg.Steps)
	if n < 1 || n > MaxFlowSteps {
		return nil, fmt.Errorf("a story takes 1 to %d steps, got %d", MaxFlowSteps, n)
	}
	m, err := metricsFor()
	if err != nil {
		return nil, err
	}
	bm, err := bandMetricsFor()
	if err != nil {
		return nil, err
	}
	fonts, err := storyFontsFor()
	if err != nil {
		return nil, err
	}
	theme := cfg.Theme
	if theme == nil {
		theme = DefaultTheme
	}
	speed := cfg.Speed
	if speed <= 0 {
		speed = 1
	}
	var labels []string
	var stage []int
	for i, st := range cfg.Steps {
		if st.Final == nil {
			return nil, fmt.Errorf("step %d has no image", i+1)
		}
		stage = append(stage, len(labels))
		labels = append(labels, st.stages()...)
	}
	if len(labels) > MaxFlowSteps {
		return nil, fmt.Errorf("a story takes 1 to %d stages, got %d", MaxFlowSteps, len(labels))
	}
	lay, err := LayoutStory(cfg.Steps)
	if err != nil {
		return nil, err
	}
	if cfg.Stamp != "" {
		lay.FootH = StampH()
		lay.Height += lay.FootH
	}
	if lay.Width > MaxImageSide || lay.Height > MaxImageSide {
		return nil, fmt.Errorf("the story canvas would be %dx%d, past the %dpx browsers can decode",
			lay.Width, lay.Height, MaxImageSide)
	}
	tick, progMS := storyTickMS, storyProgMS
	if fps > 0 {
		tick, progMS = 1000/fps, 1000/fps
	}
	s := &story{cfg: cfg, lay: lay, m: m, fonts: fonts, ui: theme.UI, speed: speed, stage: stage,
		tick: tick, progMS: progMS, fps: fps}
	s.f = &flow{cfg: &FlowConfig{Transition: cfg.Transition}, lay: FlowLayout{Width: lay.Width, Height: lay.Height, BandH: flowBandH},
		ui: theme.UI, m: bm, pal: newStepperPalette(theme.UI)}
	// A stage not reached yet still reads at the band's size.
	s.f.pal.muted = mix(s.f.pal.muted, s.f.pal.done, 0.3)
	// The title takes the band's left edge; the stepper centres in the rest.
	off := 0
	if t := strings.TrimSpace(cfg.Title); t != "" {
		tf, err := bandTitleFont()
		if err != nil {
			return nil, err
		}
		s.titleF = tf
		s.title = ellipsizeRight(sansFace{f: tf, medium: true}, t, lay.Width*9/25)
		s.titleX = flowPadX
		off = s.titleX + tf.width(s.title, true) + 2*flowConnGap
	}
	// The redaction badge takes the band's right end.
	badgeW := 0
	for i := range cfg.Steps {
		badgeW = max(badgeW, s.redactBadgeW(&cfg.Steps[i]))
	}
	if badgeW > 0 {
		badgeW += flowConnGap
	}
	band := layoutStepper(bm, labels, lay.Width-off-badgeW)
	for j := range band.cx {
		band.cx[j] += off
		band.labelX[j] += off
	}
	for j := range band.conn {
		band.conn[j][0] += off
		band.conn[j][1] += off
	}
	s.f.band = band
	if cfg.Intro != nil || cfg.Outro != nil {
		if s.cards, err = loadCardFonts(); err != nil {
			return nil, err
		}
	}
	maxW := lay.Width - lay.NarrX - narrPadR
	letters := 0
	for i, cs := range cfg.Steps {
		st := &storyStep{StoryStep: cs, idx: i, split: len(cs.Labels) == 2, letter0: letters}
		if st.Geo != nil {
			// Letters run across the flow: the same rule decides them
			// wherever a pin is resolved.
			st.pins = st.Geo.Pinnable()
			letters += len(st.pins)
		}
		if st.Theme == nil {
			st.Theme = theme
		}
		st.ox = (lay.Width - st.Final.Rect.Dx()) / 2
		if ext := watchExt(&st.StoryStep); ext > 0 {
			// The code and its watch panel sit in the middle together.
			m := traceRoom(&st.StoryStep)
			st.ox = (lay.Width-(m+st.Final.Rect.Dx()+ext))/2 + m
		}
		if st.Card {
			st.oy = cardMargin
			if spare := lay.ContentH - st.Final.Rect.Dy() - 2*cardMargin; spare > 0 {
				st.oy += int(float64(spare) * shortStepRise)
			}
		} else if spare := lay.ContentH - st.Final.Rect.Dy(); spare > 0 {
			// A step shorter than the flow's tallest sits a little above
			// the middle of the area, not at its top with the room under
			// it. It is moved, never scaled: the text keeps its size.
			st.oy = int(float64(spare) * shortStepRise)
		}
		st.BeatFX = slices.Clone(st.BeatFX)
		st.callouts, st.noted = map[int]calloutPlace{}, map[int]bool{}
		if st.Geo == nil || st.NoMarks == nil || st.Blank == nil || !sameRect(st.Final, st.NoMarks, st.Blank) {
			st.Animate = AnimNone
		}
		if st.Geo != nil && st.NoMarks != nil && st.Blank != nil && sameRect(st.Final, st.NoMarks, st.Blank) {
			st.badges = placeBadges(st)
		}
		st.fit = s.fitView(st)
		s.layoutTrace(st)
		for j, b := range st.Beats {
			fx := st.fx(j)
			lines := fonts.lines(b, maxW, fx.Callout, st.cardCites(j))
			st.foot = append(st.foot, fonts.lines(b, maxW, false, st.cardCites(j)))
			if fx.Callout && !st.region(j).Empty() {
				if pl, ls, ok := s.placeCallout(st, j); ok {
					st.callouts[j], lines = pl, ls
				} else {
					// No free room beside the mark: the card says it.
					st.BeatFX[j] = BeatFX{Pin: fx.Pin, Focus: true, Zoom: fx.Zoom}
					st.noted[j] = true
					lines = st.foot[j]
					if cfg.Warn != nil {
						cfg.Warn(fmt.Sprintf("step %d beat %d: no free room beside the mark for the callout; the narration card says it", i+1, j+1))
					}
				}
			}
			st.narr = append(st.narr, lines)
		}
		if err := s.plan(st, i == n-1); err != nil {
			return nil, err
		}
		s.steps = append(s.steps, st)
	}
	for _, c := range []struct {
		card  *StoryCard
		outro bool
	}{{cfg.Intro, false}, {cfg.Outro, true}} {
		if c.card != nil {
			if err := s.checkCard(c.card, c.outro); err != nil {
				return nil, err
			}
		}
	}
	for i := 1; i < len(s.steps); i++ {
		s.steps[i].carry = findCarry(s.steps[i-1], s.steps[i])
	}
	s.climax = s.planClimax()
	return s, nil
}

func sameRect(a, b, c *image.NRGBA) bool { return a.Rect == b.Rect && a.Rect == c.Rect }

// ── Planning ─────────────────────────────────────────────────────────────────

// plan lays out a step's phases and their durations. A beat tied to a
// moment starts with that phase; the others go, in order, to the phases
// that open a moment (the request, the response, each command) and no beat
// claimed; a beat left over gets a still phase of its own. Every beat stays
// up long enough to be read.
func (s *story) plan(st *storyStep, last bool) error {
	sp := 1 / s.speed
	st.bandN = int16(s.bandSteps())
	var phases []phase
	switch st.Animate {
	case AnimSend, AnimReveal:
		phases = s.planHTTPOrReveal(st, sp)
	case AnimType:
		phases = s.planType(st, sp)
	}
	if len(phases) == 0 {
		final := s.settled(st)
		phases = []phase{{name: "show", motion: func(float64) contentState { return final }}}
	}
	final := s.settled(st)
	hold := float64(s.cfg.HoldMS)
	if last {
		hold = float64(s.cfg.LastHoldMS)
	}
	holdPh := phase{name: "hold", anim: hold * sp, beat: -1, key: true, follow: true,
		motion: func(float64) contentState { return final }}
	for i := range phases {
		phases[i].beat = -1
	}
	at := func(b int) string {
		if b < len(st.BeatAt) {
			return st.BeatAt[b]
		}
		return ""
	}
	// Tied beats first, so the ones in order go around them.
	holdBeat := -1
	for b := range st.Beats {
		name := at(b)
		if name == "" {
			continue
		}
		if name == "hold" {
			holdBeat = b
			continue
		}
		k := -1
		for i := range phases {
			if phases[i].name == name {
				k = i // the last "marks" is the one that shows the finding
			}
		}
		if k < 0 {
			var names []string
			for _, p := range phases {
				if !slices.Contains(names, p.name) {
					names = append(names, p.name)
				}
			}
			return &BeatError{Step: st.idx, Beat: b, At: name, Moments: append(names, "hold")}
		}
		if phases[k].beat >= 0 {
			return &BeatError{Step: st.idx, Beat: b, At: name, Moments: []string{"one beat per moment"}}
		}
		phases[k].beat = b
	}
	next := 0
	for b := range st.Beats {
		if at(b) != "" {
			continue
		}
		if st.stopOf(b) != nil {
			// A stop plays once the code is all shown, and every beat
			// after it in turn.
			next = len(phases)
		}
		for next < len(phases) && (phases[next].follow || phases[next].beat >= 0) {
			next++
		}
		if next < len(phases) {
			phases[next].beat = b
			next++
			continue
		}
		bb := b
		phases = append(phases, phase{name: "explain", beat: bb, motion: func(float64) contentState { return final }})
		next = len(phases)
	}
	holdPh.beat = holdBeat
	phases = append(phases, holdPh)
	for i := range phases {
		phases[i].dur = math.Max(phases[i].anim, storyTickMS)
	}
	// A beat runs from its phase to the next one that starts a beat. When
	// it needs longer, the last phase of that span before any send waits:
	// a beat about the request keeps the request on screen, its marks up,
	// until it is read, and only then is the request sent.
	for i := range phases {
		if phases[i].beat < 0 {
			continue
		}
		span, end, sent := 0.0, i, false
		for j := i; j < len(phases); j++ {
			if st.split && j > i && phases[j].name == "send" {
				break
			}
			if j > i && (phases[j].beat >= 0 || phases[j].name == "hold") {
				break
			}
			span += phases[j].dur
			sent = sent || (j > i && phases[j].name == "send")
			if !sent {
				end = j
			}
		}
		need := beatMS(st.Beats[phases[i].beat], s.speed)
		if st.stopOf(phases[i].beat) != nil {
			need = s.traceNeed(st, phases[i].beat)
		}
		if need > span {
			phases[end].dur += need - span
		}
	}
	st.beatStage = make([]int, len(st.Beats))
	for i := range phases {
		if b := phases[i].beat; b >= 0 {
			st.beatStage[b] = st.phaseStage(phases[i])
		}
	}
	t := 0.0
	st.beatAt = make([]float64, len(st.Beats))
	for i := range st.beatAt {
		st.beatAt[i] = math.Inf(1)
	}
	for i := range phases {
		phases[i].start = t
		if b := phases[i].beat; b >= 0 {
			st.beatAt[b] = t
		}
		t += phases[i].dur
	}
	st.phases = phases
	st.dur = t
	st.lead = make([]float64, len(st.Beats))
	for b := range st.lead {
		st.lead[b] = s.traceLead(st, b)
	}
	st.pulseAt = s.pulseTimes(st)
	st.switchAt = t
	for _, ph := range phases {
		if st.phaseStage(ph) == 1 {
			st.switchAt = ph.start
			break
		}
	}
	st.sendAt = st.switchAt
	if st.split {
		for _, ph := range phases {
			if ph.name == "send" {
				st.sendAt = ph.start
				break
			}
		}
	}
	return nil
}

// phaseStage is the stage, 0 or 1, a phase starts in.
func (st *storyStep) phaseStage(ph phase) int { return st.bandStage(ph.motion(0).bandK) }

// bandStage is the stage, 0 or 1, of a frame whose band is bandK of the way
// to the step's second stage: the one clock the stepper, the narration chip
// and the progress bar read. It turns at half way, where the band's next
// circle becomes the brighter one.
func (st *storyStep) bandStage(bandK int16) int {
	bs := int(st.bandN)
	if bs <= 0 {
		bs = arrowSteps
	}
	if st.split && bandK >= int16(bs/2) {
		return 1
	}
	return 0
}

// stageSpan is when stage k of the step runs, in step time.
func (st *storyStep) stageSpan(k int) (from, to float64) {
	if !st.split {
		return 0, st.dur
	}
	if k == 0 {
		return 0, st.switchAt
	}
	return st.switchAt, st.dur
}

// shownBeat is the beat whose text the narration shows at stage k: the
// beat on screen if it belongs to that stage, else none (-1). A beat about
// the request leaves the card when the response's stage begins.
func (st *storyStep) shownBeat(beat, k int) int {
	if beat >= 0 && st.beatStage[beat] != k {
		return -1
	}
	return beat
}

// settled is the state a step ends in: everything shown, marks on, the
// status chip (if the step sent a request) still up.
func (s *story) settled(st *storyStep) contentState {
	c := contentState{done: len(st.order), marks: 0xff, arrowK: -1}
	if st.Animate != AnimNone && st.responsePanel() >= 0 && (st.Animate == AnimSend || st.StatusChip) {
		c.chip = 2
	}
	if st.split {
		c.bandK = int16(s.bandSteps())
	}
	if st.Animate == AnimSend && len(st.Geo.Panels) == 2 {
		c.press = 1
	}
	return c
}

// responsePanel is the index of the pane the status chip sits on, -1 for
// none.
func (st *storyStep) responsePanel() int {
	if st.Geo == nil {
		return -1
	}
	switch len(st.Geo.Panels) {
	case 2:
		return 1
	case 1:
		if st.Geo.Panels[0].Name == "Response" && !st.Geo.Panels[0].TitleBand.Empty() {
			return 0
		}
	}
	return -1
}

func (st *storyStep) rowsOf(panel int) []int {
	var out []int
	for i, r := range st.Geo.Rows {
		if r.Panel == panel {
			out = append(out, i)
		}
	}
	return out
}

func (st *storyStep) hasMarks(panel int) bool {
	for _, m := range st.Geo.Marks {
		if m.Panel == panel {
			return true
		}
	}
	return false
}

// timedRows is a reveal: row i of the order becomes visible at at[i].
type timedRows struct {
	base int // order index of at[0]
	at   []float64
}

func (tr timedRows) done(t float64) int {
	n := 0
	for _, a := range tr.at {
		if t >= a {
			n++
		}
	}
	return tr.base + n
}

// planHTTPOrReveal: the request pane fills row by row, its marks pop; with
// send, the request crosses to the response pane and the status chip says
// it is on its way; the response streams in, its marks pop. A snap is the
// one-pane case.
func (s *story) planHTTPOrReveal(st *storyStep, sp float64) []phase {
	panels := len(st.Geo.Panels)
	if panels == 0 {
		return nil
	}
	send := st.Animate == AnimSend && panels == 2
	if !send && st.Animate == AnimSend {
		st.Animate = AnimReveal
	}
	var phases []phase
	marks := uint8(0)
	for p := 0; p < panels; p++ {
		rows := st.rowsOf(p)
		base := len(st.order)
		st.order = append(st.order, rows...)
		var tr timedRows
		tr.base = base
		t := 0.0
		if p == 1 {
			// Streaming: the status line, a beat, the headers, a beat at
			// the blank line, then the body.
			for i, ri := range rows {
				tr.at = append(tr.at, t)
				switch {
				case i == 0:
					t += 220
				case st.Geo.Rows[ri].Cells() == 0:
					t += 150
				default:
					t += 38
				}
			}
			if t > 1700 {
				k := 1700 / t
				for i := range tr.at {
					tr.at[i] *= k
				}
				t = 1700
			}
		} else {
			per := math.Max(18, math.Min(55, 850/math.Max(1, float64(len(rows)))))
			if st.Morph && st.idx > 0 {
				per = 0 // the morph brought the rows in: the step opens with them
			}
			for range rows {
				tr.at = append(tr.at, t)
				t += per
			}
		}
		for i := range tr.at {
			tr.at[i] *= sp
		}
		anim := (t + 220) * sp
		before := marks
		chip := int8(0)
		if p == st.responsePanel() && (send || st.StatusChip) {
			chip = 2
		}
		bandK := int16(0)
		if st.split && p == 1 {
			bandK = int16(s.bandSteps())
		}
		name := "reveal"
		if panels == 2 {
			name = strings.ToLower(st.Geo.Panels[p].Name)
		}
		in := bandK > 0
		phases = append(phases, phase{name: name, anim: anim, motion: func(t float64) contentState {
			c := contentState{done: tr.done(t), marks: before, arrowK: -1, chip: chip, bandK: bandK}
			if in {
				c.bandK = s.bandIn(t / sp)
			}
			return c
		}})
		if st.hasMarks(p) {
			// The marks pop once their pane is in, with a ripple that
			// takes the eye there.
			marks |= 1 << p
			done, m, pp := len(st.order), marks, p
			phases = append(phases, phase{name: "marks", anim: rippleMS * sp, follow: true, motion: func(t float64) contentState {
				c := contentState{done: done, marks: m, arrowK: -1, chip: chip, bandK: bandK}
				if k := t / (rippleMS * sp); k < 1 {
					c.ripple, c.rippleK = int8(pp+1), int16(k*float64(s.rippleSteps()))
				}
				return c
			}})
		}
		if send && p == 0 {
			done := len(st.order)
			m := marks
			split := st.split
			fly := (arrowMS + pulseMS + 260) * sp
			press := pressMS * sp
			elapsed := st.ElapsedMS
			phases = append(phases, phase{name: "send", anim: press + fly, follow: true, live: true, motion: func(t float64) contentState {
				// The Send button is pressed, then the request flies.
				if t < press {
					return contentState{done: done, marks: m, arrowK: -1, press: 2 + int16(t/press*float64(s.pressSteps())), ms: -1}
				}
				t -= press
				c := contentState{done: done, marks: m, arrowK: -1, chip: 1, spin: int8(int(t/(spinMS*sp)) % 8), ms: -1}
				if elapsed >= 0 {
					// The chip counts the round trip up as it happens.
					c.ms = int32(math.Round(float64(elapsed) * easeInOut(math.Min(1, t/fly))))
				}
				if t < (arrowMS+pulseMS)*sp {
					c.arrowK = int16(math.Min(float64(s.arrowSteps()*5/4), t/(arrowMS*sp)*float64(s.arrowSteps())))
				}
				if split {
					// The band follows the request across, short of the
					// half way that makes the next stage the active one:
					// it gets there with the response (bandIn).
					c.bandK = int16(math.Min(float64(s.bandSteps()/2-1), t/fly*float64(s.bandSteps())/2))
				}
				return c
			}})
		}
	}
	if send {
		// The Send button stays in the request's header.
		for i := range phases {
			m := phases[i].motion
			phases[i].motion = func(t float64) contentState {
				c := m(t)
				if c.press == 0 {
					c.press = 1
				}
				return c
			}
		}
	}
	return phases
}

// bandIn is the band moving onto a split step's second stage, t ms (at
// speed 1) into the phase that opens it: past half way from its first
// frame, so the stepper, the narration chip and the status chip change
// stage in the same frame, then all the way in over bandInMS.
func (s *story) bandIn(t float64) int16 {
	bs := s.bandSteps()
	from := bs/2 + 1
	return int16(from + int(math.Round(math.Min(1, t/bandInMS)*float64(bs-from))))
}

// bandInMS is how long the band takes to finish its move to a split
// step's second stage once the stage has begun.
const bandInMS = 240.0

// planType types each command of a transcript a cell at a time behind a
// block cursor, waits a moment, then prints the output in quick chunks.
func (s *story) planType(st *storyStep, sp float64) []phase {
	rows := st.rowsOf(0)
	st.order = append(st.order, rows...)
	type key struct {
		t float64
		c contentState
	}
	var keys []key
	var cuts []float64 // when each command starts to be typed
	t := 0.0
	add := func(done, partial int, cursor bool) {
		keys = append(keys, key{t, contentState{done: done, partial: partial, cursor: cursor, arrowK: -1}})
	}
	add(0, 0, false)
	for i := 0; i < len(rows); {
		r := st.Geo.Rows[rows[i]]
		if !st.TypeLines[r.Line] || r.Continuation {
			// Output: printed in chunks, a few rows per tick.
			j := i
			for j < len(rows) {
				rj := st.Geo.Rows[rows[j]]
				if st.TypeLines[rj.Line] && !rj.Continuation {
					break
				}
				j++
			}
			chunk := max(1, (j-i)/12)
			for k := i; k < j; k += chunk {
				add(min(k+chunk, j), 0, false)
				t += 32 * sp
			}
			t += 260 * sp
			i = j
			continue
		}
		// A command: its rows (a long one wraps), typed as one stream.
		j := i + 1
		for j < len(rows) && st.Geo.Rows[rows[j]].Continuation && st.Geo.Rows[rows[j]].Line == r.Line {
			j++
		}
		total := 0
		for k := i; k < j; k++ {
			total += st.Geo.Rows[rows[k]].Cells()
		}
		prompt := min(len(promptCells), r.Cells())
		cps := math.Max(30, float64(total-prompt)/1.5)
		per := 1000 / cps * sp
		cuts = append(cuts, t)
		// The prompt waits a blink, as an idle terminal does, then the
		// keys come in and the cursor stays solid behind them.
		add(i, prompt, true)
		t += caretBlinkMS / 2 * sp
		add(i, prompt, false)
		t += caretBlinkMS / 2 * sp
		add(i, prompt, true)
		t += 120 * sp
		for k := i; k < j; k++ {
			cells := st.Geo.Rows[rows[k]].Cells()
			from := 1
			if k == i {
				from = prompt + 1
			}
			for c := from; c <= cells; c++ {
				add(k, c, true)
				t += per
			}
			if k < j-1 {
				add(k+1, 0, true)
			}
		}
		// The command is in: the cursor sits after it, then Enter.
		add(j-1, st.Geo.Rows[rows[j-1]].Cells(), true)
		t += 380 * sp
		add(j, 0, false)
		t += 90 * sp
		i = j
	}
	at := func(t float64) contentState {
		c := keys[0].c
		for _, k := range keys {
			if k.t > t {
				break
			}
			c = k.c
		}
		return c
	}
	// One moment per command, "cmd:N", so a beat can wait for the command
	// it speaks of; output before the first command goes with it. In order,
	// beats only start with the first: the rest are for beats tied to them.
	if len(cuts) == 0 {
		cuts = []float64{0}
	}
	cuts[0] = 0
	var phases []phase
	for k, from := range cuts {
		to := t
		if k+1 < len(cuts) {
			to = cuts[k+1]
		}
		name := "cmd:" + strconv.Itoa(k+1)
		if !anyCommand(st, rows) {
			name = "output"
		}
		phases = append(phases, phase{name: name, anim: to - from, follow: k > 0, motion: func(t float64) contentState {
			return at(from + t)
		}})
	}
	if st.hasMarks(0) {
		done := len(st.order)
		phases = append(phases, phase{name: "marks", anim: (rippleMS + 200) * sp, follow: true, motion: func(t float64) contentState {
			c := contentState{done: done, marks: 1, arrowK: -1}
			if k := t / (rippleMS * sp); k < 1 {
				c.ripple, c.rippleK = 1, int16(k*float64(s.rippleSteps()))
			}
			return c
		}})
	}
	return phases
}

// promptCells is the prompt a typed command starts with; it is on screen
// before the first keystroke, as a shell prints it.
const promptCells = "$ "

// ── Playing ──────────────────────────────────────────────────────────────────

// narrAt is the narration at t ms into a step.
func anyCommand(st *storyStep, rows []int) bool {
	for _, r := range rows {
		if st.TypeLines[st.Geo.Rows[r].Line] && !st.Geo.Rows[r].Continuation {
			return true
		}
	}
	return false
}

// narrAt is st.narrAt as played: in the rest that ends a stage the caret
// stops blinking, so the stage's settled frame, its key frame, has the
// beat typed and no caret.
func (s *story) narrAt(st *storyStep, t float64) narrState {
	n := st.narrAt(t, s.speed)
	if s.fps > 0 && n.beat >= 0 && n.chars >= st.chars(n.beat) {
		// The video caret pulses; the GIF's binary blink is not its on/off
		// switch. Only the settled rest below turns it off.
		n.caret = true
	}
	if n.caret && n.beat >= 0 && n.chars >= st.chars(n.beat) {
		if t >= st.calmEnd(n.beat)-s.settleMS(st, n.beat) {
			n.caret = false
		}
	}
	if !n.caret {
		n.caretA = 0
		return n
	}
	n.caretA = 230
	if s.fps == 0 || n.beat < 0 || n.chars < st.chars(n.beat) {
		return n
	}
	// In a video the typed caret breathes instead of snapping on and off.
	// Eight quantised levels keep frames comparable while making the pulse
	// continuous to the eye.
	total := st.chars(n.beat)
	typed := t - st.beatAt[n.beat]
	if n.beat < len(st.lead) {
		typed -= st.lead[n.beat]
	}
	since := typed - float64(total)*1000/(narrCPS*s.speed)
	phase := math.Mod(math.Max(0, since), 2*caretBlinkMS) / (2 * caretBlinkMS)
	pulse := 0.5 + 0.5*math.Cos(2*math.Pi*phase)
	level := int(math.Round(pulse * 7))
	n.caretA = uint8(math.Round(float64(level) * 230 / 7))
	return n
}

// caretOpacity is the caret's ink strength.
func (n narrState) caretOpacity() float64 { return float64(n.caretA) / 255 }

func (st *storyStep) narrAt(t, speed float64) narrState {
	ns := narrState{beat: -1}
	for b, at := range st.beatAt {
		if t >= at {
			ns.beat = b
		}
	}
	if ns.beat < 0 {
		return ns
	}
	total := 0
	for _, l := range st.narr[ns.beat] {
		total += utf8.RuneCountInString(l)
	}
	typed := t - st.beatAt[ns.beat]
	if ns.beat < len(st.lead) {
		// A trace stop's words wait for the pointer to land.
		if typed -= st.lead[ns.beat]; typed < 0 {
			return ns
		}
	}
	ns.chars = min(total, int(typed*narrCPS*speed/1000))
	ns.caret = ns.chars < total
	if !ns.caret {
		// Typed: the caret blinks while the beat is read.
		since := typed - float64(total)*1000/(narrCPS*speed)
		ns.caret = int(since/caretBlinkMS)%2 == 1
	}
	return ns
}

type frameKey struct {
	c    contentState
	n    narrState
	f    fxState
	prog int
}

type fxCacheKey struct {
	c            contentState
	fx           fxState
	badges       uint8
	calloutChars int
	calloutCaret uint8
}

type narrCacheKey struct {
	n     narrState
	bandK int16
	marks uint8
	full  bool
}

// play emits a step's frames into sink, leaving its last frame in buf.
func (s *story) play(sink storySink, buf *image.NRGBA, st *storyStep, clock float64) {
	area := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.ContentH))
	// shown is the area with the beat's effects; area stays as composed.
	shown := image.NewNRGBA(area.Rect)
	var mask, areaMask, shownMask *image.Alpha
	if s.cfg.observe != nil {
		mask = image.NewAlpha(buf.Rect)
		areaMask = image.NewAlpha(buf.Rect)
		shownMask = image.NewAlpha(buf.Rect)
	}
	bands := map[int16]*image.NRGBA{}
	var prev frameKey
	first := true
	var lastC contentState
	haveC := false
	var lastFX fxCacheKey
	haveFX := false
	var lastNarr narrCacheKey
	haveNarr := false
	var lastBandK, lastHot int16
	var lastProgQ int
	haveBand := false
	var flatBuf *image.NRGBA
	// keys holds each stage's key frame as it plays: the last frame of the
	// stage that is settled (its phase's motion done, no effect, the
	// narration typed and its caret off), else its last frame. It is a
	// frame of the video, pixel for pixel.
	stages := len(st.stages())
	keys := make([]*image.NRGBA, stages)
	keyAt := make([]float64, stages)
	settledKey := make([]bool, stages)
	for _, ph := range st.phases {
		sentKey := false
		for t := 0.0; t < ph.dur-1e-6; {
			dt := s.tick
			mt := math.Min(t, ph.anim)
			if ph.live {
				mt = t
			}
			c := ph.motion(mt)
			stepT := ph.start + t
			n := s.narrAt(st, stepT)
			fx := s.fxAt(st, n.beat, stepT)
			still := t >= ph.anim && !n.caret && !ph.live
			if still {
				// Hold, unless an effect moves before the next look.
				nt := stepT + s.progMS
				if s.fxAt(st, s.narrAt(st, nt).beat, nt) == fx {
					dt = s.progMS
				}
			}
			dt = math.Min(dt, ph.dur-t)
			// The progress bar measures the stage the band is on. A GIF keeps
			// its whole-pixel sample clock; a video moves continuously, drawn
			// anti-aliased and compared at quarter-pixel precision.
			stage := st.bandStage(c.bandK)
			from, to := st.stageSpan(stage)
			part := 0.0
			if to > from {
				part = math.Min(1, math.Floor((stepT-from)/s.progMS)*s.progMS/(to-from))
				if s.fps > 0 {
					part = math.Min(1, (stepT-from)/(to-from))
				}
			}
			progX := float64(s.lay.Width) * part
			progQ := int(math.Round(progX * 4))
			k := frameKey{c, n, fx, progQ}
			if !first && k == prev && !(ph.key && !sentKey) {
				sink.extend(dt)
				t += dt
				continue
			}
			if !haveC || c != lastC {
				if areaMask != nil {
					clear(areaMask.Pix)
				}
				s.composeContent(area, st, c, areaMask)
				lastC, haveC = c, true
			}
			badges := s.badgesUp(st, c)
			fk := fxCacheKey{c: c, fx: fx, badges: badges}
			if fx.beat >= 0 && st.fx(int(fx.beat)).Callout && fx.spotK > 0 {
				fk.calloutChars = n.chars
				fk.calloutCaret = n.caretA
			}
			if !haveFX || fk != lastFX {
				if mask != nil {
					copy(mask.Pix, areaMask.Pix)
				}
				s.applyFX(shown, area, st, fx, n, mask, badges)
				copy(buf.Pix[flowBandH*buf.Stride:], shown.Pix)
				if mask != nil {
					copy(shownMask.Pix, mask.Pix)
				}
				lastFX, haveFX = fk, true
			} else if mask != nil {
				copy(mask.Pix, shownMask.Pix)
			}
			// Band, content, narration into the frame buffer. The three strips
			// change on independent clocks: the progress track alone never
			// repaints the evidence or the card.
			if !haveBand || c.bandK != lastBandK || fx.hot != lastHot {
				band := bands[c.bandK]
				if band == nil {
					band = s.bandImage(s.stage[st.idx], c.bandK)
					bands[c.bandK] = band
				}
				copy(buf.Pix, band.Pix[:flowBandH*band.Stride]) // the foot stays
				s.drawRedactBadge(buf, st, 1)
				if fx.hot >= 0 {
					// The climax: the band turns red; the evidence is untouched.
					s.drawClimaxBand(buf, st, float64(fx.hot)/float64(s.rippleSteps()), progX)
				} else {
					fillSpan(buf, 0, progX, flowBandH-flowTrackH, flowBandH, s.f.pal.accent)
				}
			} else if progQ != lastProgQ {
				fillRect(buf, image.Rect(0, flowBandH-flowTrackH, s.lay.Width, flowBandH), s.f.pal.track)
				if fx.hot >= 0 {
					red, ks := s.danger(), climaxIn(float64(fx.hot)/float64(s.rippleSteps()))
					fillSpan(buf, 0, progX, flowBandH-flowTrackH, flowBandH, mix(s.f.pal.accent, red, ks))
				} else {
					fillSpan(buf, 0, progX, flowBandH-flowTrackH, flowBandH, s.f.pal.accent)
				}
			}
			lastBandK, lastHot, lastProgQ, haveBand = c.bandK, fx.hot, progQ, true
			shownB := st.shownBeat(n.beat, stage)
			typed := shownB < 0 || (n.chars >= st.chars(shownB) && !n.caret)
			calm := fx.spotK == 0 && fx.zoomK == 0 && fx.pulseK < 0 && fx.trFade <= 0
			full := shownB >= 0 && st.fx(shownB).Callout && typed && fx.spotK == 0
			nk := narrCacheKey{n: n, bandK: c.bandK, marks: badges, full: full}
			if s.lay.NarrH > 0 && (!haveNarr || nk != lastNarr) {
				// A callout's bubble gone, its text settles in the card.
				s.drawNarration(buf, st, n, c, full)
				lastNarr, haveNarr = nk, true
			}
			if s.cfg.Keyframes {
				settled := !ph.live && c == ph.motion(ph.anim) && calm && typed
				if settled || !settledKey[stage] {
					if keys[stage] == nil {
						keys[stage] = image.NewNRGBA(buf.Rect)
					}
					copy(keys[stage].Pix, buf.Pix)
					if s.baseView(st).z > 1 {
						// The key frame is the evidence at its own size,
						// not the framing the video shows it in.
						// Without the beat's effects: a bubble or a dimming
						// is placed for the framing, not for the whole area.
						if flatBuf == nil {
							flatBuf = image.NewNRGBA(shown.Rect)
						}
						s.flat = true
						s.applyFX(flatBuf, area, st, fxState{beat: -1, pulseK: -1, hot: -1, trBeat: -1}, n, nil, badges)
						s.flat = false
						copy(keys[stage].Pix[flowBandH*buf.Stride:], flatBuf.Pix)
					}
					keyAt[stage], settledKey[stage] = stepT, settled || settledKey[stage]
				}
			}
			if s.cfg.observe != nil {
				s.cfg.observe(buf, mask, frameInfo{step: st.idx, band: float64(s.stage[st.idx]) + float64(c.bandK)/float64(s.bandSteps()),
					chip: s.stage[st.idx] + stage, text: st.shownBeat(n.beat, stage), status: c.chip == 2})
			}
			if first || (ph.key && !sentKey) {
				sink.frame(buf, dt, true)
				sentKey = true
			} else {
				sink.frame(buf, dt, false)
			}
			first = false
			prev = k
			t += dt
		}
	}
	for k, img := range keys {
		if img == nil {
			continue
		}
		var beats []int
		for b := range st.Beats {
			if st.beatStage[b] == k {
				beats = append(beats, b)
			}
		}
		stage := s.stage[st.idx] + k
		s.keys = append(s.keys, Keyframe{Name: keyName(st.Lang, stage+1, st.stages()[k]), Step: st.idx, Stage: stage,
			Beats: beats, AtMS: int(math.Round(clock + keyAt[k])), Image: img})
	}
}

// chars is how many characters beat b's narration types.
func (st *storyStep) chars(b int) int {
	n := 0
	for _, l := range st.narr[b] {
		n += utf8.RuneCountInString(l)
	}
	return n
}

// firstFrame is a step's opening frame, the end point of the transition
// into it.
func (s *story) firstFrame(st *storyStep) *image.NRGBA {
	buf := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.Height))
	area := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.ContentH))
	ph := st.phases[0]
	if s.baseView(st).z > 1 {
		// The step opens in its framing, as it plays.
		s.composeContent(area, st, ph.motion(0), nil)
		shown := image.NewNRGBA(area.Rect)
		s.applyFX(shown, area, st, fxState{beat: -1, pulseK: -1, hot: -1, trBeat: -1}, narrState{beat: -1}, nil, s.badgesUp(st, ph.motion(0)))
		area = shown
	} else {
		s.composeStill(area, st, ph.motion(0), nil)
	}
	copy(buf.Pix, s.bandImage(s.stage[st.idx], 0).Pix)
	s.drawRedactBadge(buf, st, 1)
	copy(buf.Pix[flowBandH*buf.Stride:], area.Pix)
	if s.lay.NarrH > 0 {
		s.drawNarration(buf, st, s.narrAt(st, 0), ph.motion(0), false)
	}
	s.drawStamp(buf)
	return buf
}

// keyName is a stage key frame's file stem: "paso1-peticion" in Spanish,
// "step1-request" in English, the label folded to ASCII letters, digits
// and hyphens.
func keyName(lang string, n int, label string) string {
	word := "step"
	if lang == "es" {
		word = "paso"
	}
	var b strings.Builder
	dash := false
	for _, r := range norm.NFD.String(strings.ToLower(label)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		default:
			dash = true
		}
	}
	name := word + strconv.Itoa(n)
	if b.Len() > 0 {
		name += "-" + b.String()
	}
	return name
}

// bandImage is the band at stage i, k/s.bandSteps() of the way to the next,
// with the title drawn and the track empty.
func (s *story) bandImage(i int, k int16) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, flowBandH))
	s.f.drawBand(img, float64(i)+float64(k)/float64(s.bandSteps()))
	s.drawTitle(img)
	return img
}

func (s *story) drawTitle(img *image.NRGBA) { s.drawTitleA(img, 1) }

// drawTitleA draws the band's title at opacity a.
func (s *story) drawTitleA(img *image.NRGBA, a float64) {
	if s.title == "" || a <= 0 {
		return
	}
	f := s.titleF
	base := f.baseline(0, flowBandH-flowTrackH)
	f.draw(imgPainter{img}, s.title, -1, s.titleX, base, mix(s.f.pal.done, s.f.pal.bright, 0.5), a, true)
}

// transition walks from frame a (step ia's last) to frame b (step ib's
// first) and returns how long it took.
// ia and ib are the band's positions at either end; sa and sb the steps
// whose redaction badges fade (nil for a card).
func (s *story) transition(sink storySink, a, b *image.NRGBA, ia, ib int, sa, sb *storyStep, dir int) float64 {
	frames, ms := 0, 0
	switch s.cfg.Transition {
	case TransitionFade:
		// Every frame of a fade is a whole new GIF frame: a story, which
		// fades up to three times more than a plain flow, takes fewer.
		frames, ms = storyFadeFrames, storyFadeMS
		if s.carries(sa, sb, dir) {
			frames, ms = storyFadeFrames+3, carryMS
		}
	case TransitionSlide:
		frames, ms = flowSlideFrames, flowSlideMS
	default:
		return 0
	}
	if s.fps > 0 {
		// A video samples every frame: the transition gets one per sample.
		frames = max(frames, int(math.Round(float64(ms)/s.speed*s.fps/1000)))
	}
	delay := float64(ms) / float64(frames) / s.speed
	below := func(img *image.NRGBA) *image.NRGBA {
		return &image.NRGBA{Pix: img.Pix[flowBandH*img.Stride:], Stride: img.Stride,
			Rect: image.Rect(0, 0, s.lay.Width, s.lay.Height-flowBandH)}
	}
	var fade *fader
	var morph []morphRow
	if s.cfg.Transition == TransitionFade {
		fa, fb := a, b
		if s.morphs(sa, sb, dir) {
			// The rows travel over the two panes emptied of them.
			morph = morphRows(sa, sb)
			fa, fb = s.blankRows(a, sa), s.blankRows(b, sb)
			frames, ms = max(frames, int(math.Round(float64(frames)*morphMS/float64(ms)))), morphMS
			delay = float64(ms) / float64(frames) / s.speed
		}
		fade = newFader(below(fa), below(fb))
	}
	total := 0.0
	for k := 1; k < frames; k++ {
		e := easeInOut(float64(k) / float64(frames))
		var content *image.NRGBA
		if fade != nil {
			// Between two steps the panes stay put and only what changes
			// fades; a card gives way with the next scene rising in.
			u := float64(k) / float64(frames)
			e = easeOut(u)
			rise := 0
			if sa == nil || sb == nil {
				rise = int(math.Round(storyRisePx * (1 - easeOut(clamp01(2*u-1)))))
			}
			content = fade.at(u, rise)
		} else {
			content = slideContent(below(a), below(b), int(math.Round(e*float64(s.lay.Width))), dir)
		}
		var fr *image.NRGBA
		if dir < 0 {
			fr = s.f.resetFrame(ia, ib, e, content)
		} else {
			fr = s.f.frame(float64(ia)+(float64(ib)-float64(ia))*e, content)
		}
		// The intro card has no title in the band: its own is larger.
		switch {
		case sa == nil && ia < 0:
			s.drawTitleA(fr, e)
		case sb == nil && ib < 0:
			s.drawTitleA(fr, 1-e)
		default:
			s.drawTitle(fr)
		}
		s.drawStamp(fr)
		if s.carries(sa, sb, dir) {
			s.drawCarry(fr, sa, sb, float64(k)/float64(frames))
		}
		if morph != nil {
			s.drawMorph(fr, sa, sb, morph, float64(k)/float64(frames))
		}
		// One badge leaves before the other comes: two lines of text in
		// one place never read.
		if sa != nil {
			s.drawRedactBadge(fr, sa, 1-clamp01(2*e))
		}
		step := -1
		if sb != nil {
			s.drawRedactBadge(fr, sb, clamp01(2*e-1))
			step = sb.idx
		}
		if s.cfg.observe != nil {
			s.cfg.observe(fr, nil, frameInfo{step: step, transition: true, from: a, to: b})
		}
		sink.frame(fr, delay, false)
		total += delay
	}
	return total
}

// carries says whether the walk from sa to sb flies a box over.
func (s *story) carries(sa, sb *storyStep, dir int) bool {
	if sa != nil && sb != nil && (sa.fit.z > 1 || sb.fit.z > 1) {
		return false // a box flies between places at the area's own scale
	}
	if s.morphs(sa, sb, dir) {
		return false // the rows themselves travel
	}
	return s.cfg.Transition == TransitionFade && dir > 0 && sa != nil && sb != nil && sb.carry != nil && sb.idx == sa.idx+1
}

// morphMS is how long a morph between two versions of a code pane takes.
const morphMS = 1100

// storyRisePx is how far below its place a scene after a card starts.
// storyFadeMS is a fade between scenes: the old words out, then the new in.
const (
	storyRisePx = 24
	storyFadeMS = 440
)

// fader fades a into b without ever drawing text over text. A pixel the
// two share stays as it is; one they differ in goes from a to its row's
// surface — the colour most of b's row has — over the first half, then
// from there to b over the second. The old words leave, the new arrive:
// at no moment are both half there.
type fader struct {
	a, b *image.NRGBA
	bg   [][4]byte // per row of b
	same []bool    // identical in a and b all over the pixel's 5×5 window
}

func newFader(a, b *image.NRGBA) *fader {
	f := &fader{a: a, b: b, bg: make([][4]byte, b.Rect.Dy())}
	w, h := b.Rect.Dx(), b.Rect.Dy()
	row := w * 4
	count := map[[4]byte]int{}
	for y := range f.bg {
		clear(count)
		px := b.Pix[y*b.Stride : y*b.Stride+row]
		best, n := [4]byte{}, 0
		for i := 0; i < len(px); i += 4 {
			c := [4]byte(px[i : i+4])
			count[c]++
			if count[c] > n {
				best, n = c, count[c]
			}
		}
		f.bg[y] = best
	}
	// A pixel that merely happens to match is not structural chrome: only
	// one whose whole 5×5 neighbourhood matches stays out of the fade. The
	// horizontal pass marks the centres of five-pixel equal runs; the
	// vertical pass does the same over those marks.
	eq := make([]bool, w*h)
	hpass := make([]bool, w*h)
	f.same = make([]bool, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*a.Stride + x*4
			j := y*b.Stride + x*4
			eq[y*w+x] = [4]byte(a.Pix[i:i+4]) == [4]byte(b.Pix[j:j+4])
		}
		run := 0
		for x := 0; x < w; x++ {
			if eq[y*w+x] {
				run++
			} else {
				run = 0
			}
			if run >= 5 {
				hpass[y*w+x-2] = true
			}
		}
	}
	for x := 0; x < w; x++ {
		run := 0
		for y := 0; y < h; y++ {
			if hpass[y*w+x] {
				run++
			} else {
				run = 0
			}
			if run >= 5 {
				f.same[(y-2)*w+x] = true
			}
		}
	}
	// At the edges the window is clamped; the separable passes only cover
	// whole five-pixel windows, so finish the two-pixel rim directly.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x >= 2 && x+2 < w && y >= 2 && y+2 < h {
				continue
			}
			ok := true
			for yy := max(y-2, 0); yy <= min(y+2, h-1) && ok; yy++ {
				for xx := max(x-2, 0); xx <= min(x+2, w-1); xx++ {
					if !eq[yy*w+xx] {
						ok = false
						break
					}
				}
			}
			f.same[y*w+x] = ok
		}
	}
	return f
}

// at is the fade at u (0..1), b drawn rise px below its place with its
// first row repeated above it.
func (f *fader) at(u float64, rise int) *image.NRGBA {
	a, b := f.a, f.b
	out := image.NewNRGBA(a.Rect)
	row := a.Rect.Dx() * 4
	out1 := uint32(math.Round(easeIn(clamp01(u/0.5)) * 256))
	in := uint32(math.Round(easeOut(clamp01((u-0.5)/0.5)) * 256))
	for y := 0; y < a.Rect.Dy(); y++ {
		by := max(y-rise, 0)
		o := out.Pix[y*out.Stride : y*out.Stride+row]
		ar := a.Pix[y*a.Stride : y*a.Stride+row]
		br := b.Pix[by*b.Stride : by*b.Stride+row]
		bg := f.bg[by]
		for i := 0; i < row; i += 4 {
			if rise == 0 && f.same[y*a.Rect.Dx()+i/4] {
				copy(o[i:i+4], ar[i:i+4])
				continue
			}
			for c := 0; c < 4; c++ {
				if u < 0.5 {
					o[i+c] = uint8((uint32(ar[i+c])*(256-out1) + uint32(bg[c])*out1 + 128) >> 8)
				} else {
					o[i+c] = uint8((uint32(bg[c])*(256-in) + uint32(br[i+c])*in + 128) >> 8)
				}
			}
		}
	}
	return out
}

// ── Composing the evidence area ──────────────────────────────────────────────

// composeStill is the evidence area of a still frame: composed, with the
// badges of the marks that are up.
func (s *story) composeStill(area *image.NRGBA, st *storyStep, c contentState, mask *image.Alpha) {
	s.composeContent(area, st, c, mask)
	s.drawBadges(overlay{img: area, mask: mask, maskDY: flowBandH}, st, zoomView{z: 1}, s.badgesUp(st, c))
}

// badgesUp is the panels whose mark badges show in state c.
func (s *story) badgesUp(st *storyStep, c contentState) uint8 {
	if st.Animate == AnimNone {
		return 0xff
	}
	return c.marks
}

// composeContent draws the evidence area for state c: the Blank render,
// with every revealed row copied from NoMarks — or Final once its panel's
// marks have popped — then the overlays. Only copies: no text is drawn here.
// The mark badges are not in it: they go over the dimming (applyFX).
func (s *story) composeContent(area *image.NRGBA, st *storyStep, c contentState, mask *image.Alpha) {
	s.scaled.ok = false
	fillRect(area, area.Rect, s.ui.ChromeBg)
	ov := overlay{img: area, mask: mask, dx: st.ox, dy: st.oy, maskDY: flowBandH}
	if st.Animate == AnimNone {
		blit(area, st.Final, st.Final.Rect, st.off())
		s.drawCard(ov, st)
		s.drawTags(ov, st, c)
		s.drawLinks(ov, st, c)
		return
	}
	blit(area, st.Blank, st.Blank.Rect, st.off())
	src := func(panel int) *image.NRGBA {
		if c.marks&(1<<panel) != 0 {
			return st.Final
		}
		return st.NoMarks
	}
	for i := 0; i < c.done && i < len(st.order); i++ {
		r := st.Geo.Rows[st.order[i]]
		blit(area, src(r.Panel), r.Rect, st.off())
	}
	if c.partial > 0 && c.done < len(st.order) {
		r := st.Geo.Rows[st.order[c.done]]
		k := min(c.partial, r.Cells())
		x1 := r.TextX
		if k > 0 {
			x1 = r.Stops[k-1]
		}
		blit(area, src(r.Panel), image.Rect(r.Rect.Min.X, r.Rect.Min.Y, x1, r.Rect.Max.Y), st.off())
	}
	s.drawCard(ov, st)
	s.drawTags(ov, st, c)
	s.drawLinks(ov, st, c)
	if c.cursor {
		s.drawCursor(ov, st, c)
	}
	if c.ripple > 0 {
		s.drawRipple(ov, st, int(c.ripple-1), float64(c.rippleK)/float64(s.rippleSteps()))
	}
	if c.press > 0 {
		s.drawSendButton(ov, st, c.press)
	}
	if c.arrowK >= 0 {
		s.drawArrow(ov, st, float64(c.arrowK)/float64(s.arrowSteps()))
	}
	if c.chip > 0 {
		s.drawChip(ov, st, c)
	}
	s.drawWaiting(ov, st, c)
}

// drawWaiting says, muted in the middle of an empty response pane, why it
// is empty: not sent yet, or waiting for the answer. A pane with no rows
// to come stays as it is.
func (s *story) drawWaiting(o overlay, st *storyStep, c contentState) {
	rp := st.responsePanel()
	if rp < 0 || len(st.rowsOf(rp)) == 0 {
		return
	}
	for i := 0; i <= c.done && i < len(st.order); i++ {
		if st.Geo.Rows[st.order[i]].Panel == rp && (i < c.done || c.partial > 0) {
			return
		}
	}
	text := "Not sent yet"
	switch {
	case c.chip == 1 && st.Lang == "es":
		text = "Esperando respuesta…"
	case c.chip == 1:
		text = "Waiting for the response…"
	case c.chip > 1:
		return
	case st.Lang == "es":
		text = "Sin enviar"
	}
	body := st.Geo.Panels[rp].Body
	bg := st.Blank.NRGBAAt(body.Min.X+body.Dx()/2, body.Min.Y+body.Dy()/2)
	f := s.fonts.chip
	w := f.width(text, false)
	f.draw(o, text, -1, body.Min.X+(body.Dx()-w)/2, f.baseline(body.Min.Y+(body.Dy()-f.lineH)/2, f.lineH), mix(bg, st.Theme.UI.TabText, 0.5), 1, false)
}

// blit copies r of src into dst shifted by d.
func blit(dst, src *image.NRGBA, r image.Rectangle, d image.Point) {
	r = r.Intersect(src.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if y+d.Y >= dst.Rect.Max.Y {
			break
		}
		copy(dst.Pix[dst.PixOffset(r.Min.X+d.X, y+d.Y):dst.PixOffset(r.Max.X+d.X, y+d.Y)],
			src.Pix[src.PixOffset(r.Min.X, y):src.PixOffset(r.Max.X, y)])
	}
}

// The inset card a windowless render sits in (StoryStep.Card).
const (
	cardMargin       = 24 // px of surface around the card
	cardRadius       = 12
	cardShadowY      = 6  // the shadow falls this far below the card
	cardShadowSpread = 18 // and fades out over this many px
)

// drawCard rounds the corners of a Card step's render and casts its soft
// shadow on the surface around it. Only surface and shadow are painted:
// no pixel of the render is drawn, the corners are covered.
//
// A code or terminal window is a card already, corners and margin
// included: it only gets the shadow, unless the render cast its own.
func (s *story) drawCard(o overlay, st *storyStep) {
	r, radius := st.Final.Rect, float64(cardRadius)
	if !st.Card {
		if st.Geo == nil || st.Geo.Window.Empty() || st.Geo.Shadow {
			return
		}
		r, radius = st.Geo.Window, chromeRadius
	}
	alpha := 0.42
	if luminance(s.ui.ChromeBg) > 0.4 {
		alpha = 0.16
	}
	x0, y0, x1, y1 := float64(r.Min.X), float64(r.Min.Y), float64(r.Max.X), float64(r.Max.Y)
	shadow := func(x, y float64) float64 {
		d := roundRectDist(x, y, x0, y0+cardShadowY, x1, y1+cardShadowY, radius)
		if d >= cardShadowSpread {
			return 0
		}
		k := 1 - math.Max(0, d)/cardShadowSpread
		return alpha * k * k
	}
	black := color.NRGBA{0, 0, 0, 0xff}
	out := r.Inset(-cardShadowSpread)
	out.Max.Y += cardShadowY
	for y := out.Min.Y; y < out.Max.Y; y++ {
		inner := y >= r.Min.Y+int(radius) && y < r.Max.Y-int(radius)
		for x := out.Min.X; x < out.Max.X; x++ {
			if inner && x == r.Min.X {
				x = r.Max.X // the card's sides are its own pixels
			}
			px, py := float64(x)+0.5, float64(y)+0.5
			cov := clamp01(0.5 - roundRectDist(px, py, x0, y0, x1, y1, radius))
			if cov >= 1 {
				continue
			}
			a := shadow(px, py)
			if cov == 0 && a == 0 {
				continue // the surface, as it is
			}
			o.blend(x, y, mix(s.ui.ChromeBg, black, a), 1-cov)
		}
	}
}

// off is where step coordinates sit in the content area.
func (st *storyStep) off() image.Point { return image.Pt(st.ox, st.oy) }

// overlay draws chrome over the evidence area and, in tests, records every
// pixel it touched.
type overlay struct {
	img    *image.NRGBA
	mask   *image.Alpha
	dx, dy int // step coordinates → area
	maskDY int // area → frame
}

func (o overlay) blend(x, y int, c color.NRGBA, a float64) {
	x, y = x+o.dx, y+o.dy
	if a <= 0 || !(image.Point{x, y}).In(o.img.Rect) {
		return
	}
	blendNRGBAPix(o.img, x, y, c, a)
	if o.mask != nil {
		o.mask.SetAlpha(x, y+o.maskDY, color.Alpha{0xff})
	}
}

// blendNRGBAPix is mix written straight into img's backing bytes.
func blendNRGBAPix(img *image.NRGBA, x, y int, c color.NRGBA, a float64) {
	a = clamp01(a)
	u := 1 - a
	i := img.PixOffset(x, y)
	img.Pix[i] = uint8(math.Round(float64(img.Pix[i])*u + float64(c.R)*a))
	img.Pix[i+1] = uint8(math.Round(float64(img.Pix[i+1])*u + float64(c.G)*a))
	img.Pix[i+2] = uint8(math.Round(float64(img.Pix[i+2])*u + float64(c.B)*a))
	img.Pix[i+3] = uint8(math.Round(float64(img.Pix[i+3])*u + float64(c.A)*a))
}

func (o overlay) fill(r image.Rectangle, c color.NRGBA, a float64) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			o.blend(x, y, c, a)
		}
	}
}

// drawCursor puts a block cursor in the cell after the last typed one.
func (s *story) drawCursor(o overlay, st *storyStep, c contentState) {
	if c.done >= len(st.order) {
		return
	}
	r := st.Geo.Rows[st.order[c.done]]
	x := r.TextX
	if k := min(c.partial, r.Cells()); k > 0 {
		x = r.Stops[k-1]
	}
	inset := max(2, r.Rect.Dy()/8)
	fg := st.Theme.UI.TabText
	o.fill(image.Rect(x, r.Rect.Min.Y+inset, x+r.CellW, r.Rect.Max.Y-inset), fg, 0.85)
}

// drawRipple rings each mark of a panel as it pops: an outline that grows
// away from the box and fades, so the eye goes to it. The box itself is
// the Final pixels underneath.
func (s *story) drawRipple(o overlay, st *storyStep, panel int, k float64) {
	c := st.Theme.UI.HighlightBorder
	grow := 2 + 12*easeOut(k)
	alpha := 0.9 * math.Pow(1-k, 1.4)
	for _, m := range st.Geo.Marks {
		if m.Panel != panel {
			continue
		}
		ringRect(o, m.Rect, grow, 2.2, float64(markCornerR)+grow/2, c, alpha)
	}
}

func easeOut(t float64) float64 { return 1 - (1-t)*(1-t) }
func easeIn(t float64) float64  { return t * t }

// easeOutQuart is a ripple's growth: fast out, a long soft end.
func easeOutQuart(t float64) float64 { u := 1 - t; return 1 - u*u*u*u }

// easeOutCubic lands softer than easeOut: an entrance that arrives quickly
// and settles.
func easeOutCubic(t float64) float64 { u := 1 - t; return 1 - u*u*u }

// ringRect strokes a rounded rectangle grown by g around r, anti-aliased.
func ringRect(o overlay, r image.Rectangle, g, w, radius float64, c color.NRGBA, alpha float64) {
	x0, y0 := float64(r.Min.X)-g, float64(r.Min.Y)-g
	x1, y1 := float64(r.Max.X)+g, float64(r.Max.Y)+g
	for y := int(y0 - w - 1); y <= int(y1+w+1); y++ {
		for x := int(x0 - w - 1); x <= int(x1+w+1); x++ {
			d := roundRectDist(float64(x)+0.5, float64(y)+0.5, x0, y0, x1, y1, radius)
			if cov := clamp01(w/2 - math.Abs(d) + 0.5); cov > 0 {
				o.blend(x, y, c, cov*alpha)
			}
		}
	}
}

// roundRectDist is the signed distance from a point to a rounded rectangle's
// edge (negative inside).
func roundRectDist(px, py, x0, y0, x1, y1, r float64) float64 {
	cx, cy := (x0+x1)/2, (y0+y1)/2
	hx, hy := (x1-x0)/2-r, (y1-y0)/2-r
	qx, qy := math.Abs(px-cx)-hx, math.Abs(py-cy)-hy
	out := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	return out + math.Min(math.Max(qx, qy), 0) - r
}

// sendButton is where the Send button sits: in the request's title band,
// right after the title. The band holds nothing but the title.
func (s *story) sendButton(st *storyStep) (image.Rectangle, string) {
	req := st.Geo.Panels[0]
	label := "Send"
	if st.Lang == "es" {
		label = "Enviar"
	}
	f := s.fonts.chip
	h := f.ascent + f.descent + 12
	w := f.width(label, true) + 2*chipPadX + 14
	x := req.Rect.Min.X + burpTitleX + textWidth(s.m.face, req.Title) + 26
	y := (req.TitleBand.Min.Y+req.TitleBand.Max.Y)/2 - h/2
	return image.Rect(x, y, x+w, y+h), label
}

// drawSendButton draws the button idle (press 1) or pressed: it lightens,
// sinks a pixel and darkens, then springs back with a ring.
func (s *story) drawSendButton(o overlay, st *storyStep, press int16) {
	r, label := s.sendButton(st)
	acc := st.Theme.UI.TabAccent
	fill := mix(st.Theme.UI.TabBarBg, acc, 0.85)
	k := 0.0
	if press > 1 {
		k = float64(press-2) / float64(s.pressSteps())
	}
	dy := 0
	switch {
	case k > 0 && k < 0.35: // the pointer arrives
		fill = mix(fill, rgb(0xff, 0xff, 0xff), 0.18*k/0.35)
	case k >= 0.35 && k < 0.7: // down
		fill = mix(acc, rgb(0, 0, 0), 0.28)
		dy = 1
	}
	if k >= 0.6 { // released: a ring leaves the button
		p := (k - 0.6) / 0.4
		grow := 2 + 10*easeOut(p)
		ringRect(o, r, grow, 2, float64(r.Dy())/2+grow, acc, 0.8*(1-p))
	}
	rr := r.Add(image.Pt(0, dy))
	pill(o, rr, float64(rr.Dy())/2, fill, mix(acc, rgb(0, 0, 0), 0.3), 1, 0.9, 1)
	f := s.fonts.chip
	fg := rgb(0xff, 0xff, 0xff)
	x := f.draw(o, label, -1, rr.Min.X+chipPadX, f.baseline(rr.Min.Y, rr.Dy()), fg, 1, true)
	// A play triangle after the word.
	cx, cy := float64(x+10), float64(rr.Min.Y)+float64(rr.Dy())/2
	for yy := int(cy) - 6; yy <= int(cy)+6; yy++ {
		for xx := int(cx) - 4; xx <= int(cx)+6; xx++ {
			px, py := float64(xx)+0.5-cx, math.Abs(float64(yy)+0.5-cy)
			d := math.Max(-4-px, py-(5-px)*0.55)
			if cov := clamp01(0.5 - d); cov > 0 {
				o.blend(xx, yy, fg, cov)
			}
		}
	}
}

// sendCurve is the send arrow's path: from the Send button along the
// request's title band, over the splitter, then down into the response's
// body, below its header, where the response is about to stream in.
func (s *story) sendCurve(st *storyStep) [4][2]float64 {
	res := st.Geo.Panels[1]
	b, _ := s.sendButton(st)
	y := float64(b.Min.Y+b.Max.Y) / 2
	x0 := float64(b.Max.X + 10)
	sx := float64(res.Rect.Min.X)
	ey := float64(res.Body.Min.Y) + 22
	ex := sx + 46
	return [4][2]float64{{x0, y}, {sx - 70, y}, {sx - 14, ey}, {ex, ey}}
}

func bezier(c [4][2]float64, t float64) (x, y float64) {
	u := 1 - t
	a, b, cc, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return a*c[0][0] + b*c[1][0] + cc*c[2][0] + d*c[3][0], a*c[0][1] + b*c[1][1] + cc*c[2][1] + d*c[3][1]
}

// drawArrow draws the request on its way: a track that grows along the
// curve from the Send button, a glowing head, and a pulse where it lands
// in the response's body.
func (s *story) drawArrow(o overlay, st *storyStep, k float64) {
	if len(st.Geo.Panels) < 2 {
		return
	}
	acc := st.Theme.UI.TabAccent
	c := s.sendCurve(st)
	travel := easeInOut(math.Min(1, k))
	fade := 1.0
	if k > 1 { // landed: the track fades as the pulse grows
		fade = math.Max(0, 1-(k-1)*4)
	}
	// Track: dots of a 3px line along the curve, brighter toward the head.
	const n = 900
	hx, hy := bezier(c, travel)
	if fade > 0 {
		// Each pixel takes the strongest sample over it, so the samples'
		// overlap does not stack into a flat line.
		cx0, cx1, cy0, cy1 := c[0][0], c[0][0], c[0][1], c[0][1]
		for _, q := range c[1:] {
			cx0, cx1 = math.Min(cx0, q[0]), math.Max(cx1, q[0])
			cy0, cy1 = math.Min(cy0, q[1]), math.Max(cy1, q[1])
		}
		bx0, by0 := int(math.Floor(cx0))-6, int(math.Floor(cy0))-6
		bx1, by1 := int(math.Ceil(cx1))+6, int(math.Ceil(cy1))+6
		bw, bh := bx1-bx0, by1-by0
		cov := make([]float32, bw*bh)
		for i := 0; i <= n; i++ {
			t := float64(i) / n * travel
			if travel-t < 0.02 {
				break
			}
			x, y := bezier(c, t)
			a := (0.2 + 0.7*t/math.Max(travel, 1e-6)) * fade
			for yy := int(y) - 3; yy <= int(y)+3; yy++ {
				for xx := int(x) - 3; xx <= int(x)+3; xx++ {
					d := math.Hypot(float64(xx)+0.5-x, float64(yy)+0.5-y)
					if v := clamp01(2.4-d+0.5) * a; xx >= bx0 && xx < bx1 && yy >= by0 && yy < by1 {
						j := (yy-by0)*bw + xx - bx0
						if float32(v) > cov[j] {
							cov[j] = float32(v)
						}
					}
				}
			}
		}
		for yy := by0; yy < by1; yy++ {
			for xx := bx0; xx < bx1; xx++ {
				if v := cov[(yy-by0)*bw+xx-bx0]; v > 0 {
					o.blend(xx, yy, acc, float64(v))
				}
			}
		}
		diskOverlay(o, c[0][0], c[0][1], 4, acc, 0.35*fade)
		diskOverlay(o, hx, hy, 13, acc, 0.18*fade)
		// The head points along the curve.
		px, py := bezier(c, math.Max(0, travel-0.01))
		ang := math.Atan2(hy-py, hx-px)
		ca, sa := math.Cos(ang), math.Sin(ang)
		for yy := int(hy) - 14; yy <= int(hy)+14; yy++ {
			for xx := int(hx) - 14; xx <= int(hx)+14; xx++ {
				dx, dy := float64(xx)+0.5-hx, float64(yy)+0.5-hy
				// Into the head's frame: u along the curve, v across.
				u, v := dx*ca+dy*sa-3, math.Abs(-dx*sa+dy*ca)
				d := math.Max(-u-14, v-(-u)*0.62)
				if u > 0 {
					d = math.Max(d, u)
				}
				if cov := clamp01(0.5 - d); cov > 0 {
					o.blend(xx, yy, acc, cov*fade)
				}
			}
		}
	}
	if k > 1 {
		p := math.Min(1, (k-1)*4)
		r := 4 + 14*p
		ex, ey := c[3][0], c[3][1]
		for yy := int(ey) - 26; yy <= int(ey)+26; yy++ {
			for xx := int(ex) - 26; xx <= int(ex)+26; xx++ {
				d := math.Hypot(float64(xx)+0.5-ex, float64(yy)+0.5-ey)
				if cov := clamp01(1.5 - math.Abs(d-r)); cov > 0 {
					o.blend(xx, yy, acc, cov*(1-p)*0.95)
				}
			}
		}
	}
}

// chipText is what the status chip says.
func chipText(st *storyStep, sending bool, ms int32) string {
	if sending {
		t := "Sending…"
		if st.Lang == "es" {
			t = "Enviando…"
		}
		if ms >= 0 && st.ElapsedMS >= 0 {
			// Padded to the final count's digits: the chip keeps its width.
			w := len(strconv.Itoa(st.ElapsedMS))
			t += fmt.Sprintf(" %*d ms", w, ms)
		}
		return t
	}
	t := st.Status
	if t == "" {
		t = "Response"
		if st.Lang == "es" {
			t = "Respuesta"
		}
	}
	if st.ElapsedMS >= 0 {
		t += " · " + strconv.Itoa(st.ElapsedMS) + " ms"
	}
	return t
}

// statusColour is the chip's colour by status class, as HTTP tools tint it.
func statusColour(status string, ui UIColors) color.NRGBA {
	if status != "" {
		switch status[0] {
		case '2':
			return rgb(0x1a, 0x7f, 0x37)
		case '3':
			return rgb(0x09, 0x69, 0xda)
		case '4':
			return rgb(0xbc, 0x4c, 0x00)
		case '5':
			return rgb(0xcf, 0x22, 0x2e)
		}
	}
	return ui.TabAccent
}

// chipRect is where the status chip sits: in the response pane's title
// band, right after the title, where the send arrow lands. The band holds
// nothing but the title, so the chip covers no evidence.
func chipRect(m *metrics, st *storyStep, text string) image.Rectangle {
	p := st.Geo.Panels[st.responsePanel()]
	band := p.TitleBand
	h := m.ascent + m.descent + 14
	w := textWidth(m.face, text) + chipPad(m)*2 + chipDot(m)
	x := p.Rect.Min.X + burpTitleX + textWidth(m.face, p.Title) + 24
	x = max(p.Rect.Min.X, min(x, band.Max.X-14-w))
	y := band.Min.Y + (band.Dy()-h)/2
	return image.Rect(x, y, x+w, y+h)
}

// chipPad and chipDot size the chip's padding and its dot or spinner to the
// text, so the chip reads like the title beside it.
func chipPad(m *metrics) int { return (m.ascent + m.descent) / 2 }
func chipDot(m *metrics) int { return m.ascent + m.descent }

// drawChip is the request's state in the response pane's title band:
// sending, with a spinner, then the status that came back.
func (s *story) drawChip(o overlay, st *storyStep, c contentState) {
	if st.responsePanel() < 0 {
		return
	}
	ui := st.Theme.UI
	sending := c.chip == 1
	text := chipText(st, sending, c.ms)
	r := chipRect(s.m, st, text)
	col := statusColour(st.Status, ui)
	bg, border, fg := mix(ui.TabBarBg, col, 0.12), col, ui.TabText
	if sending {
		col = ui.TabAccent
		bg, border = mix(ui.TabBarBg, ui.TabText, 0.06), ui.TabBorder
	}
	fr := image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Max.Y)
	rad := float64(fr.Dy()) / 2
	for y := fr.Min.Y - 1; y <= fr.Max.Y; y++ {
		for x := fr.Min.X - 1; x <= fr.Max.X; x++ {
			d := roundRectDist(float64(x)+0.5, float64(y)+0.5, float64(fr.Min.X), float64(fr.Min.Y), float64(fr.Max.X), float64(fr.Max.Y), rad)
			if cov := clamp01(0.5 - d); cov > 0 {
				o.blend(x, y, bg, cov)
			}
			if cov := clamp01(0.75 - math.Abs(d+0.5)); cov > 0 {
				o.blend(x, y, border, cov)
			}
		}
	}
	pad, dot := chipPad(s.m), float64(chipDot(s.m))
	cx, cy := float64(fr.Min.X+pad)+dot*0.35, float64(fr.Min.Y)+float64(fr.Dy())/2
	if sending {
		for i := 0; i < 8; i++ {
			ang := float64(i) / 8 * 2 * math.Pi
			age := float64((int(c.spin)-i+8)%8) / 8
			px, py := cx+dot*0.26*math.Cos(ang), cy+dot*0.26*math.Sin(ang)
			diskOverlay(o, px, py, dot*0.085, col, 1-0.8*age)
		}
	} else {
		diskOverlay(o, cx, cy, dot*0.2, col, 1)
	}
	// Text through a scratch image, so its pixels land in the mask too.
	tw := textWidth(s.m.face, text)
	scratch := image.NewNRGBA(image.Rect(0, 0, tw+4, fr.Dy()))
	for y := 0; y < scratch.Rect.Dy(); y++ {
		for x := 0; x < scratch.Rect.Dx(); x++ {
			scratch.SetNRGBA(x, y, color.NRGBA{})
		}
	}
	drawString(scratch, s.m.face, text, 0, s.m.baselineIn(0, fr.Dy()), fg)
	tx := fr.Min.X + pad + int(dot*0.85)
	for y := 0; y < scratch.Rect.Dy(); y++ {
		for x := 0; x < scratch.Rect.Dx(); x++ {
			p := scratch.NRGBAAt(x, y)
			if p.A > 0 {
				o.blend(tx+x, fr.Min.Y+y, color.NRGBA{p.R, p.G, p.B, 0xff}, float64(p.A)/255)
			}
		}
	}
}

func diskOverlay(o overlay, cx, cy, r float64, c color.NRGBA, alpha float64) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if cov := clamp01(r - d + 0.5); cov > 0 {
				o.blend(x, y, c, cov*alpha)
			}
		}
	}
}

// ── Narration band ───────────────────────────────────────────────────────────

// drawNarration paints the narration card at the bottom of buf: the stage
// chip, then the beat typed up to n.chars behind a caret. A callout beat
// is drawn by its bubble; the card keeps only the chip.
//
// With full, the beat is drawn whole as the card wraps it (st.foot): a
// callout beat once its bubble has gone, so the settled stage, which its
// key frame is cut from, still says it.
func (s *story) drawNarration(buf *image.NRGBA, st *storyStep, n narrState, c contentState, full bool) {
	top := flowBandH + s.lay.ContentH
	ui := s.ui
	bg := s.narrBg()
	fillRect(buf, image.Rect(0, top, s.lay.Width, s.lay.Height-s.lay.FootH), bg)
	fillRect(buf, image.Rect(0, top, s.lay.Width, top+1), ui.TabBorder)
	// A stripe at the card's left edge: the narrator's voice.
	fillRect(buf, image.Rect(0, top+1, narrStripe, s.lay.Height-s.lay.FootH), ui.TabAccent)
	p := imgPainter{buf}
	f := s.fonts
	lineTop := top + narrPadY
	// The stage chip, centred on the first line.
	stage := s.stage[st.idx]
	labels := st.stages()
	k := st.bandStage(c.bandK)
	// Between a split step's stages, before the new stage's first beat,
	// the last beat stays, muted: the card never goes blank.
	alpha := 1.0
	if b := st.shownBeat(n.beat, k); b < 0 && n.beat >= 0 && st.beatStage[n.beat] < k {
		n = narrState{beat: n.beat, chars: math.MaxInt}
		alpha = mutedBeatA
	} else {
		n.beat = b
	}
	chip := stageChip(st.Lang, stage+k+1, labels[min(k, len(labels)-1)])
	if stop := st.stopOf(n.beat); stop != nil && alpha == 1 {
		chip = lineChip(chip, stop.line, st.linePane(st.fx(n.beat), labels[min(k, len(labels)-1)]))
	}
	ch := f.chip.ascent + f.chip.descent + 14
	cy := lineTop + (f.narr.lineH-ch)/2
	cr := image.Rect(chromeMargin, cy, chromeMargin+f.chip.width(chip, true)+2*chipPadX, cy+ch)
	pill(p, cr, float64(ch)/2, mix(bg, ui.TabAccent, 0.24), ui.TabAccent, 1, 0, 1.5)
	f.chip.draw(p, chip, -1, cr.Min.X+chipPadX, f.chip.baseline(cr.Min.Y, ch), mix(strongText(bg), ui.TabAccent, 0.12), 1, true)
	if n.beat < 0 {
		return
	}
	fx := st.fx(n.beat)
	fg := strongText(bg)
	x0 := s.lay.NarrX
	if k := st.cardCites(n.beat); k > 0 {
		d := float64(f.narr.ascent + f.narr.descent)
		for j, l := range st.cites(n.beat)[:k] {
			cx := float64(x0) + d/2 + float64(j)*(d+badgeGap)
			a := alpha
			if need := st.markPanels(n.beat); s.badgesUp(st, c)&need != need {
				// The mark is not on screen yet: its letter waits, faint.
				a *= pendingCiteA
			}
			s.drawMarkBadge(p, cx, float64(lineTop)+float64(f.narr.lineH)/2, d/2, l, st.Theme.UI.HighlightBorder, a)
		}
		x0 += f.badgesW(k)
	}
	lines := st.narr[n.beat]
	if full {
		lines = st.foot[n.beat]
	} else if fx.Callout {
		// The bubble says the beat; the card points at it, muted.
		f.narr.draw(p, noteLine(st.Lang, st.cites(n.beat)), -1, x0, f.narr.baseline(lineTop, f.narr.lineH), mix(bg, fg, 0.55), alpha, false)
		return
	}
	left := n.chars
	if full {
		left = math.MaxInt
	}
	y := lineTop
	caretX, caretY := x0, y
	for i, line := range lines {
		if left <= 0 && i > 0 {
			break
		}
		cnt := min(left, utf8.RuneCountInString(line))
		caretX = f.narr.draw(p, line, cnt, x0, f.narr.baseline(y, f.narr.lineH), fg, alpha, false)
		caretY = y
		left -= cnt
		y += f.narr.lineH
		if left <= 0 {
			break
		}
	}
	if n.caret && !full {
		base := f.narr.baseline(caretY, f.narr.lineH)
		r := image.Rect(caretX+3, base-f.narr.ascent+2, caretX+6, base+f.narr.descent)
		for yy := r.Min.Y; yy < r.Max.Y; yy++ {
			for xx := r.Min.X; xx < r.Max.X; xx++ {
				p.blend(xx, yy, ui.TabAccent, n.caretOpacity())
			}
		}
	}
}

// shortStepRise is where a step shorter than the area sits: the share of
// the spare height above it (0.5 is the middle; a little less reads
// centred, as the narration card weighs the foot down).
const shortStepRise = 0.42

// pendingCiteA is how faint a mark's letter is on the card while its mark
// is still to come.
const pendingCiteA = 0.3

// narrBg is the narration card's surface: between the evidence's surface
// and the band's, so the card, the band and the stamp read as three things.
func (s *story) narrBg() color.NRGBA { return mix(s.ui.ChromeBg, s.ui.TabBarBg, 0.55) }

// surfaces is the flat colours a story's frames are built on: the
// canvas, the band, the narration card and each step's panes. A GIF keeps
// them exact in every frame (see frameSink.pins).
func (s *story) surfaces() map[uint32]bool {
	out := map[uint32]bool{}
	add := func(cs ...color.NRGBA) {
		for _, c := range cs {
			out[rgbKey(c.R, c.G, c.B)] = true
		}
	}
	add(s.ui.Bg, s.ui.ChromeBg, s.ui.TabBarBg, s.ui.ActiveTab, s.narrBg())
	for _, st := range s.steps {
		u := st.Theme.UI
		add(u.Bg, u.ChromeBg, u.TabBarBg, u.ActiveTab, u.GapBg, u.HighlightBg)
	}
	return out
}

// narrStripe is the width of the accent stripe at the narration card's left.
const narrStripe = 4

// mutedBeatA is how strong a past stage's beat is drawn while the next
// stage has said nothing yet.
const mutedBeatA = 0.45

// drawBadge is a stage's number on a card: a filled disk with the digit
// knocked out in white, as the band's circles are.
func (s *story) drawBadge(p painter, cx, cy, r float64, n int, col color.NRGBA, alpha float64) {
	disk(p, cx, cy, r+1.5, s.ui.TabBarBg, 0.9*alpha)
	disk(p, cx, cy, r, col, alpha)
	f := s.fonts.badge
	if r > 16 {
		f = s.fonts.chip
	}
	t := strconv.Itoa(n)
	w := f.width(t, true)
	f.draw(p, t, -1, int(math.Round(cx))-w/2, f.baseline(int(math.Round(cy-r)), int(math.Round(2*r))), rgb(0xff, 0xff, 0xff), alpha, true)
}

// drawMarkBadge is a mark's letter: a rounded square in the mark's colour,
// half wide each way of (cx, cy), the letter knocked out in white. Square,
// so it never reads as one of the band's numbered stage circles.
func (s *story) drawMarkBadge(p painter, cx, cy, half float64, label string, col color.NRGBA, alpha float64) {
	square := func(h, r float64, c color.NRGBA, a float64) {
		x0, y0, x1, y1 := cx-h, cy-h, cx+h, cy+h
		for y := int(math.Floor(y0)) - 1; y <= int(math.Ceil(y1)); y++ {
			for x := int(math.Floor(x0)) - 1; x <= int(math.Ceil(x1)); x++ {
				d := roundRectDist(float64(x)+0.5, float64(y)+0.5, x0, y0, x1, y1, r)
				if cov := clamp01(0.5 - d); cov > 0 {
					p.blend(x, y, c, cov*a)
				}
			}
		}
	}
	square(half+1.5, markBadgeR+1.5, s.ui.TabBarBg, 0.9*alpha)
	square(half, markBadgeR, col, alpha)
	f := s.fonts.badge
	if half > 16 {
		f = s.fonts.chip
	}
	w := f.width(label, true)
	f.draw(p, label, -1, int(math.Round(cx))-w/2, f.baseline(int(math.Round(cy-half)), int(math.Round(2*half))), rgb(0xff, 0xff, 0xff), alpha, true)
}

// markBadgeR is a mark badge's corner radius.
const markBadgeR = 4.0

// StampH is the height of the stamp's strip at a story's foot.
func StampH() int {
	f, err := storyFontsFor()
	if err != nil {
		return 0
	}
	return f.stamp.lineH + 2*stampPadY
}

// drawStamp paints the stamp's strip along the foot of img: the muted line,
// right-aligned, on the narration card's colour.
func (s *story) drawStamp(img *image.NRGBA) {
	if s.lay.FootH == 0 {
		return
	}
	y1 := img.Rect.Max.Y
	y0 := y1 - s.lay.FootH
	bg := s.ui.TabBarBg
	fillRect(img, image.Rect(0, y0, s.lay.Width, y1), bg)
	fillRect(img, image.Rect(0, y0, s.lay.Width, y0+1), s.ui.TabBorder)
	f := s.fonts.stamp
	x := s.lay.Width - chromeMargin - f.width(s.cfg.Stamp, false)
	f.draw(imgPainter{img}, s.cfg.Stamp, -1, x, f.baseline(y0, s.lay.FootH), s.stampInk(), 1, false)
}

// stampInk is the stamp's muted colour.
func (s *story) stampInk() color.NRGBA {
	bg := s.ui.TabBarBg
	return mix(strongText(bg), bg, 0.35)
}

// bandMetricsFor is the metrics a story's band draws with: the story's
// sans at bandSizePt, legible on a canvas shown at half its width. The
// band is the narrator's chrome, not evidence: it is not set in the code
// face.
var bandMetricsFor = sync.OnceValues(func() (*metrics, error) {
	m, err := metricsFor()
	if err != nil {
		return nil, err
	}
	f, err := uiFontFor(bandSizePt)
	if err != nil {
		return nil, fmt.Errorf("load the band font: %w", err)
	}
	bm := *m
	bm.uiFace, bm.uiAscent, bm.uiDescent = sansFace{f: f}, f.ascent, f.descent
	return &bm, nil
})

// bandTitleFont is the band's title: the sans, medium, a size up.
var bandTitleFont = sync.OnceValues(func() (*uiFont, error) { return uiFontFor(bandTitlePt) })
