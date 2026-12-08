package render

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
)

// A story can open on a title card — the title, a one-line summary, the
// stages it walks — and close on a recap: each stage with what it showed,
// and a verdict. Cards hold only the spec's own words, already checked to
// carry no secret; no evidence is drawn on them.

// StoryCard is an intro or an outro.
type StoryCard struct {
	Title   string      // intro: the flow's title
	Summary string      // intro: one line under the title
	Stages  []CardStage // every stage, in order
	Verdict string      // outro: a chip under the recap
	// Footnote is a muted line at the outro's foot: how the file was made.
	Footnote string
	Lang     string
}

// CardStage is a stage as a card lists it.
type CardStage struct{ Label, Impact string }

// CardError is card text that does not fit.
type CardError struct {
	Outro bool
	Field string // "summary", "impact", "verdict", "title"
	Stage int    // for an impact
	Max   int    // pixels
}

func (e *CardError) Error() string {
	return fmt.Sprintf("the %s is wider than the card's %d px", e.Field, e.Max)
}

const (
	// The title takes the largest of these that fits the card on one line.
	cardTitleBigPt  = 40.0
	cardTitleMidPt  = 33.0
	cardTitlePt     = 26.0
	cardSummaryPt   = 19.0
	cardRowPt       = 17.0
	cardKickerPt    = 12.5 // set in capitals, tracked
	cardVerdictPt   = 20.0
	cardKickerTrack = 2 // px between the kicker's capitals
	cardMaxW        = 1480
	cardRisePx      = 14    // how far below its place an element starts
	cardStagger     = 120.0 // between the elements' entrances
	cardFadeMS      = 300.0
	// The intro's stage chips come in this far apart, after its text.
	cardChipStagger = 150.0
	// The intro is read like a title slide: a base and a time per word,
	// within bounds, and never less than its entrance and a short look.
	// The outro holds cardOutroHoldMS once its last element, the verdict,
	// has landed: the recap was read as its rows came in.
	cardIntroBaseMS = 700.0
	cardIntroWordMS = 110.0
	cardIntroMinMS  = 1500.0
	cardIntroMaxMS  = 2500.0
	cardIntroLookMS = 800.0
	cardOutroHoldMS = 3000.0
	// The verdict pulses once, this long after it is in.
	cardPulseAtMS = 600.0
)

type cardFonts struct {
	titles                        []*uiFont // largest first
	summary, row, kicker, verdict *uiFont
}

func loadCardFonts() (*cardFonts, error) {
	var f cardFonts
	var big, mid, small *uiFont
	for _, x := range []struct {
		dst **uiFont
		pt  float64
	}{{&big, cardTitleBigPt}, {&mid, cardTitleMidPt}, {&small, cardTitlePt}, {&f.summary, cardSummaryPt},
		{&f.row, cardRowPt}, {&f.kicker, cardKickerPt}, {&f.verdict, cardVerdictPt}} {
		u, err := uiFontFor(x.pt)
		if err != nil {
			return nil, err
		}
		*x.dst = u
	}
	f.titles = []*uiFont{big, mid, small}
	return &f, nil
}

// titleFont is the largest title size c's title fits the card in.
func (s *story) titleFont(c *StoryCard) *uiFont {
	for _, f := range s.cards.titles {
		if f.width(c.Title, true) <= s.cardW() {
			return f
		}
	}
	return s.cards.titles[len(s.cards.titles)-1]
}

// drawTracked draws s rune by rune, track px apart: a kicker in capitals.
func drawTracked(p painter, f *uiFont, s string, x, base int, c color.NRGBA, a float64, track int) {
	for _, r := range s {
		x = f.draw(p, string(r), -1, x, base, c, a, true) + track
	}
}

// cardSurface is the cards' canvas: the chrome's colour with one soft
// light of the accent to the right of centre, so the card reads as a
// title slide and not as an empty frame. Made once.
func (s *story) cardSurface() *image.NRGBA {
	if s.cardBG != nil {
		return s.cardBG
	}
	img := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.Height))
	fillRect(img, img.Rect, s.ui.ChromeBg)
	top, bottom := flowBandH, s.lay.Height-s.lay.FootH
	cx, cy := 0.72*float64(s.lay.Width), float64(top)+0.55*float64(bottom-top)
	rx, ry := 0.45*float64(s.lay.Width), 0.85*float64(bottom-top)
	acc := s.ui.TabAccent
	strength := cardGlowA
	if luminance(s.ui.ChromeBg) > 0.4 {
		strength /= 2
	}
	for y := top; y < bottom; y++ {
		dy := (float64(y) - cy) / ry
		for x := 0; x < s.lay.Width; x++ {
			dx := (float64(x) - cx) / rx
			if d := dx*dx + dy*dy; d < 1 {
				// Dithered: a gradient this soft bands in 8-bit steps.
				i := img.PixOffset(x, y)
				k := strength * (1 - d) * (1 - d)
				n := dither(x, y)
				for c, v := range [3]uint8{acc.R, acc.G, acc.B} {
					b := float64(img.Pix[i+c])
					img.Pix[i+c] = uint8(math.Max(0, math.Min(255, math.Floor(b+(float64(v)-b)*k+n))))
				}
			}
		}
	}
	s.cardBG = img
	return img
}

// cardGlowA is how strong the cards' light is at its centre.
const cardGlowA = 0.07

// cardW is the column the card's text takes.
func (s *story) cardW() int { return min(cardMaxW, s.lay.Width-2*96) }

// checkCard refuses card text that would not fit on one line.
func (s *story) checkCard(c *StoryCard, outro bool) error {
	f := s.cards
	w := s.cardW()
	if !outro {
		if f.titles[len(f.titles)-1].width(c.Title, true) > w {
			return &CardError{Outro: outro, Field: "title", Max: w}
		}
		if len(s.summaryLines(c)) > 2 {
			return &CardError{Outro: outro, Field: "summary", Max: w}
		}
		return nil
	}
	lw := s.cardLabelW(c)
	for i, st := range c.Stages {
		if f.row.width(st.Impact, false) > w-lw {
			return &CardError{Outro: outro, Field: "impact", Stage: i, Max: w - lw}
		}
	}
	if f.verdict.width(c.Verdict, true)+verdictPadL+verdictPadR > w {
		return &CardError{Outro: outro, Field: "verdict", Max: w - verdictPadL - verdictPadR}
	}
	return nil
}

// summaryLines is the intro's summary wrapped to the card: two at most.
func (s *story) summaryLines(c *StoryCard) []string {
	if c.Summary == "" {
		return nil
	}
	f := s.cards.summary
	return wrapBy(c.Summary, s.cardW(), func(t string) int { return f.width(t, false) }, f.runeW(' ', false))
}

// cardLabelW is the outro's label column: badge, the widest label, a gap.
func (s *story) cardLabelW(c *StoryCard) int {
	lw := 0
	for _, st := range c.Stages {
		lw = max(lw, s.cards.row.width(st.Label, true))
	}
	return 44 + lw + 36
}

// cardMS is how long a card stays: the intro briefly, the outro a short
// hold once its verdict has landed.
func (s *story) cardMS(c *StoryCard, outro bool) float64 {
	if !outro {
		words := len(strings.Fields(c.Title)) + len(strings.Fields(c.Summary))
		ms := math.Max(cardIntroMinMS, math.Min(cardIntroMaxMS, cardIntroBaseMS+cardIntroWordMS*float64(words)))
		// The flight is part of the time read: the band it lands in says
		// the stages again.
		look := s.cardSettleMS(c, false) + cardIntroLookMS
		if s.flies(c) {
			look += introFlyMS
		}
		return math.Max(ms, look) / s.speed
	}
	return math.Max(s.cardLandedMS(c)+cardOutroHoldMS, s.cardSettleMS(c, true)) / s.speed
}

// introChipMS is when, in card time at speed 1, the intro's stage chip i
// starts to fade in: after the kicker, the title and the summary, each
// chip cardChipStagger after the one before.
func (s *story) introChipMS(c *StoryCard, i int) float64 {
	text := 2.0
	if c.Summary != "" {
		text++
	}
	return text*cardStagger + float64(i)*cardChipStagger
}

// cardLandedMS is when, in card time at speed 1, the outro's last element
// is all the way in: the verdict, else the last row.
func (s *story) cardLandedMS(c *StoryCard) float64 {
	if c.Verdict != "" {
		return s.verdictInMS(c) + cardFadeMS
	}
	return float64(len(c.Stages))*cardStagger + cardFadeMS
}

// cardSettleMS is when, in card time at speed 1, nothing on the card moves
// any more: the last entrance done, the verdict's pulse over.
func (s *story) cardSettleMS(c *StoryCard, outro bool) float64 {
	if !outro {
		last := s.introChipMS(c, max(0, len(c.Stages)-1))
		if len(c.Stages) == 0 {
			last = s.introChipMS(c, 0) - cardStagger
		}
		return last + cardFadeMS
	}
	// The footnote comes one stagger after the last element.
	end := float64(len(c.Stages)+1)*cardStagger + cardFadeMS
	if c.Verdict != "" {
		in := s.verdictInMS(c)
		end = math.Max(in+cardPulseAtMS+rippleMS, in+cardStagger+cardFadeMS)
	}
	return end
}

// verdictInMS is when, in card time at speed 1, the outro's verdict starts
// to fade in: after the last row is all the way in.
func (s *story) verdictInMS(c *StoryCard) float64 {
	return float64(len(c.Stages))*cardStagger + cardFadeMS + cardStagger
}

// cardFrame draws the card t ms after it starts.
func (s *story) cardFrame(c *StoryCard, outro bool, t float64) *image.NRGBA {
	pos := -1.0
	if outro {
		pos = float64(s.lastStage(len(s.steps)-1) + 1)
	}
	return s.cardFrameOver(c, outro, t, pos, nil, 1)
}

// cardFrameOver is the card t ms in, the band at pos, on the frame under
// faded dim of the way into the card's surface (nil: the surface alone).
func (s *story) cardFrameOver(c *StoryCard, outro bool, t, pos float64, under *image.NRGBA, dim float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.Height))
	flying := !outro && s.flies(c)
	fly := 0.0
	if flying {
		fly = clamp01((t*s.speed - (s.cardMS(c, false)*s.speed - introFlyMS)) / introFlyMS)
	}
	if flying {
		// While the card's own chips are the list of stages, the stepper is
		// only its bare shelf; they become the stepper as they land.
		fillRect(img, image.Rect(0, 0, s.lay.Width, flowBandH-flowTrackH), s.f.pal.bg)
		fillRect(img, image.Rect(0, flowBandH-flowTrackH, s.lay.Width, flowBandH), s.f.pal.track)
		if fly > 0.72 {
			band := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, flowBandH))
			s.f.drawBand(band, pos)
			bandA := easeOut(clamp01((fly - 0.72) / 0.28))
			for y := 0; y < flowBandH; y++ {
				lo, hi := y*img.Stride, y*img.Stride+s.lay.Width*4
				blend(img.Pix[lo:hi], img.Pix[lo:hi], band.Pix[y*band.Stride:y*band.Stride+s.lay.Width*4], bandA)
			}
		}
	} else {
		s.f.drawBand(img, pos)
	}
	if outro {
		// The intro's own title is the large one: the band leaves it out.
		s.drawTitle(img)
	}
	o := flowBandH * img.Stride
	copy(img.Pix[o:], s.cardSurface().Pix[o:])
	if under != nil && dim < 1 {
		o := flowBandH * img.Stride
		blend(img.Pix[o:], under.Pix[o:], img.Pix[o:], dim)
	}
	s.drawStamp(img)
	p := imgPainter{img}
	// Element i fades and rises in, cardStagger after the one before.
	el := 0
	fade := func(in float64) (float64, int) {
		e := easeOutCubic(clamp01((t*s.speed - in) / cardFadeMS))
		return e, int(math.Round((1 - e) * cardRisePx))
	}
	alpha := func() (float64, int) {
		el++
		return fade(float64(el-1) * cardStagger)
	}
	// The intro ends with its stage chips flying up into the band, the
	// rest of it fading: the walk it announced starts there.
	gone := 1.0
	if flying {
		gone = 1 - easeOut(clamp01(fly/introTextOut))
	}
	if gone < 1 {
		inner := fade
		fade = func(in float64) (float64, int) {
			a, dy := inner(in)
			return a * gone, dy
		}
	}
	f := s.cards
	ui := s.ui
	fg := strongText(ui.ChromeBg)
	muted := mix(fg, ui.ChromeBg, 0.38)
	acc := ui.TabAccent
	red := s.danger()
	w := s.cardW()
	x0 := (s.lay.Width - w) / 2
	top, bottom := flowBandH, s.lay.Height-s.lay.FootH
	kicker := map[bool]string{false: "Recorrido", true: "Resumen"}
	if c.Lang != "es" {
		kicker = map[bool]string{false: "Walkthrough", true: "Recap"}
	}
	// Measure, then centre the block in the canvas below the band.
	var h int
	gap := 26
	tf := s.titleFont(c)
	if !outro {
		h = f.kicker.lineH + 10 + tf.lineH
		h += len(s.summaryLines(c)) * f.summary.lineH
		if c.Summary != "" {
			h += 8
		}
		h += gap + 16 + f.row.lineH + 12
	} else {
		h = f.kicker.lineH + 14 + len(c.Stages)*(f.row.lineH+16)
		if c.Verdict != "" {
			h += gap + s.verdictH()
		}
	}
	y := top + max(24, (bottom-top-h)/2)
	a, dy := alpha()
	drawTracked(p, f.kicker, strings.ToUpper(kicker[outro]), x0, f.kicker.baseline(y+dy, f.kicker.lineH), acc, a, cardKickerTrack)
	y += f.kicker.lineH + 10
	if !outro {
		a, dy = alpha()
		tf.draw(p, c.Title, -1, x0, tf.baseline(y+dy, tf.lineH), fg, a, true)
		y += tf.lineH
		if lines := s.summaryLines(c); len(lines) > 0 {
			a, dy = alpha()
			y += 8
			for _, l := range lines {
				f.summary.draw(p, l, -1, x0, f.summary.baseline(y+dy, f.summary.lineH), muted, a, false)
				y += f.summary.lineH
			}
		}
		y += gap + 16
		// The stages in a row, wrapping when the row is full.
		x := x0
		rh := f.row.lineH + 12
		for i, st := range c.Stages {
			bw := f.row.width(st.Label, true) + 2*16 + 30
			if x > x0 && x+bw > x0+w {
				x, y = x0, y+rh+12
			}
			if fly > 0 {
				s.drawFlyingChip(p, c, i, image.Rect(x, y, x+bw, y+rh), fly, fg)
				x += bw
				if i < len(c.Stages)-1 {
					x += 36
				}
				continue
			}
			a, dy = fade(s.introChipMS(c, i))
			r := image.Rect(x, y+dy, x+bw, y+dy+rh)
			pill(p, r, float64(rh)/2, mix(ui.ChromeBg, acc, 0.14), mix(ui.ChromeBg, acc, 0.6), a, a, 1.2)
			s.drawBadge(p, float64(x+16+9), float64(r.Min.Y)+float64(rh)/2, 10, i+1, acc, a)
			f.row.draw(p, st.Label, -1, x+16+26, f.row.baseline(r.Min.Y, rh), fg, a, true)
			x += bw
			if i < len(c.Stages)-1 {
				// An arrow to the next stage.
				ax, ay := float64(x+10), float64(r.Min.Y)+float64(rh)/2
				for xx := int(ax); xx < int(ax)+16; xx++ {
					p.blend(xx, int(ay), muted, a)
				}
				for d := 0; d < 5; d++ {
					p.blend(int(ax)+15-d, int(ay)-d, muted, a)
					p.blend(int(ax)+15-d, int(ay)+d, muted, a)
				}
				x += 36
			}
		}
		return img
	}
	lw := s.cardLabelW(c)
	for i, st := range c.Stages {
		a, dy = alpha()
		rh := f.row.lineH
		cy := float64(y+dy) + float64(rh)/2
		s.drawBadge(p, float64(x0+12), cy, 12, i+1, acc, a)
		f.row.draw(p, st.Label, -1, x0+44, f.row.baseline(y+dy, rh), fg, a, true)
		if st.Impact != "" {
			f.row.draw(p, st.Impact, -1, x0+lw, f.row.baseline(y+dy, rh), muted, a, false)
		}
		y += rh + 16
		if i < len(c.Stages)-1 {
			// A hairline between rows.
			for xx := x0; xx < x0+w; xx++ {
				p.blend(xx, y-8, ui.TabBorder, 0.4*a)
			}
		}
	}
	if c.Verdict != "" {
		// The verdict comes last, once every row is in: the recap first,
		// then what it adds up to.
		in := s.verdictInMS(c)
		el++
		a, dy = fade(in)
		y += gap
		spr := s.verdictSprite(c.Verdict)
		at := image.Pt(x0-spriteMargin, y+dy-spriteMargin)
		drawSprite(p, spr, at, a)
		r := spriteRect(spr, at)
		// One pulse once it is in, to say: this is the finding.
		if k := (t*s.speed - in - cardPulseAtMS) / rippleMS; k >= 0 && k < 1 {
			grow := 2 + 10*easeOutQuart(k)
			ringRect(overlay{img: img}, r, grow, 2.2, verdictR+grow, red, 0.9*math.Pow(1-k, 1.4))
		}
		y = r.Max.Y
	}
	// The footnote sits at the foot of the canvas, clear of the recap; a
	// canvas too short for both leaves it out (the metadata keeps it).
	if c.Footnote != "" && s.footInStamp(c) {
		a, _ = fade(float64(el) * cardStagger)
		if c.Verdict != "" {
			a, _ = fade(s.verdictInMS(c) + cardStagger)
		}
		sf := s.fonts.stamp
		sf.draw(p, c.Footnote, -1, chromeMargin, sf.baseline(s.lay.Height-s.lay.FootH, s.lay.FootH), s.stampInk(), a, false)
	} else if c.Footnote != "" {
		fh := s.fonts.stamp.lineH
		fy := bottom - 12 - fh
		if fy >= y+12 {
			a, _ = fade(float64(el) * cardStagger)
			if c.Verdict != "" {
				a, _ = fade(s.verdictInMS(c) + cardStagger)
			}
			s.fonts.stamp.draw(p, c.Footnote, -1, x0, s.fonts.stamp.baseline(fy, fh), mix(fg, ui.ChromeBg, 0.5), a, false)
		}
	}
	return img
}

// playCard shows a card, its elements easing in, and returns how long it
// stayed. Its settled frame is a key frame.
// It starts t0 ms in: what cardIn already showed.
func (s *story) playCard(sink storySink, buf *image.NRGBA, c *StoryCard, outro bool, clock, t0 float64) float64 {
	dur := s.cardMS(c, outro)
	settle := s.cardSettleMS(c, outro) / s.speed
	// The key frame is the card settled: before the intro's chips fly.
	flyAt := dur
	if !outro && s.flies(c) {
		flyAt = dur - introFlyMS/s.speed
	}
	var key *image.NRGBA
	keyAt := dur
	t := t0
	first := true
	for t < dur-1e-6 {
		dt := s.tick
		if s.fps == 0 {
			// Text fading in is many new colours a frame: a GIF takes the
			// card's entrance at half the rate.
			dt *= 2
		}
		switch {
		case t >= settle && t < flyAt-1e-6:
			dt = flyAt - t
		case t >= settle && flyAt == dur:
			dt = dur - t
		}
		dt = math.Min(dt, dur-t)
		fr := s.cardFrame(c, outro, t)
		copy(buf.Pix, fr.Pix)
		if s.cfg.observe != nil {
			s.cfg.observe(buf, nil, frameInfo{step: -1, transition: true})
		}
		sink.frame(buf, dt, first)
		if t < flyAt-1e-6 {
			key, keyAt = cloneNRGBA(buf), math.Min(t+dt, flyAt)
		}
		first = false
		t += dt
	}
	if key == nil {
		key = cloneNRGBA(buf)
	}
	if s.cfg.Keyframes {
		name := "intro"
		if outro {
			name = "outro"
		}
		s.keys = append(s.keys, Keyframe{Name: name, Step: -1, Stage: -1, Card: name, AtMS: int(math.Round(clock + keyAt - t0)), Image: key})
	}
	return dur - t0
}

// cardInMS is how long a card takes to rise over the scene before it;
// cardInLead, the part of it the scene dims for before the card's own
// clock starts.
const (
	cardInMS   = 560.0
	cardInLead = 0.55
)

// cardIn brings card c in over a, the last frame of the scene before: a
// dims into the card's surface while the band walks from ia to ib, and
// the card's first elements are already rising as it goes. The screen
// never goes dark between them. It returns the time it took and how far
// into the card's own time it got.
func (s *story) cardIn(sink storySink, a *image.NRGBA, c *StoryCard, outro bool, ia, ib int, sa *storyStep) (took, cardT float64) {
	if s.cfg.Transition == TransitionNone || s.cfg.Transition == "" {
		return 0, 0
	}
	frames := storyFadeFrames
	if s.fps > 0 {
		frames = max(frames, int(math.Round(cardInMS/s.speed*s.fps/1000)))
	}
	delay := cardInMS / float64(frames) / s.speed
	for k := 1; k <= frames; k++ {
		u := float64(k) / float64(frames)
		cardT = math.Max(0, took+delay-cardInLead*cardInMS/s.speed)
		dim := easeOut(clamp01(u / cardInLead))
		fr := s.cardFrameOver(c, outro, cardT, float64(ia)+float64(ib-ia)*easeInOut(u), a, dim)
		if sa != nil {
			s.drawRedactBadge(fr, sa, 1-easeOut(clamp01(u/cardInLead)))
		}
		if s.cfg.observe != nil {
			s.cfg.observe(fr, nil, frameInfo{step: -1, transition: true, from: a})
		}
		sink.frame(fr, delay, false)
		took += delay
	}
	return took, cardT
}

// footInStamp is whether the outro's footnote fits at the left of the
// stamp's strip, clear of the stamp: how the file was made, beside what
// it shows.
func (s *story) footInStamp(c *StoryCard) bool {
	if s.lay.FootH == 0 {
		return false
	}
	f := s.fonts.stamp
	return chromeMargin+f.width(c.Footnote, false)+48+f.width(s.cfg.Stamp, false)+chromeMargin <= s.lay.Width
}

// introFlyMS is how long the intro's chips take to fly into the band;
// introFlyStagger, between one chip and the next.
// introTextOut is the part of the flight the card's text fades out in;
// introChipLead, the part before the first chip leaves.
const (
	introFlyMS      = 700.0
	introFlyStagger = 70.0
	introTextOut    = 0.3
	introChipLead   = 0.15
)

// flies says whether the intro's chips fly into the band: one chip per
// stage of the band, and a transition to move them by.
func (s *story) flies(c *StoryCard) bool {
	return s.cfg.Transition != TransitionNone && s.cfg.Transition != "" && len(c.Stages) > 0 &&
		len(c.Stages) == len(s.f.band.labels)
}

// drawFlyingChip draws the intro's chip i, at rest in r, fly (0..1) of
// the way through the flight to its stage in the band: it shrinks to the
// band's size and lands on the stage's circle and label, its pill fading
// as it goes, so the band is all that is left.
func (s *story) drawFlyingChip(p painter, c *StoryCard, i int, r image.Rectangle, fly float64, fg color.NRGBA) {
	n := len(c.Stages)
	// The chips leave once the text around them is mostly gone.
	lead := introChipLead * introFlyMS
	span := introFlyMS - lead - float64(n-1)*introFlyStagger
	e := easeInOut(clamp01((fly*introFlyMS - lead - float64(i)*introFlyStagger) / span))
	lerp := func(a, b float64) float64 { return a + (b-a)*e }
	band := s.f.band
	f := s.cards.row
	// At rest: the badge at the pill's left, the label after it.
	rh := float64(r.Dy())
	bx, by := float64(r.Min.X+16+9), float64(r.Min.Y)+rh/2
	tx := float64(r.Min.X + 16 + 26)
	// Landed: the band's circle and label.
	cx, cy := float64(band.cx[i]), float64(band.cy)
	lx := float64(band.labelX[i])
	ly := float64(s.f.m.baselineUI(0, flowBandH-flowTrackH))
	// A shallow sideways bow keeps the flight organic; it closes to zero at
	// both ends, so rest and landing still align exactly.
	arc := -24 * 4 * e * (1 - e)
	sz := math.Round(lerp(cardRowPt, bandSizePt)*2) / 2
	ff, err := uiFontFor(sz)
	if err != nil {
		ff = f
	}
	label := c.Stages[i].Label
	// The pill goes with the chip, fading.
	pa := 1 - e
	pw := lerp(float64(r.Dx()), float64(ff.width(label, true))+lx-cx+flowCircleR+20)
	ph := lerp(rh, 2*flowCircleR+8)
	px := lerp(float64(r.Min.X), cx-flowCircleR-8) + arc
	py := lerp(float64(r.Min.Y), cy-ph/2)
	pr := image.Rect(int(px), int(py), int(px+pw), int(py+ph))
	acc := s.ui.TabAccent
	pill(p, pr, ph/2, mix(s.ui.ChromeBg, acc, 0.14), mix(s.ui.ChromeBg, acc, 0.6), pa, pa, 1.2)
	// Landed, the chip is the band's circle and label: it fades only in
	// the last moment, onto the same place.
	land := 1 - clamp01((e-0.78)/0.22)
	s.drawBadge(p, lerp(bx, cx)+arc, lerp(by, cy), lerp(10, flowCircleR), i+1, acc, land)
	base := int(math.Round(lerp(float64(f.baseline(r.Min.Y, r.Dy())), ly)))
	ff.draw(p, label, -1, int(math.Round(lerp(tx, lx)+arc)), base, mix(fg, s.f.pal.muted, e), land, true)
}

// dither is a fixed noise in [0, 1) for pixel (x, y): added before a
// colour is rounded down, it breaks a soft gradient's bands.
func dither(x, y int) float64 {
	h := uint32(x)*73856093 ^ uint32(y)*19349663
	h ^= h >> 13
	h *= 0x5bd1e995
	h ^= h >> 15
	return float64(h&0xffff) / 65536
}
