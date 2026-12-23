package main

import (
	"fmt"
	"regexp"
	"strings"
)

// Collectible minifigure packs have two numbers. The catalogue files them under
// LEGO's series number (8803-12); collectors and shops use BrickLink's (col03-12).
// Both count the figures in the same order, so only the series code differs.

// Licensed series. Numbered ones (col01, col02, …) come from the theme name, so
// future series work without a change here.
var seriesCodes = map[string]string{
	"8909":  "coltgb",    // Team GB
	"71004": "coltlm",    // The LEGO Movie
	"71005": "colsim",    // The Simpsons
	"71009": "colsim2",   // The Simpsons, series 2
	"71012": "coldis",    // Disney
	"71014": "coldfb",    // German football team
	"71017": "coltlbm",   // The LEGO Batman Movie
	"71019": "coltlnm",   // The LEGO Ninjago Movie
	"71020": "coltlbm2",  // The LEGO Batman Movie, series 2
	"71022": "colhp",     // Harry Potter
	"71023": "coltlm2",   // The LEGO Movie 2
	"71024": "coldis2",   // Disney, series 2
	"71026": "colsh",     // DC Super Heroes
	"71028": "colhp2",    // Harry Potter, series 2
	"71030": "collt",     // Looney Tunes
	"71031": "colmar",    // Marvel Studios
	"71033": "coltm",     // The Muppets
	"71038": "coldis100", // Disney 100
	"71039": "colmar2",   // Marvel Studios, series 2
	"71047": "coldnd",    // Dungeons & Dragons
	"71049": "colf1rc",   // Formula 1 cars
	"71050": "colspi",    // Spider-Verse
	"71053": "colshr",    // Shrek
}

var (
	reSeriesTheme = regexp.MustCompile(`^Series (\d+) Minifigures$`)
	// Everything filed under a series number that is not one figure's pack.
	reNotOnePack = regexp.MustCompile(`(?i)\b(random (bag|box)|all sets|sealed box|tower box)\b|- complete$|^[\d-]+$`)
	reColNum     = regexp.MustCompile(`^col0*(\d+)-0*(\d*)$`)
	reColOther   = regexp.MustCompile(`^(col[a-z]+\d*[a-z]*)-0*(\d*)$`)
)

// colNumber writes a typed BrickLink number the way BrickLink does: "COL3-012" -> "col03-12".
func colNumber(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if m := reColNum.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("col%02d-%s", atoi(m[1]), m[2])
	}
	if m := reColOther.FindStringSubmatch(s); m != nil {
		return m[1] + "-" + m[2]
	}
	return s
}

// loadCollectibles fills packs (col03-12 -> 8803-12) and altNum (the reverse).
// The series code alone (col03) lists the whole series, like a reused number.
func (c *Catalog) loadCollectibles() {
	c.packs, c.altNum, c.series = map[string]string{}, map[string]string{}, map[string]bool{}
	for _, num := range c.SetOrder {
		s := c.Sets[num]
		i := strings.LastIndexByte(num, '-')
		if i < 0 {
			continue
		}
		base, n := num[:i], num[i+1:]
		code := seriesCodes[base]
		if code == "" {
			m := reSeriesTheme.FindStringSubmatch(c.Themes[s.Theme][0])
			// Boxes and multipacks of a series have a number of their own.
			if m == nil || len(c.variants[strings.ToLower(base)]) < 10 {
				continue
			}
			code = fmt.Sprintf("col%02d", atoi(m[1]))
		}
		c.series[base] = true
		if n == "0" || reNotOnePack.MatchString(s.Name) {
			continue
		}
		if num == "71001-19" { // Mr. Gold: the catalogue has the complete series at 17
			n = "17"
		}
		alt := code + "-" + n
		c.packs[alt], c.altNum[num] = num, alt
		c.variants[code] = append(c.variants[code], num)
	}
}
