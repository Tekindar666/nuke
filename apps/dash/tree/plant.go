package tree

import (
	"math"
	"strings"
)

// Width is the number of columns every plant is drawn in, so plants line up in the garden.
const Width = 32

// Plant draws a goal's tree as lines of text, top row first, trailing spaces trimmed.
// total sets how big the tree gets when every topic is done; done sets how far it has grown:
// its size, how dense its leaves are and how many branches it has. 0 done is a seed.
// Same input, same tree.
func Plant(done, total int) []string {
	total = max(total, 0)
	done = min(max(done, 0), total)
	if done == 0 {
		c := newCanvas(1)
		c.set(Width/2-1, 0, 'o')
		return c.lines()
	}

	p := float64(done) / float64(total)
	full := 0.45 + 0.55*float64(min(total, 8)-1)/7
	s := full * (0.3 + 0.7*p)

	rx := 14 * s
	ry := max(1, 4.5*s)
	bare := max(1, int(math.Round(5.5*s)))
	cy := float64(bare) + ry
	h := int(math.Ceil(cy+ry)) + 1
	wide := s >= 0.75
	cx := float64(Width/2 - 1)
	if wide {
		cx += 0.5
	}
	c := newCanvas(h)

	density := 0.65 + 0.3*p
	for y := range h {
		for x := range Width {
			dx := (float64(x) - cx) / max(rx, 1.5)
			dy := (float64(y) - cy) / ry
			if dx*dx+dy*dy <= 1+0.35*(noise(x, y, 1)-0.5) && noise(x, y, 2) < density {
				c.set(x, y, '&')
			}
		}
	}

	left := Width/2 - 1
	right := left
	if wide {
		right++
	}
	top := int(math.Round(cy))
	for y := 0; y <= top; y++ {
		c.set(left, y, '|')
		c.set(right, y, '|')
	}

	if rx >= 3 {
		pairs := max(1, int(math.Round(p*float64(1+int(s*2)))))
		for i := range pairs {
			start := int(math.Round(cy-ry*0.6)) - 3*i
			if start < 1 {
				break
			}
			length := max(1, int(math.Round(ry*1.1)))
			if i > 0 {
				length = max(1, int(math.Round(ry*0.4)))
			}
			for j := 1; j <= length && float64(start+j) <= cy+ry*0.6; j++ {
				c.set(left-j, start+j, '\\')
				c.set(right+j, start+j, '/')
			}
		}
	}

	switch {
	case wide && bare >= 4:
		c.text(left-4, 0, "__/ || \\__")
		c.text(left-1, 1, "/||\\")
	case wide:
		c.text(left-1, 0, "/||\\")
	case s >= 0.45 && bare >= 2:
		c.text(left-1, 0, "/|\\")
	}
	return c.lines()
}

// noise is a fixed pseudo-random value in [0, 1) for a cell, so trees look organic but never change.
func noise(x, y, layer int) float64 {
	h := uint32(x)*374761393 + uint32(y)*668265263 + uint32(layer)*3266489917
	h ^= h >> 16
	h *= 0x7feb352d
	h ^= h >> 15
	h *= 0x846ca68b
	h ^= h >> 16
	return float64(h) / (math.MaxUint32 + 1.0)
}

// canvas rows are stored bottom first: y 0 is the row on the ground.
type canvas [][]rune

func newCanvas(h int) canvas {
	c := make(canvas, h)
	for y := range c {
		c[y] = []rune(strings.Repeat(" ", Width))
	}
	return c
}

func (c canvas) set(x, y int, r rune) {
	if y >= 0 && y < len(c) && x >= 0 && x < Width {
		c[y][x] = r
	}
}

// text writes s left to right; spaces in s are written too, clearing what was there.
func (c canvas) text(x, y int, s string) {
	for i, r := range []rune(s) {
		c.set(x+i, y, r)
	}
}

func (c canvas) lines() []string {
	out := make([]string, 0, len(c))
	for y := len(c) - 1; y >= 0; y-- {
		line := strings.TrimRight(string(c[y]), " ")
		if line == "" && len(out) == 0 {
			continue
		}
		out = append(out, line)
	}
	return out
}

// Run is a stretch of one kind of character in a plant line, for coloring in the template.
type Run struct {
	Class string
	Text  string
}

// Runs splits a plant line into runs: "leaf" for &, "wood" for trunk and branches,
// "seed" for the seed, "" for spaces.
func Runs(line string) []Run {
	var runs []Run
	for _, r := range line {
		class := charClass(r)
		if n := len(runs); n > 0 && runs[n-1].Class == class {
			runs[n-1].Text += string(r)
			continue
		}
		runs = append(runs, Run{Class: class, Text: string(r)})
	}
	return runs
}

func charClass(r rune) string {
	switch r {
	case ' ':
		return ""
	case '&':
		return "leaf"
	case 'o':
		return "seed"
	default:
		return "wood"
	}
}
