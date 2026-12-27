// Package printfont embeds the same static, locally licensed faces as the
// original application. No font CDN or operating-system font is required for
// the supported document scripts.
package printfont

import (
	"embed"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
)

//go:embed fonts
var assets embed.FS

type faceDef struct {
	family, variable, directory, prefix, fallback, unicodeRange string
	weights                                                     []int
	serif                                                       bool
}

var (
	regular = []int{400, 500, 600, 700}
	script  = []int{400, 500, 600}
	suffix  = map[int]string{400: "Regular", 500: "Medium", 600: "SemiBold", 700: "Bold", 800: "ExtraBold"}
	faces   = []faceDef{
		{family: "Newsreader", variable: "newsreader", directory: "newsreader", prefix: "Newsreader-", weights: regular, fallback: "Georgia,serif", serif: true},
		{family: "EB Garamond", variable: "eb-garamond", directory: "eb-garamond", prefix: "EBGaramond-", weights: regular, fallback: "Garamond,Georgia,serif", serif: true},
		{family: "Source Serif 4", variable: "source-serif", directory: "source-serif-4", prefix: "SourceSerif4-", weights: regular, fallback: "Georgia,serif", serif: true},
		{family: "Lora", variable: "lora", directory: "lora", prefix: "Lora-", weights: regular, fallback: "Georgia,serif", serif: true},
		{family: "Libre Caslon Text", variable: "libre-caslon", directory: "libre-caslon-text", prefix: "LibreCaslonText-", weights: regular, fallback: "Georgia,serif", serif: true},
		{family: "Playfair Display", variable: "playfair", directory: "playfair-display", prefix: "PlayfairDisplay-", weights: regular, fallback: "Georgia,serif", serif: true},
		{family: "Fraunces", variable: "fraunces", directory: "fraunces", prefix: "Fraunces-", weights: regular, fallback: "Georgia,serif", serif: true},
		{family: "Geist", variable: "geist", directory: "geist", prefix: "Geist-", weights: regular, fallback: "Helvetica,Arial,sans-serif"},
		{family: "IBM Plex Sans", variable: "plex-sans", directory: "ibm-plex-sans", prefix: "IBMPlexSans-", weights: regular, fallback: "Helvetica,Arial,sans-serif"},
		{family: "Inter", variable: "inter", directory: "inter", prefix: "Inter-", weights: []int{400, 500, 600, 700, 800}, fallback: "Helvetica,Arial,sans-serif"},
		{family: "Manrope", variable: "manrope", directory: "manrope", prefix: "Manrope-", weights: regular, fallback: "Helvetica,Arial,sans-serif"},
		{family: "Work Sans", variable: "work-sans", directory: "work-sans", prefix: "WorkSans-", weights: regular, fallback: "Helvetica,Arial,sans-serif"},
		{family: "Space Grotesk", variable: "space-grotesk", directory: "space-grotesk", prefix: "SpaceGrotesk-", weights: regular, fallback: "Helvetica,Arial,sans-serif"},
		{family: "Jost", variable: "jost", directory: "jost", prefix: "Jost-", weights: []int{400, 500, 600, 700, 800}, fallback: "Helvetica,Arial,sans-serif"},
		{family: "Archivo Expanded", variable: "archivo-wide", directory: "archivo", prefix: "ArchivoExpanded-", weights: []int{400, 500, 600, 700, 800}, fallback: "Helvetica,Arial,sans-serif"},
		{family: "IBM Plex Mono", variable: "plex-mono", directory: "ibm-plex-mono", prefix: "IBMPlexMono-", weights: script, fallback: "ui-monospace,monospace"},
		{family: "JetBrains Mono", variable: "jetbrains-mono", directory: "jetbrains-mono", prefix: "JetBrainsMono-", weights: regular, fallback: "ui-monospace,monospace"},
		{family: "IBM Plex Sans Arabic", variable: "plex-sans-arabic", directory: "ibm-plex-sans-arabic", prefix: "IBMPlexSansArabic-", weights: script, unicodeRange: "U+0600-06FF,U+0750-077F,U+0870-08FF,U+FB50-FDFF,U+FE70-FEFF,U+200C-200F"},
		{family: "IBM Plex Sans Devanagari", variable: "plex-sans-devanagari", directory: "ibm-plex-sans-devanagari", prefix: "IBMPlexSansDevanagari-", weights: script, unicodeRange: "U+0900-097F,U+1CD0-1CFF,U+A8E0-A8FF,U+200C-200D,U+20B9,U+25CC"},
		{family: "IBM Plex Sans JP", variable: "plex-sans-jp", directory: "ibm-plex-sans-jp", prefix: "IBMPlexSansJP-", weights: script, unicodeRange: "U+3000-303F,U+3400-4DBF,U+4E00-9FFF,U+F900-FAFF,U+FF00-FFEF,U+3040-30FF,U+31F0-31FF"},
		{family: "IBM Plex Sans KR", variable: "plex-sans-kr", directory: "ibm-plex-sans-kr", prefix: "IBMPlexSansKR-", weights: script, unicodeRange: "U+1100-11FF,U+3000-303F,U+3130-318F,U+A960-A97F,U+AC00-D7AF,U+D7B0-D7FF,U+FF00-FFEF"},
		{family: "Noto Sans SC", variable: "noto-sans-sc", directory: "noto-sans-sc", prefix: "NotoSansSC-", weights: []int{400, 600}, unicodeRange: "U+3000-303F,U+3400-4DBF,U+4E00-9FFF,U+F900-FAFF,U+FF00-FFEF"},
		{family: "Caveat", variable: "caveat", directory: "caveat", prefix: "Caveat-", weights: []int{500}, fallback: "cursive"},
	}
)

// Serif reports whether a bundled theme uses the Greek serif fallback.
func Serif(id string) bool {
	for _, face := range faces {
		if fontVariables[id] != "" && fontVariables[id] == "--typeface-"+face.variable {
			return face.serif
		}
	}
	return false
}

// Family gives a topic font the bundled complex-script and Greek fallbacks.
func Family(id string) (string, bool) {
	for _, face := range faces {
		if "--typeface-"+face.variable == fontVariables[id] {
			greek := "greek-sans"
			if face.serif {
				greek = "greek-serif"
			}
			return fmt.Sprintf("var(--script-fonts),var(--typeface-%s),var(%s)", greek, fontVariables[id]), true
		}
	}
	return "", false
}

var fontVariables = map[string]string{
	"NEWSREADER": "--typeface-newsreader", "GARAMOND": "--typeface-eb-garamond", "SOURCE_SERIF": "--typeface-source-serif",
	"LORA": "--typeface-lora", "LIBRE_CASLON": "--typeface-libre-caslon", "PLAYFAIR": "--typeface-playfair",
	"FRAUNCES": "--typeface-fraunces", "GEIST": "--typeface-geist", "PLEX_SANS": "--typeface-plex-sans",
	"INTER": "--typeface-inter", "MANROPE": "--typeface-manrope", "WORK_SANS": "--typeface-work-sans",
	"SPACE_GROTESK": "--typeface-space-grotesk", "JOST": "--typeface-jost", "ARCHIVO_WIDE": "--typeface-archivo-wide",
	"PLEX_MONO": "--typeface-plex-mono", "JETBRAINS_MONO": "--typeface-jetbrains-mono",
}

// FontVariables is compatible with src/fonts and document_print.css.
var FontVariables = map[string]string{
	"PLEX_SANS_ARABIC": "--typeface-plex-sans-arabic", "PLEX_SANS_DEVANAGARI": "--typeface-plex-sans-devanagari",
	"PLEX_SANS_JP": "--typeface-plex-sans-jp", "PLEX_SANS_KR": "--typeface-plex-sans-kr", "NOTO_SANS_SC": "--typeface-noto-sans-sc",
}

var (
	cssOnce sync.Once
	cssText string
	cssErr  error
)

// CSS returns the read-only @font-face and custom-property stylesheet.
func CSS() (string, error) {
	cssOnce.Do(func() {
		var out strings.Builder
		out.Grow(16 << 20)
		writeFace := func(family, path string, weight int, style, unicodeRange string) error {
			data, err := assets.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&out, "@font-face{font-family:'Vitae %s';font-style:%s;font-weight:%d;font-display:block;src:url(data:font/woff2;base64,%s) format('woff2');", family, style, weight, base64.StdEncoding.EncodeToString(data))
			if unicodeRange != "" {
				fmt.Fprintf(&out, "unicode-range:%s;", unicodeRange)
			}
			out.WriteByte('}')
			return nil
		}
		for _, face := range faces {
			for _, weight := range face.weights {
				path := fmt.Sprintf("fonts/%s/%s%s.woff2", face.directory, face.prefix, suffix[weight])
				if err := writeFace(face.family, path, weight, "normal", face.unicodeRange); err != nil {
					cssErr = err
					return
				}
			}
		}
		for _, weight := range regular {
			for _, style := range []string{"Italic", "MediumItalic", "SemiBoldItalic", "BoldItalic"} {
				if (weight == 400 && style == "Italic") || (weight == 500 && style == "MediumItalic") ||
					(weight == 600 && style == "SemiBoldItalic") || (weight == 700 && style == "BoldItalic") {
					if err := writeFace("Newsreader", fmt.Sprintf("fonts/newsreader/Newsreader-%s.woff2", style), weight, "italic", ""); err != nil {
						cssErr = err
						return
					}
				}
			}
		}
		for _, greek := range []faceDef{
			{family: "Greek Serif", variable: "greek-serif", directory: "eb-garamond", prefix: "EBGaramond-", weights: regular, unicodeRange: "U+0370-03FF,U+1F00-1FFF"},
			{family: "Greek Sans", variable: "greek-sans", directory: "ibm-plex-sans", prefix: "IBMPlexSans-", weights: regular, unicodeRange: "U+0370-03FF,U+1F00-1FFF"},
		} {
			for _, weight := range greek.weights {
				if err := writeFace(greek.family, fmt.Sprintf("fonts/%s/%s%s.woff2", greek.directory, greek.prefix, suffix[weight]), weight, "normal", greek.unicodeRange); err != nil {
					cssErr = err
					return
				}
			}
		}
		out.WriteString(":root{")
		for _, face := range faces {
			fmt.Fprintf(&out, "--typeface-%s:'Vitae %s'", face.variable, face.family)
			if face.fallback != "" {
				out.WriteByte(',')
				out.WriteString(face.fallback)
			}
			out.WriteByte(';')
		}
		out.WriteString("--typeface-greek-serif:'Vitae Greek Serif';--typeface-greek-sans:'Vitae Greek Sans';}")
		cssText = out.String()
	})
	return cssText, cssErr
}
