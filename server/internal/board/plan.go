package board

import "math/rand/v2"

// Timing controls the shape of a transition. All values are milliseconds.
type Timing struct {
	Stagger  int `json:"stagger"`  // delay between successive tiles (reading order)
	Tick     int `json:"tick"`     // how long each scramble frame is shown
	MinSteps int `json:"minSteps"` // scramble frames per tile, inclusive range
	MaxSteps int `json:"maxSteps"`
	Settle   int `json:"settle"` // flap "settle" wobble after the final character lands
}

// DefaultTiming reproduces the feel of the original FlipOff web app this project started from.
var DefaultTiming = Timing{Stagger: 25, Tick: 70, MinSteps: 10, MaxSteps: 13, Settle: 450}

// TileAnim is the scripted animation of a single tile.
//
// Frame k (0-based) of Chars/Colors is shown from Delay + k*Tick. The target
// character lands at Delay + len(Chars)*Tick and then settles for Settle ms.
// Colors holds one byte per frame: an index ('0'..'9') into the scramble palette.
type TileAnim struct {
	Index  int    `json:"i"`
	Delay  int    `json:"d"`
	Chars  string `json:"s"`
	Colors string `json:"k"`
}

// Plan is the full script for one board transition.
type Plan struct {
	Tiles    []TileAnim `json:"tiles"`
	Duration int        `json:"duration"` // ms from start until every tile has settled
}

// PlanTransition scripts the animation from one grid to another. Only tiles
// whose character (or resting color) changes animate, just like a real
// board. Grids of a different shape are treated as starting from blank.
// fromColors/toColors are optional color grids (see FitPicture); nil means
// no colored tiles.
func PlanTransition(from, to []string, cols int, paletteSize int, t Timing, rng *rand.Rand, colorGrids ...[]string) Plan {
	var fromC, toC []string
	if len(colorGrids) == 2 {
		fromC, toC = colorGrids[0], colorGrids[1]
	}
	colorAt := func(g []string, r, c int) byte {
		if r < len(g) && c < len(g[r]) {
			return g[r][c]
		}
		return ' '
	}
	if paletteSize < 1 {
		paletteSize = 1
	}
	if paletteSize > 10 {
		paletteSize = 10
	}
	sameShape := len(from) == len(to)
	scr := []rune(ScrambleCharset)
	var p Plan
	for r, line := range to {
		target := []rune(line)
		var prev []rune
		if sameShape {
			prev = []rune(from[r])
		}
		for c, ch := range target {
			fc, tc := colorAt(fromC, r, c), colorAt(toC, r, c)
			if !sameShape {
				fc = ' '
			}
			if fc == tc {
				if c < len(prev) && prev[c] == ch {
					continue
				}
				if len(prev) <= c && ch == ' ' && tc == ' ' {
					continue // blank onto blank
				}
			}
			steps := t.MinSteps
			if t.MaxSteps > t.MinSteps {
				steps += rng.IntN(t.MaxSteps - t.MinSteps + 1)
			}
			chars := make([]rune, steps)
			colors := make([]byte, steps)
			for k := range chars {
				chars[k] = scr[rng.IntN(len(scr))]
				colors[k] = byte('0' + k%paletteSize)
			}
			delay := (r*cols + c) * t.Stagger
			p.Tiles = append(p.Tiles, TileAnim{Index: r*cols + c, Delay: delay, Chars: string(chars), Colors: string(colors)})
			if end := delay + steps*t.Tick + t.Settle; end > p.Duration {
				p.Duration = end
			}
		}
	}
	return p
}
