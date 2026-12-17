package main

import (
	"encoding/json"
	"reflect"
	"strings"

	"github.com/charmbracelet/glamour"
	gansi "github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
)

// terminalColours is glamour's dark style with each of its colours moved to
// the nearest of the terminal's own first eight, 1 to 8, so Markdown is drawn in my
// theme's colours rather than glamour's. Its body text and backgrounds take
// the terminal's defaults. A colour not listed goes the same way.
var terminalColours = map[string]string{
	// Greys: quotes, rules, comments, a list's bullets.
	"240": "8", "243": "8", "244": "8", "#676767": "8", "#777777": "8",
	// Headings and links.
	"39": "4", "63": "4", "#00AAFF": "4", "#7A7AE6": "4", "#6E6ED8": "4",
	"30": "6",
	"35": "2", "#00D787": "2", "#6EEFC0": "2", "#AFFFD7": "2",
	"228": "3", "#FFFF87": "3", "#E8E8A8": "3", "#FF875F": "3", "#C69669": "3",
	"212": "5", "#FF5FD2": "5", "#FF8EC7": "5", "#B083EA": "5",
	"203": "1", "#FD5B5B": "1", "#EF8080": "1", "#FF5F87": "1", "#F05B5B": "1",
}

// markdownStyle is how Markdown is drawn: in the terminal's colours at a
// terminal, and as plain text anywhere else. Code is highlighted by chroma,
// which takes colours as RGB and finds the nearest of the first eight itself.
func markdownStyle(tty bool) glamour.TermRendererOption {
	if !tty {
		return glamour.WithStandardStyle(styles.NoTTYStyle)
	}
	return func(r *glamour.TermRenderer) error {
		if err := glamour.WithStyles(terminalStyle())(r); err != nil {
			return err
		}
		return glamour.WithChromaFormatter("terminal8")(r)
	}
}

func terminalStyle() gansi.StyleConfig {
	// A copy, so glamour's own stays as it was.
	var cfg gansi.StyleConfig
	encoded, _ := json.Marshal(styles.DarkStyleConfig)
	_ = json.Unmarshal(encoded, &cfg)
	recolour(reflect.ValueOf(&cfg).Elem())
	yellow, blue := "3", "4"
	for _, h := range []*gansi.StyleBlock{&cfg.Heading, &cfg.H1, &cfg.H2, &cfg.H3, &cfg.H4, &cfg.H5, &cfg.H6} {
		h.Color = &yellow
	}
	cfg.Link.Color, cfg.LinkText.Color = &blue, &blue
	// A diff's lines in the terminal's own green and red: chroma would take
	// glamour's green for cyan.
	if cfg.CodeBlock.Chroma != nil {
		green, red := "#007f00", "#7f0000"
		cfg.CodeBlock.Chroma.GenericInserted.Color = &green
		cfg.CodeBlock.Chroma.GenericDeleted.Color = &red
	}
	return cfg
}

// recolour moves every colour in a style to the terminal's.
func recolour(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			recolour(v.Elem())
		}
	case reflect.Struct:
		t := v.Type()
		for i := range v.NumField() {
			f := v.Field(i)
			if strings.HasSuffix(t.Field(i).Name, "Color") && f.Type() == reflect.TypeOf((*string)(nil)) {
				if f.IsNil() {
					continue
				}
				if to, ok := terminalColours[strings.ToUpper(*f.Interface().(*string))]; ok && !strings.HasPrefix(t.Field(i).Name, "Background") {
					f.Set(reflect.ValueOf(&to))
				} else {
					f.Set(reflect.Zero(f.Type()))
				}
				continue
			}
			if t.Field(i).Name != "Chroma" {
				recolour(f)
			}
		}
	}
}
