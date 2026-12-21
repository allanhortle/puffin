package daemon

import (
	"bytes"
	"embed"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// The Stream Deck's status icons, one for each word a key can show: 1-bit
// pixel sprites from Nikoichu's CC0 pack, credited in icons/README.md. A
// folder of my own, with one PNG for each word named for it, takes their
// place.
//
// Either is drawn the same way. The sprites are black lines round a white
// fill, made for a light background; on a dark key the eye takes the fill
// and loses the lines in the dark. So an icon's ink is its light pixels, or
// all of them where none is light, and its dark lines are left clear. The
// drawing is cropped to what it covers, centred on a square, and scaled up
// by whole pixels, so that pixel art stays sharp, then its ink is put in the
// key's colour, or white.
//
//go:embed icons/*.png
var iconFiles embed.FS

// iconSize is the most an icon is scaled up to.
const iconSize = 96

type iconSet struct {
	dir   string // my own icons, or empty for puffin's
	mu    sync.Mutex
	drawn map[string]string // word and colour -> data URL
}

func newIconSet(dir string) *iconSet {
	if strings.HasPrefix(dir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, dir[2:])
		}
	}
	return &iconSet{dir: dir, drawn: map[string]string{}}
}

// of is the icon for a status word in a colour given as #rrggbb, or white
// for an empty one, as a data URL an image layer takes. A word with no icon
// has none.
func (s *iconSet) of(word, colour string) string {
	if word == "?" {
		word = "unknown"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := word + colour
	if url, ok := s.drawn[key]; ok {
		return url
	}
	url := ""
	if raw := s.source(word); raw != nil {
		if out, err := drawIcon(raw, colour); err == nil {
			url = "data:image/png;base64," + base64.StdEncoding.EncodeToString(out)
		}
	}
	s.drawn[key] = url
	return url
}

func (s *iconSet) source(word string) []byte {
	if s.dir != "" {
		raw, _ := os.ReadFile(filepath.Join(s.dir, word+".png"))
		return raw
	}
	raw, _ := iconFiles.ReadFile("icons/" + word + ".png")
	return raw
}

// drawIcon crops, centres, scales and colours an icon.
func drawIcon(raw []byte, colour string) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	ink := color.NRGBA{255, 255, 255, 255}
	if rgb, err := strconv.ParseUint(strings.TrimPrefix(colour, "#"), 16, 32); err == nil {
		ink = color.NRGBA{uint8(rgb >> 16), uint8(rgb >> 8), uint8(rgb), 255}
	}

	// Which pixels are ink, and how strongly.
	b := src.Bounds()
	alpha := func(x, y int) (a uint8, light bool) {
		c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
		lum := (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000
		return c.A, lum >= 128
	}
	anyLight := false
	for y := b.Min.Y; y < b.Max.Y && !anyLight; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if a, light := alpha(x, y); a > 0 && light {
				anyLight = true
				break
			}
		}
	}
	isInk := func(x, y int) uint8 {
		a, light := alpha(x, y)
		if anyLight && !light {
			return 0
		}
		return a
	}

	// What the drawing covers.
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X-1, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if isInk(x, y) > 0 {
				minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			}
		}
	}
	if maxX < minX {
		return nil, os.ErrNotExist // nothing drawn
	}
	w, h := maxX-minX+1, maxY-minY+1
	side := max(w, h)
	scale := max(1, iconSize/side)
	if side*scale > iconSize { // already bigger than a key wants: keep its size
		scale = 1
	}
	out := image.NewNRGBA(image.Rect(0, 0, side*scale, side*scale))
	offX, offY := (side-w)/2, (side-h)/2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := isInk(minX+x, minY+y)
			if a == 0 {
				continue
			}
			c := ink
			c.A = a
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					out.SetNRGBA((offX+x)*scale+dx, (offY+y)*scale+dy, c)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
