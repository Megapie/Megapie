//go:build !nogui

package tray

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var routePalette = [...]string{
	"#d97757", "#bd8638", "#a59234", "#849e4a", "#5aa66c", "#25a98f",
	"#00a6b0", "#2e9fc9", "#5e95d7", "#858ad7", "#a47fca", "#bb77b1",
}

var routeHues = map[string]uint32{
	"claude": 0, "codex": 9, "gemini": 7, "copilot": 10, "cursor": 5, "opencode": 2,
	"crush": 11, "goose": 3, "pi": 4, "omp": 11, "omo": 10, "dsh": 6,
	"commandcode": 1, "mimocode": 8, "deveco": 7,
}

type flight struct {
	id       int64
	from     string
	tint     s.Color
	legs     []routeLeg
	tried    int
	finished bool
}

const (
	flightFade = 300 * time.Millisecond
	errorPause = 260 * time.Millisecond
)

type routeLeg struct {
	node             string
	source, back     bool
	color            s.Color
	start, move, end time.Time
}

func (f *flight) last() routeLeg { return f.legs[len(f.legs)-1] }

func (f *flight) add(now time.Time, node string, source, back bool, color s.Color, ms int) {
	if len(f.legs) > 0 && now.Before(f.last().end) {
		now = f.last().end
	}
	move := now
	if back && !source && color == bad {
		move = move.Add(errorPause)
	}
	f.legs = append(f.legs, routeLeg{node, source, back, color, now, move, move.Add(time.Duration(ms) * time.Millisecond)})
}

func (f *flight) see(r *routeView, now time.Time) {
	if f.finished {
		return
	}
	if len(f.legs) == 0 {
		f.add(now, f.from, true, false, f.tint, 420)
	}
	for f.tried < len(r.tries) {
		e := r.tries[f.tried]
		if f.last().source || f.last().back {
			f.add(now, e.id, false, false, f.tint, 460)
		}
		if e.state == answering && f.tried+1 == len(r.tries) {
			return
		}
		f.tried++
		if e.state == rejected {
			f.add(now, e.id, false, true, bad, 360)
			continue
		}
		f.add(now, e.id, false, true, e.state.color(), 420)
		f.add(now, f.from, true, true, e.state.color(), 420)
		f.finished = true
		return
	}
	if r.state != answering {
		if r.state != answered {
			f.add(now, f.from, true, true, r.state.color(), 420)
		}
		f.finished = true
	}
}

func (f *flight) over(now time.Time) bool { return f.finished && now.Sub(f.last().end) >= flightFade }

func routePulse(t time.Duration) float32 {
	return .725 + .275*float32(math.Cos(float64(t)*2*math.Pi/float64(1200*time.Millisecond)))
}

func (f *flight) draw(pen *ui.Painter, wires []routeWire) {
	now := pen.Now()
	i := 0
	for i+1 < len(f.legs) && !now.Before(f.legs[i+1].start) {
		i++
	}
	leg := f.legs[i]
	k := min(1, max(0, float32(now.Sub(leg.move))/float32(leg.end.Sub(leg.move))))
	alpha := float32(1)
	if k == 1 && !f.finished {
		alpha = routePulse(now.Sub(leg.end))
		pen.AnimationFrameRate(24)
	} else {
		pen.AnimationFrameRate(60)
		if k == 1 {
			alpha = 1 - float32(now.Sub(leg.end))/float32(flightFade)
		}
	}
	theme := pen.Theme()
	col := theme.Resolve(leg.color)
	if i > 0 {
		col = theme.Resolve(f.legs[i-1].color).Mix(col, float32(now.Sub(leg.start))/float32(200*time.Millisecond))
	}
	if k < .5 {
		k = 2 * k * k
	} else {
		k = 1 - 2*(1-k)*(1-k)
	}
	if leg.back {
		k = 1 - k
	}
	const fade = 250 * time.Millisecond
	lit := float32(now.Sub(leg.move)) / float32(fade)
	switch {
	case now.Before(leg.move):
		lit = 1 - float32(now.Sub(leg.start))/float32(fade)
	case !now.Before(leg.end) && (leg.back || leg.source):
		lit = 1 - float32(now.Sub(leg.end))/float32(fade)
	case leg.back && !leg.source && leg.move.Equal(leg.start):
		lit = 1
	}
	for j := range wires {
		w := &wires[j]
		if w.node == leg.node && w.source == leg.source {
			w.light(pen, f.tint, lit)
			x, y := w.at(k)
			dot := ui.Rect{X: x - 3.5, Y: y - 3.5, W: 7, H: 7}
			pen.Shadow(dot, 3.5, 0, 0, 3, 0, col.Alpha(.60*alpha))
			pen.Fill(dot, col.Alpha(alpha), 3.5)
		} else if i > 0 {
			prev := f.legs[i-1]
			if w.node == prev.node && w.source == prev.source {
				w.light(pen, f.tint, 1-float32(now.Sub(prev.end))/float32(fade))
			}
		}
	}
}

type routeWire struct {
	node         string
	source       bool
	badge        ui.Element
	x, y, dx, dy float32
	path         ui.Path
	length       [17]float32
}

func (w *routeWire) connect(pen *ui.Painter, h ui.Rect) {
	b := w.badge.Bounds()
	x, y, end, to := h.X+h.W+2, h.Y+h.H/2, b.X-3, b.Y+b.H/2
	if w.source {
		x, y, end, to = b.X+b.W+3, to, h.X-2, y
	}
	if x != w.x || y != w.y || end-x != w.dx || to-y != w.dy {
		w.x, w.y, w.dx, w.dy = x, y, end-x, to-y
		mid := (x + end) / 2
		w.path.Reset().MoveTo(x, y).CubeTo(mid, y, mid, to, end, to)
		for i := 1; i < len(w.length); i++ {
			a, b := w.point(float32(i) / float32(len(w.length)-1))
			w.length[i] = w.length[i-1] + float32(math.Hypot(float64(a-x), float64(b-y)))
			x, y = a, b
		}
	}
	pen.StrokePath(&w.path, 1.5, pen.Theme().Resolve(rail))
}

func (w *routeWire) light(pen *ui.Painter, tint s.Color, level float32) {
	if level > 0 {
		theme := pen.Theme()
		pen.StrokePath(&w.path, 1.5, theme.Resolve(rail).Mix(theme.Resolve(face).Mix(tint, .55), level))
	}
}

func (w *routeWire) point(t float32) (float32, float32) {
	return w.x + w.dx*t*(1.5-1.5*t+t*t), w.y + w.dy*t*t*(3-2*t)
}

func (w *routeWire) at(k float32) (float32, float32) {
	n := len(w.length) - 1
	d := k * w.length[n]
	for i := 1; i <= n; i++ {
		if d <= w.length[i] && w.length[i] > w.length[i-1] {
			f := (d - w.length[i-1]) / (w.length[i] - w.length[i-1])
			return w.point((float32(i-1) + f) / float32(n))
		}
	}
	return w.point(1)
}

func (scene *routeScene) tint(id string) s.Color {
	h, known := routeHues[id]
	if !known {
		for _, ch := range id {
			h = 31*h + uint32(ch)
		}
	}
	for _, f := range scene.flights {
		if f.from == id {
			return f.tint
		}
	}
	for {
		col := s.Hex(routePalette[h%uint32(len(routePalette))])
		used := false
		for _, f := range scene.flights {
			used = used || f.tint == col
		}
		if !used {
			return col
		}
		h++
	}
}
