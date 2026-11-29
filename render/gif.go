package render

import (
	"bytes"
	"cmp"
	"image"
	"image/color"
	"image/gif"
	"math"
	"runtime"
	"slices"
	"sync"
)

// FlowGIF is an encoded flow and what it holds.
type FlowGIF struct {
	Data          []byte
	Width, Height int
	Frames        int // GIF frames after identical ones were merged
	DurationMS    int // one pass, as encoded (whole centiseconds)
}

// RenderFlow composes the flow and encodes it as an animated GIF.
//
// The stdlib encoder is used as is; what it lacks is decided here. A GIF frame
// carries at most 256 colours, so each frame gets its own palette built from
// its own pixels (quantize), mapped without dithering — dither is noise on
// exactly the pixels a reader looks at, the glyph edges. Frames are sent as
// the rectangle that changed since the previous one, with disposal "none", so
// a progress tick costs a strip of a few hundred bytes rather than a frame.
func RenderFlow(cfg *FlowConfig) (*FlowGIF, error) {
	f, err := newFlow(cfg)
	if err != nil {
		return nil, err
	}
	s := newFrameSink(f.lay.Width, f.lay.Height)
	n := len(f.steps)
	for i := 0; i < n; i++ {
		hold := cfg.HoldMS
		if i == n-1 {
			hold = cfg.LastHoldMS
		}
		f.hold(s, i, hold)
		switch {
		case i < n-1:
			f.transition(s, i, i+1, 1)
		case cfg.Loop == 0:
			// Back to the first step: the slide runs the other way, so the
			// walk visibly rewinds instead of claiming step 1 comes after 3.
			f.transition(s, i, 0, -1)
		}
	}
	return s.encode(cfg.Loop)
}

// hold shows step i for ms: the full frame, then the progress bar filling in
// ticks. Each tick is a strip of the track — the only pixels that change.
func (f *flow) hold(s *frameSink, i, ms int) {
	periods := max(2, int(math.Round(float64(ms)/flowTickMS)))
	periods = max(1, min(periods, ms/flowMinDelayMS))
	period := float64(ms) / float64(periods)
	s.key(f.frame(float64(i), f.content[i]), period)
	ticks := periods - 1
	prev := 0
	for k := 1; k <= ticks; k++ {
		x := int(math.Round(float64(f.lay.Width) * float64(k) / float64(ticks)))
		r := image.Rect(prev, flowBandH-flowTrackH, x, flowBandH)
		s.patch(r, f.pal.accent, period)
		prev = x
	}
}

// transition walks from step a to step b. The band moves with the content:
// pos runs from a to b on the same eased curve, so the connector fills while
// the next capture fades or slides in. dir < 0 is the walk back to the first
// step, where the band crossfades instead (see resetFrame). The last frame
// of a transition is never drawn — it is the next hold frame.
func (f *flow) transition(s *frameSink, a, b, dir int) {
	frames, ms := 0, 0
	switch f.cfg.Transition {
	case TransitionFade:
		frames, ms = flowFadeFrames, flowFadeMS
	case TransitionSlide:
		frames, ms = flowSlideFrames, flowSlideMS
	default:
		return
	}
	delay := float64(ms) / float64(frames)
	for k := 1; k < frames; k++ {
		e := easeInOut(float64(k) / float64(frames))
		pos := float64(a) + (float64(b)-float64(a))*e
		var content *image.NRGBA
		if f.cfg.Transition == TransitionFade {
			content = fadeContent(f.content[a], f.content[b], e)
		} else {
			shift := int(math.Round(e * float64(f.lay.Width)))
			content = slideContent(f.content[a], f.content[b], shift, dir)
		}
		if dir < 0 {
			s.full(f.resetFrame(a, b, e, content), delay)
		} else {
			s.full(f.frame(pos, content), delay)
		}
	}
}

// ── Frame sink ───────────────────────────────────────────────────────────────

// frameSink turns full frames into the rectangles that changed, merges a frame
// that changed nothing into the previous one's delay, and quantizes frames on
// every core while the composer keeps drawing.
type frameSink struct {
	w, h   int
	cur    *image.NRGBA // the canvas as the viewer sees it so far (pre-palette)
	rects  []image.Rectangle
	delays []float64 // ms
	out    []*image.Paletted
	jobs   chan sinkJob
	wg     sync.WaitGroup
	mu     sync.Mutex
	// pins are colours every frame that holds them keeps exact: the
	// surfaces. Left to each frame's palette, a surface a few levels from
	// another in its bucket comes out in one frame's shade or the other's,
	// and text cleared off it leaves its shape behind. Set before the first
	// frame.
	pins map[uint32]bool
}

type sinkJob struct {
	i   int
	img *image.NRGBA
}

func newFrameSink(w, h int) *frameSink {
	s := &frameSink{w: w, h: h, cur: image.NewNRGBA(image.Rect(0, 0, w, h))}
	workers := max(1, runtime.GOMAXPROCS(0))
	// Bounded, so a fast composer cannot pile up every frame of a long flow
	// in memory waiting for the quantizer.
	s.jobs = make(chan sinkJob, workers)
	for range workers {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for j := range s.jobs {
				p := quantizePinned(j.img, s.pins)
				s.mu.Lock()
				s.out[j.i] = p
				s.mu.Unlock()
			}
		}()
	}
	return s
}

// key sends a whole-canvas frame in full. A hold frame is one: sent as a
// diff, the pixels a transition left unchanged would keep the colours of
// that frame's palette — a crossfade's, crowded with blends — and the step
// on screen would no longer be the step as quantized on its own.
func (s *frameSink) key(img *image.NRGBA, ms float64) {
	s.cur = img
	s.emit(img.Rect, img, ms)
}

// full sends a whole-canvas frame; only the part that differs goes out.
func (s *frameSink) full(img *image.NRGBA, ms float64) {
	if len(s.rects) == 0 {
		// The first frame is the whole canvas: there is nothing under it.
		s.cur = img
		s.emit(img.Rect, img, ms)
		return
	}
	r := diffRect(s.cur, img, img.Rect)
	s.cur = img
	s.emit(r, img, ms)
}

// keyCopy sends img whole, like key, but copies it: the caller may reuse
// its buffer for the next frame.
func (s *frameSink) keyCopy(img *image.NRGBA, ms float64) {
	copy(s.cur.Pix, img.Pix)
	s.emit(img.Rect, s.cur, ms)
}

// delta sends what changed since the previous frame, copying img so the
// caller may reuse its buffer. Inside the changed rectangle, pixels that did
// not change are sent transparent: a frame that types one word into the
// narration and ticks the progress bar changes two strips far apart, and
// their bounding box is most of the canvas. Transparent runs cost the LZW
// coder next to nothing, and with disposal none they leave the previous
// pixels — exact, as quantized when they were last drawn — in place.
func (s *frameSink) delta(img *image.NRGBA, ms float64) {
	if len(s.rects) == 0 {
		s.keyCopy(img, ms)
		return
	}
	r := diffRect(s.cur, img, img.Rect)
	if r.Empty() {
		s.delays[len(s.delays)-1] += ms
		return
	}
	crop := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := img.Pix[img.PixOffset(r.Min.X, y):img.PixOffset(r.Max.X, y)]
		cur := s.cur.Pix[s.cur.PixOffset(r.Min.X, y):s.cur.PixOffset(r.Max.X, y)]
		dst := crop.Pix[crop.PixOffset(r.Min.X, y):crop.PixOffset(r.Max.X, y)]
		for i := 0; i < len(src); i += 4 {
			if src[i] != cur[i] || src[i+1] != cur[i+1] || src[i+2] != cur[i+2] {
				copy(dst[i:i+4], src[i:i+4])
				dst[i+3] = 0xff
				copy(cur[i:i+4], src[i:i+4])
			}
		}
	}
	i := len(s.rects)
	s.rects = append(s.rects, r)
	s.delays = append(s.delays, ms)
	s.mu.Lock()
	s.out = append(s.out, nil)
	s.mu.Unlock()
	s.jobs <- sinkJob{i: i, img: crop}
}

// patch paints r with c and sends it.
func (s *frameSink) patch(r image.Rectangle, c color.NRGBA, ms float64) {
	r = r.Intersect(s.cur.Rect)
	next := image.NewNRGBA(r)
	fillRect(next, r, c)
	d := diffRect(s.cur, next, r)
	if !d.Empty() {
		fillRect(s.cur, d, c)
	}
	s.emit(d, next, ms)
}

// emit queues the rectangle r of src as a frame, or, when r is empty — the
// frame shows nothing new — lengthens the previous frame instead.
func (s *frameSink) emit(r image.Rectangle, src *image.NRGBA, ms float64) {
	if r.Empty() && len(s.rects) > 0 {
		s.delays[len(s.delays)-1] += ms
		return
	}
	crop := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(crop.Pix[crop.PixOffset(r.Min.X, y):crop.PixOffset(r.Max.X, y)],
			src.Pix[src.PixOffset(r.Min.X, y):src.PixOffset(r.Max.X, y)])
	}
	i := len(s.rects)
	s.rects = append(s.rects, r)
	s.delays = append(s.delays, ms)
	s.mu.Lock()
	s.out = append(s.out, nil)
	s.mu.Unlock()
	s.jobs <- sinkJob{i: i, img: crop}
}

func (s *frameSink) encode(loop int) (*FlowGIF, error) {
	close(s.jobs)
	s.wg.Wait()
	g := &gif.GIF{
		Image:     s.out,
		Delay:     centiseconds(s.delays),
		Disposal:  make([]byte, len(s.out)),
		Config:    image.Config{Width: s.w, Height: s.h},
		LoopCount: loopCount(loop),
	}
	for i := range g.Disposal {
		g.Disposal[i] = gif.DisposalNone
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		return nil, err
	}
	total := 0
	for _, d := range g.Delay {
		total += d * 10
	}
	return &FlowGIF{Data: buf.Bytes(), Width: s.w, Height: s.h, Frames: len(s.out), DurationMS: total}, nil
}

// loopCount turns "play N times" into the NETSCAPE loop field image/gif
// writes: 0 loops forever, -1 omits the extension (one play), and N-1 asks
// for N-1 restarts after the first play.
func loopCount(plays int) int {
	switch plays {
	case 0:
		return 0
	case 1:
		return -1
	}
	return plays - 1
}

// centiseconds turns millisecond delays into GIF centiseconds without
// drifting: each frame ends at the rounded running total, so a 62.5ms tick
// alternates 6 and 7 and a 2.5s hold still lasts 2.5s.
func centiseconds(ms []float64) []int {
	out := make([]int, len(ms))
	t, prev := 0.0, 0
	for i, d := range ms {
		t += d
		end := int(math.Round(t / 10))
		out[i] = max(2, end-prev)
		prev = max(end, prev+out[i])
	}
	return out
}

// diffRect is the bounding box of the pixels in r where a and b differ.
func diffRect(a, b *image.NRGBA, r image.Rectangle) image.Rectangle {
	r = r.Intersect(a.Rect).Intersect(b.Rect)
	minX, minY, maxX, maxY := r.Max.X, r.Max.Y, r.Min.X-1, r.Min.Y-1
	for y := r.Min.Y; y < r.Max.Y; y++ {
		ra := a.Pix[a.PixOffset(r.Min.X, y):a.PixOffset(r.Max.X, y)]
		rb := b.Pix[b.PixOffset(r.Min.X, y):b.PixOffset(r.Max.X, y)]
		if bytes.Equal(ra, rb) {
			continue
		}
		l := 0
		for l < len(ra) && ra[l] == rb[l] {
			l++
		}
		h := len(ra) - 1
		for h >= 0 && ra[h] == rb[h] {
			h--
		}
		minX = min(minX, r.Min.X+l/4)
		maxX = max(maxX, r.Min.X+h/4)
		minY = min(minY, y)
		maxY = y
	}
	if maxY < minY {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

// ── Quantizer ────────────────────────────────────────────────────────────────

// quantize maps img onto a palette of at most 256 colours built from img.
//
// An image with 256 colours or fewer gets exactly those: the frame decodes to
// the source pixels. Taker's captures hold a few hundred to a few thousand
// colours — flat panels, a dozen syntax colours, and the anti-aliased ramps
// between them — so the rest go through a 5-5-5 histogram: 32768 buckets
// of 8×8×8 values. Each bucket is represented by its most frequent actual
// colour (a majority vote, so a flat background stays its exact value instead
// of drifting to a bucket mean), the most populous buckets take most of the
// palette, and the last entries go to whichever buckets are farthest from
// every chosen colour — a red mark border or a black redaction box covers
// few pixels and must not be traded for a fifth grey. Every pixel then maps
// through a 32k lookup table, so the per-pixel cost is a shift and a load.
//
// A pixel with alpha 0 is "unchanged" (see delta): it maps to a transparent
// entry kept at the end of the palette, and the colours get one entry less.
func quantize(img *image.NRGBA) *image.Paletted { return quantizePinned(img, nil) }

// quantizePinned is quantize with the pinned colours img holds kept exact.
func quantizePinned(img *image.NRGBA, pins map[uint32]bool) *image.Paletted {
	clear := hasClear(img)
	size := 256
	if clear {
		size = 255
	}
	if pal, ok := exactPalette(img, size); ok {
		return mapExact(img, pal, clear)
	}
	var h histogram
	h.add(img)
	pinAt := map[uint32]uint8{}
	var pal color.Palette
	for _, k := range present(img, pins) {
		pinAt[k] = uint8(len(pal))
		pal = append(pal, keyColor(k))
	}
	for _, c := range h.palette(size - len(pal)) {
		n := c.(color.NRGBA)
		if _, dup := pinAt[rgbKey(n.R, n.G, n.B)]; !dup {
			pal = append(pal, c)
		}
	}
	var lut [1 << 15]uint8
	h.fillLUT(&lut, pal)
	ti := uint8(len(pal))
	if clear {
		pal = append(pal, color.NRGBA{})
	}
	out := image.NewPaletted(img.Rect, pal)
	pix := img.Pix
	b := img.Rect
	last, li := uint32(1<<31), uint8(0)
	for y := 0; y < b.Dy(); y++ {
		src := pix[y*img.Stride : y*img.Stride+b.Dx()*4]
		dst := out.Pix[y*out.Stride : y*out.Stride+b.Dx()]
		for x := range dst {
			p := src[x*4 : x*4+4 : x*4+4]
			if p[3] == 0 {
				dst[x] = ti
				continue
			}
			if k := rgbKey(p[0], p[1], p[2]); k != last {
				last = k
				if i, ok := pinAt[k]; ok {
					li = i
				} else {
					li = lut[bucket(p[0], p[1], p[2])]
				}
			}
			dst[x] = li
		}
	}
	return out
}

// present is the pins img holds, in a fixed order.
func present(img *image.NRGBA, pins map[uint32]bool) []uint32 {
	if len(pins) == 0 {
		return nil
	}
	found := map[uint32]bool{}
	b := img.Rect
	last := uint32(1 << 31)
	for y := 0; y < b.Dy() && len(found) < len(pins); y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+b.Dx()*4]
		for i := 0; i < len(row); i += 4 {
			if row[i+3] == 0 {
				continue
			}
			if k := rgbKey(row[i], row[i+1], row[i+2]); k != last {
				last = k
				if pins[k] {
					found[k] = true
				}
			}
		}
	}
	out := make([]uint32, 0, len(found))
	for k := range found {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// hasClear reports whether img holds a pixel with alpha 0.
func hasClear(img *image.NRGBA) bool {
	b := img.Rect
	for y := 0; y < b.Dy(); y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+b.Dx()*4]
		for i := 3; i < len(row); i += 4 {
			if row[i] == 0 {
				return true
			}
		}
	}
	return false
}

func bucket(r, g, b uint8) int { return int(r>>3)<<10 | int(g>>3)<<5 | int(b>>3) }

func rgbKey(r, g, b uint8) uint32 { return uint32(r)<<16 | uint32(g)<<8 | uint32(b) }

// exactPalette collects the distinct colours of img, giving up past 256.
// Runs of one colour are the common case, so the map is only consulted when
// the colour changes.
func exactPalette(img *image.NRGBA, size int) (map[uint32]uint8, bool) {
	seen := make(map[uint32]uint8, 64)
	last := uint32(1 << 31)
	b := img.Rect
	for y := 0; y < b.Dy(); y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+b.Dx()*4]
		for i := 0; i < len(row); i += 4 {
			if row[i+3] == 0 {
				continue
			}
			k := rgbKey(row[i], row[i+1], row[i+2])
			if k == last {
				continue
			}
			last = k
			if _, ok := seen[k]; !ok {
				if len(seen) == size {
					return nil, false
				}
				seen[k] = uint8(len(seen))
			}
		}
	}
	return seen, true
}

func mapExact(img *image.NRGBA, idx map[uint32]uint8, clear bool) *image.Paletted {
	pal := make(color.Palette, len(idx))
	for k, i := range idx {
		pal[i] = color.NRGBA{uint8(k >> 16), uint8(k >> 8), uint8(k), 0xff}
	}
	ti := uint8(len(pal))
	if clear {
		pal = append(pal, color.NRGBA{})
	}
	out := image.NewPaletted(img.Rect, pal)
	b := img.Rect
	last, li := uint32(1<<31), uint8(0)
	for y := 0; y < b.Dy(); y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+b.Dx()*4]
		dst := out.Pix[y*out.Stride : y*out.Stride+b.Dx()]
		for x := range dst {
			if row[x*4+3] == 0 {
				dst[x] = ti
				continue
			}
			k := rgbKey(row[x*4], row[x*4+1], row[x*4+2])
			if k != last {
				last, li = k, idx[k]
			}
			dst[x] = li
		}
	}
	return out
}

// histogram is the 5-5-5 census of one frame: how many pixels fall in each
// bucket, and the bucket's majority colour (Boyer-Moore vote — one candidate
// and a counter per bucket, so the census stays one pass with no map).
type histogram struct {
	count [1 << 15]uint32
	cand  [1 << 15]uint32 // candidate colour (rgbKey)
	votes [1 << 15]int32
}

func (h *histogram) add(img *image.NRGBA) {
	b := img.Rect
	for y := 0; y < b.Dy(); y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+b.Dx()*4]
		for i := 0; i < len(row); i += 4 {
			if row[i+3] == 0 {
				continue
			}
			r, g, bl := row[i], row[i+1], row[i+2]
			k := bucket(r, g, bl)
			c := rgbKey(r, g, bl)
			h.count[k]++
			switch {
			case h.cand[k] == c:
				h.votes[k]++
			case h.votes[k] == 0:
				h.cand[k], h.votes[k] = c, 1
			default:
				h.votes[k]--
			}
		}
	}
}

// farShare is the slice of the palette reserved for coverage rather than
// popularity. Measured on taker's captures (HTTP, terminal and snap images
// at 1400-2100 exact colours, 310-460 occupied buckets): with none, the
// rarest colours land up to ~70 levels off; with 48, the worst pixel of a
// hold frame is 9-15 levels off and fewer than 1 in 15000 pixels is past 8.
// Anything from 32 to 160 measured the same, so the popular buckets keep as
// many entries as possible. Finer 6-6-6 buckets measured worse: more
// buckets compete for the same 256 entries.
const farShare = 48

func (h *histogram) palette(size int) color.Palette {
	var occ []int
	for k, n := range h.count {
		if n > 0 {
			occ = append(occ, k)
		}
	}
	slices.SortFunc(occ, func(a, b int) int {
		return cmp.Or(cmp.Compare(h.count[b], h.count[a]), cmp.Compare(a, b))
	})
	if len(occ) <= size {
		pal := make(color.Palette, len(occ))
		for i, k := range occ {
			pal[i] = keyColor(h.cand[k])
		}
		return pal
	}
	popular := size - farShare
	chosen := make([]uint32, 0, size)
	for _, k := range occ[:popular] {
		chosen = append(chosen, h.cand[k])
	}
	// Farthest-point fill: each round adds the bucket worst served by the
	// palette so far. dist is kept per remaining bucket and only lowered.
	rest := occ[popular:]
	dist := make([]int, len(rest))
	for i, k := range rest {
		dist[i] = math.MaxInt
		for _, c := range chosen {
			dist[i] = min(dist[i], colorDist(h.cand[k], c))
		}
	}
	for len(chosen) < size {
		best := -1
		for i := range rest {
			if dist[i] > 0 && (best < 0 || dist[i] > dist[best]) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		c := h.cand[rest[best]]
		chosen = append(chosen, c)
		for i, k := range rest {
			dist[i] = min(dist[i], colorDist(h.cand[k], c))
		}
	}
	pal := make(color.Palette, len(chosen))
	for i, c := range chosen {
		pal[i] = keyColor(c)
	}
	return pal
}

// fillLUT points every occupied bucket at the palette colour nearest its
// representative.
func (h *histogram) fillLUT(lut *[1 << 15]uint8, pal color.Palette) {
	keys := make([]uint32, len(pal))
	for i, c := range pal {
		n := c.(color.NRGBA)
		keys[i] = rgbKey(n.R, n.G, n.B)
	}
	for k, n := range h.count {
		if n == 0 {
			continue
		}
		best, bd := 0, math.MaxInt
		for i, pk := range keys {
			if d := colorDist(h.cand[k], pk); d < bd {
				best, bd = i, d
				if d == 0 {
					break
				}
			}
		}
		lut[k] = uint8(best)
	}
}

func keyColor(k uint32) color.NRGBA {
	return color.NRGBA{uint8(k >> 16), uint8(k >> 8), uint8(k), 0xff}
}

// colorDist is squared RGB distance with the usual luma weights (green
// matters most to the eye, blue least), so the palette spends its entries
// where a difference would show.
func colorDist(a, b uint32) int {
	dr := int(a>>16&0xff) - int(b>>16&0xff)
	dg := int(a>>8&0xff) - int(b>>8&0xff)
	db := int(a&0xff) - int(b&0xff)
	return 3*dr*dr + 6*dg*dg + db*db
}
