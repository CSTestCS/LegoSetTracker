package main

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Dims is a part's size as parsed from its catalogue name. The catalogue has no
// structured dimensions, but names follow a strict "W x L x H" convention.
//
// W is always the smaller footprint side and L the larger one, so "4 x 2" and
// "2 x 4" are the same size. Zero means unknown. Studs unless MM is set.
type Dims struct {
	W, L, H  float64
	ImpliedH bool // H follows from the part type (brick = 1, plate/tile = 1/3)
	MM       bool
}

const numPat = `\d+\s+\d+/\d+|\d+-\d+/\d+|\d+/\d+|\d+\.\d+|\d+`

var (
	reDims = regexp.MustCompile(`(?i)(` + numPat + `)\s*(?:mm)?\s*(?:D\.)?\s*[x×]\s*(` + numPat + `)(?:\s*(?:mm)?\s*[x×]\s*(` + numPat + `))?(\s*mm)?`)
	reLenL = regexp.MustCompile(`(?i)\b(\d+(?:\.\d+)?)L\b`)
	reAxle = regexp.MustCompile(`^Technic Axle (\d+(?:\.\d+)?)\b`)
)

func parseNum(s string) float64 {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " -"); i > 0 {
		return parseNum(s[:i]) + parseNum(s[i+1:])
	}
	if a, b, ok := strings.Cut(s, "/"); ok {
		n, _ := strconv.ParseFloat(a, 64)
		d, _ := strconv.ParseFloat(b, 64)
		if d == 0 {
			return 0
		}
		return n / d
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

const catWheels = 29

func parseDims(name string, cat int) Dims {
	if strings.HasPrefix(name, "Sticker") {
		return Dims{}
	}
	if m := reDims.FindStringSubmatchIndex(name); m != nil && !insideQuotes(name, m[0]) {
		grp := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return name[m[2*i]:m[2*i+1]]
		}
		a, b := parseNum(grp(1)), parseNum(grp(2))
		d := Dims{W: math.Min(a, b), L: math.Max(a, b)}
		d.MM = strings.Contains(strings.ToLower(name[m[0]:m[1]]), "mm") ||
			(cat == catWheels && (strings.HasPrefix(name, "Tyre") || strings.HasPrefix(name, "Wheel")) && d.L > 8)
		if h := grp(3); h != "" {
			d.H = parseNum(h)
		} else if !d.MM {
			switch strings.SplitN(name, " ", 2)[0] {
			case "Brick":
				d.H, d.ImpliedH = 1, true
			case "Plate", "Tile":
				d.H, d.ImpliedH = 1.0/3, true
			}
		}
		if d.L > 0 {
			return d
		}
	}
	if m := reAxle.FindStringSubmatch(name); m != nil {
		return Dims{L: parseNum(m[1])}
	}
	if m := reLenL.FindStringSubmatchIndex(name); m != nil && !insideQuotes(name, m[0]) {
		return Dims{L: parseNum(name[m[2]:m[3]])}
	}
	return Dims{}
}

// insideQuotes stops a print such as "with '2 x 4' Print" being read as a size.
func insideQuotes(s string, pos int) bool {
	open := false
	for i := 0; i < pos; i++ {
		if s[i] != '\'' {
			continue
		}
		if !open && (i == 0 || s[i-1] == ' ' || s[i-1] == '(') {
			open = true
		} else if open && (i+1 == len(s) || strings.IndexByte(" ,)", s[i+1]) >= 0) {
			open = false
		}
	}
	return open
}

// sortKey orders parts by footprint and then by height.
func (d Dims) sortKey() float64 {
	if d.L == 0 {
		return -1
	}
	w, l, h := d.W, d.L, d.H
	if d.MM {
		w, l, h = w/8, l/8, h/8
	}
	if w == 0 {
		w = 0.5 // axles, bars and hoses are thinner than a stud
	}
	return w*l*1000 + h
}

func fmtNum(f float64) string {
	whole := math.Floor(f + 1e-6)
	frac := f - whole
	if frac < 0.005 {
		return strconv.Itoa(int(whole))
	}
	for _, den := range []float64{2, 3, 4, 5, 6, 8} {
		n := math.Round(frac * den)
		if math.Abs(frac-n/den) < 0.002 {
			fr := strconv.Itoa(int(n)) + "/" + strconv.Itoa(int(den))
			if whole == 0 {
				return fr
			}
			return strconv.Itoa(int(whole)) + " " + fr
		}
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func (d Dims) String() string {
	if d.L == 0 {
		return ""
	}
	s := ""
	if d.W > 0 {
		s = fmtNum(d.W) + " × "
	}
	s += fmtNum(d.L)
	if d.H > 0 && !d.ImpliedH {
		s += " × " + fmtNum(d.H)
	}
	if d.MM {
		return s + " mm"
	}
	if d.W == 0 {
		return s + " long"
	}
	return s
}

// SizeQuery is a size typed by the user: "2x4", "4 x 2 x 1/3", "2x*", "30x14mm".
// A negative value is a wildcard.
type SizeQuery struct {
	A, B, H float64
	MM      bool
}

const sizeTok = `(?:` + numPat + `|\*|\?)`

var reSizeQ = regexp.MustCompile(`(?i)(?:^|\s)(` + sizeTok + `)\s*(?:mm\s*)?[x×]\s*(` + sizeTok + `)(?:\s*(?:mm\s*)?[x×]\s*(` + sizeTok + `))?\s*(mm)?(?:\s|$)`)

// extractSize pulls a size out of free text and returns the remaining words.
func extractSize(q string) (*SizeQuery, string) {
	m := reSizeQ.FindStringSubmatchIndex(q)
	if m == nil {
		return nil, q
	}
	val := func(i int) float64 {
		if m[2*i] < 0 {
			return -1
		}
		s := q[m[2*i]:m[2*i+1]]
		if s == "*" || s == "?" {
			return -1
		}
		return parseNum(s)
	}
	sq := &SizeQuery{A: val(1), B: val(2), H: val(3), MM: strings.Contains(strings.ToLower(q[m[0]:m[1]]), "mm")}
	return sq, strings.TrimSpace(q[:m[0]] + " " + q[m[1]:])
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.02 }

func (s *SizeQuery) match(d Dims) bool {
	if d.L == 0 || d.W == 0 || (s.MM && !d.MM) {
		return false
	}
	ok := func(q, v float64) bool { return q < 0 || near(q, v) }
	if !(ok(s.A, d.W) && ok(s.B, d.L) || ok(s.A, d.L) && ok(s.B, d.W)) {
		return false
	}
	return ok(s.H, d.H)
}
