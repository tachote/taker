package render

import (
	"fmt"
	"image"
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
	cardTitlePt   = 26.0
	cardSummaryPt = 16.0
	cardRowPt     = 15.0
	cardKickerPt  = 11.0
	cardMaxW      = 1240
	cardStagger   = 120.0 // between the elements' entrances
	cardFadeMS    = 300.0
	// The intro's stage chips come in this far apart, after its text.
	cardChipStagger = 150.0
	// The intro is read like a title slide: a base and a time per word,
	// within bounds, and never less than its entrance and a short look.
	// The outro holds cardOutroHoldMS once its last element, the verdict,
	// has landed: the recap was read as its rows came in.
	cardIntroBaseMS = 700.0
	cardIntroWordMS = 110.0
	cardIntroMinMS  = 1800.0
	cardIntroMaxMS  = 2500.0
	cardIntroLookMS = 800.0
	cardOutroHoldMS = 3000.0
	// The verdict pulses once, this long after it is in.
	cardPulseAtMS = 600.0
)

type cardFonts struct{ title, summary, row, kicker *uiFont }

func loadCardFonts() (*cardFonts, error) {
	var f cardFonts
	for _, x := range []struct {
		dst **uiFont
		pt  float64
	}{{&f.title, cardTitlePt}, {&f.summary, cardSummaryPt}, {&f.row, cardRowPt}, {&f.kicker, cardKickerPt}} {
		u, err := uiFontFor(x.pt)
		if err != nil {
			return nil, err
		}
		*x.dst = u
	}
	return &f, nil
}

// cardW is the column the card's text takes.
func (s *story) cardW() int { return min(cardMaxW, s.lay.Width-2*96) }

// checkCard refuses card text that would not fit on one line.
func (s *story) checkCard(c *StoryCard, outro bool) error {
	f := s.cards
	w := s.cardW()
	if !outro {
		if f.title.width(c.Title, true) > w {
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
	if f.row.width(c.Verdict, true)+40 > w {
		return &CardError{Outro: outro, Field: "verdict", Max: w - 40}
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
		return math.Max(ms, s.cardSettleMS(c, false)+cardIntroLookMS) / s.speed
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
	img := image.NewNRGBA(image.Rect(0, 0, s.lay.Width, s.lay.Height))
	pos := -1.0
	if outro {
		pos = float64(s.lastStage(len(s.steps)-1) + 1)
	}
	s.f.drawBand(img, pos)
	s.drawTitle(img)
	fillRect(img, image.Rect(0, flowBandH, s.lay.Width, s.lay.Height), s.ui.ChromeBg)
	s.drawStamp(img)
	p := imgPainter{img}
	// Element i fades and rises in, cardStagger after the one before.
	el := 0
	fade := func(in float64) (float64, int) {
		e := easeInOut(clamp01((t*s.speed - in) / cardFadeMS))
		return e, int(math.Round((1 - e) * 10))
	}
	alpha := func() (float64, int) {
		el++
		return fade(float64(el-1) * cardStagger)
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
	gap := 22
	if !outro {
		h = f.kicker.lineH + 10 + f.title.lineH
		h += len(s.summaryLines(c)) * f.summary.lineH
		if c.Summary != "" {
			h += 8
		}
		h += gap + 16 + f.row.lineH + 12
	} else {
		h = f.kicker.lineH + 14 + len(c.Stages)*(f.row.lineH+14)
		if c.Verdict != "" {
			h += gap + f.row.lineH + 16
		}
	}
	y := top + max(24, (bottom-top-h)/2)
	a, dy := alpha()
	f.kicker.draw(p, kicker[outro], -1, x0, f.kicker.baseline(y+dy, f.kicker.lineH), acc, a, true)
	y += f.kicker.lineH + 10
	if !outro {
		a, dy = alpha()
		f.title.draw(p, c.Title, -1, x0, f.title.baseline(y+dy, f.title.lineH), fg, a, true)
		y += f.title.lineH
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
		s.drawBadge(p, float64(x0+12), cy, 11, i+1, acc, a)
		f.row.draw(p, st.Label, -1, x0+44, f.row.baseline(y+dy, rh), fg, a, true)
		if st.Impact != "" {
			f.row.draw(p, st.Impact, -1, x0+lw, f.row.baseline(y+dy, rh), muted, a, false)
		}
		y += rh + 14
		if i < len(c.Stages)-1 {
			// A hairline between rows.
			for xx := x0; xx < x0+w; xx++ {
				p.blend(xx, y-7, ui.TabBorder, 0.6*a)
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
		ch := r.Dy()
		// One pulse once it is in, to say: this is the finding.
		if k := (t*s.speed - in - cardPulseAtMS) / rippleMS; k >= 0 && k < 1 {
			grow := 2 + 10*easeOut(k)
			ringRect(overlay{img: img}, r, grow, 2.2, float64(ch)/2+grow, red, 0.9*math.Pow(1-k, 1.4))
		}
		y = r.Max.Y
	}
	// The footnote sits at the foot of the canvas, clear of the recap; a
	// canvas too short for both leaves it out (the metadata keeps it).
	if c.Footnote != "" {
		fh := f.kicker.lineH
		fy := bottom - 12 - fh
		if fy >= y+12 {
			a, _ = fade(float64(el) * cardStagger)
			if c.Verdict != "" {
				a, _ = fade(s.verdictInMS(c) + cardStagger)
			}
			f.kicker.draw(p, c.Footnote, -1, x0, f.kicker.baseline(fy, fh), mix(fg, ui.ChromeBg, 0.5), a, false)
		}
	}
	return img
}

// playCard shows a card, its elements easing in, and returns how long it
// stayed. Its settled frame is a key frame.
func (s *story) playCard(sink storySink, buf *image.NRGBA, c *StoryCard, outro bool, clock float64) float64 {
	dur := s.cardMS(c, outro)
	settle := s.cardSettleMS(c, outro) / s.speed
	t := 0.0
	first := true
	for t < dur-1e-6 {
		dt := s.tick
		if s.fps == 0 {
			// Text fading in is many new colours a frame: a GIF takes the
			// card's entrance at half the rate.
			dt *= 2
		}
		if t >= settle {
			dt = dur - t
		}
		dt = math.Min(dt, dur-t)
		fr := s.cardFrame(c, outro, t)
		copy(buf.Pix, fr.Pix)
		if s.cfg.observe != nil {
			s.cfg.observe(buf, nil, frameInfo{step: -1, transition: true})
		}
		sink.frame(buf, dt, first)
		first = false
		t += dt
	}
	if s.cfg.Keyframes {
		name := "intro"
		if outro {
			name = "outro"
		}
		s.keys = append(s.keys, Keyframe{Name: name, Step: -1, Stage: -1, Card: name, AtMS: int(math.Round(clock + dur)), Image: cloneNRGBA(buf)})
	}
	return dur
}
