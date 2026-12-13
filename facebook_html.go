package main

// Facebook exports in HTML format.
//
// Every page lists items as <section class="_a6-g">: a Messenger message
// (sender in <h2>), a photo of an album (album name in the page's <h1>) or
// a post. The photos and videos are <img src> / <video src> relative to the
// export root, and the date is the text of <div class="_a72d"> in the
// section's footer, written in the language of the account:
//
//	sep 03, 2018 1:49:58 du matin      (French)
//	Sep 03, 2018 1:49:58 AM            (English)
//
// Album photos may also have a details table: "Prise" / "Taken" (when the
// photo was taken), "Latitude", "Longitude".
//
// Instagram exports come from the same Meta tool, with three differences:
// items are <div class="_a6-g"> (nested in posts.html), the date is in
// <div class="_a6-o">, the caption is the section's <h2>, and the details
// table gives the EXIF date as "Date de prise de vue : 2025:04:03 23:45:17".

import (
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func hasClass(n *html.Node, c string) bool {
	for _, a := range n.Attr {
		if a.Key == "class" {
			for _, x := range strings.Fields(a.Val) {
				if x == c {
					return true
				}
			}
		}
	}
	return false
}

func attr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k {
			return a.Val
		}
	}
	return ""
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var f func(*html.Node)
	f = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			f(c)
		}
	}
	f(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

// find returns the first node under n (n included) accepted by ok.
func find(n *html.Node, ok func(*html.Node) bool) *html.Node {
	if ok(n) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if r := find(c, ok); r != nil {
			return r
		}
	}
	return nil
}

func findAll(n *html.Node, ok func(*html.Node) bool, out *[]*html.Node) {
	if ok(n) {
		*out = append(*out, n)
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		findAll(c, ok, out)
	}
}

// --- dates -------------------------------------------------------------------

var fbMonths = map[string]time.Month{
	"jan": 1, "janv": 1, "janvier": 1, "january": 1,
	"feb": 2, "fev": 2, "fevr": 2, "fevrier": 2, "february": 2,
	"mar": 3, "mars": 3, "march": 3,
	"apr": 4, "avr": 4, "avril": 4, "april": 4,
	"may": 5, "mai": 5,
	"jun": 6, "juin": 6, "june": 6,
	"jul": 7, "juil": 7, "juillet": 7, "july": 7,
	"aug": 8, "aou": 8, "aout": 8, "august": 8,
	"sep": 9, "sept": 9, "septembre": 9, "september": 9,
	"oct": 10, "octobre": 10, "october": 10,
	"nov": 11, "novembre": 11, "november": 11,
	"dec": 12, "decembre": 12, "december": 12,
}

var unaccent = strings.NewReplacer("é", "e", "è", "e", "ê", "e", "û", "u", "ù", "u", "à", "a", "â", "a", "É", "e", "Û", "u")

// "sep 03, 2018 1:49:58 du matin", "Sep 3, 2018 1:49:58 PM",
// "3 sept. 2018 13:49:58", "3 septembre 2018 à 13:49"
var (
	fbDateMDY = regexp.MustCompile(`^([a-z]+)\.? (\d{1,2}), (\d{4}),? (\d{1,2}):(\d{2})(?::(\d{2}))? ?(.*)$`)
	fbDateDMY = regexp.MustCompile(`^(\d{1,2}) ([a-z]+)\.? (\d{4}),?(?: a)? (\d{1,2})[:h ]+(\d{2})(?::(\d{2}))? ?(.*)$`)
)

// parseFBDate reads a date of an HTML export, in local time (the export is
// written in the time zone of the account). Zero time if not a date.
func parseFBDate(s string) time.Time {
	s = strings.ToLower(unaccent.Replace(strings.Join(strings.Fields(s), " ")))
	var mon, day, year, hh, mm, ss, suffix string
	if m := fbDateMDY.FindStringSubmatch(s); m != nil {
		mon, day, year, hh, mm, ss, suffix = m[1], m[2], m[3], m[4], m[5], m[6], m[7]
	} else if m := fbDateDMY.FindStringSubmatch(s); m != nil {
		day, mon, year, hh, mm, ss, suffix = m[1], m[2], m[3], m[4], m[5], m[6], m[7]
	} else {
		return time.Time{}
	}
	month, ok := fbMonths[mon]
	if !ok {
		return time.Time{}
	}
	d, _ := strconv.Atoi(day)
	y, _ := strconv.Atoi(year)
	h, _ := strconv.Atoi(hh)
	mi, _ := strconv.Atoi(mm)
	se, _ := strconv.Atoi(ss)
	suffix = strings.TrimSpace(suffix)
	switch {
	case suffix == "am" || suffix == "a.m." || strings.Contains(suffix, "matin") || strings.Contains(suffix, "nuit"):
		if h == 12 {
			h = 0
		}
	case suffix == "pm" || suffix == "p.m." || strings.Contains(suffix, "soir") || strings.Contains(suffix, "apres-midi"):
		if h < 12 {
			h += 12
		}
	}
	if d < 1 || d > 31 || h > 23 || mi > 59 || se > 59 || y < 1990 || y > 2100 {
		return time.Time{}
	}
	return time.Date(y, month, d, h, mi, se, 0, time.Local)
}

// parseExifDate reads "2025:04:03 23:45:17" (EXIF, no time zone: local).
func parseExifDate(s string) time.Time {
	t, err := time.ParseInLocation("2006:01:02 15:04:05", strings.TrimSpace(s), time.Local)
	if err != nil || t.Year() < 1990 || t.Year() > 2100 {
		return time.Time{}
	}
	return t
}

// parseAnyDate accepts the dates of an HTML page and EXIF dates.
func parseAnyDate(s string) time.Time {
	if t := parseFBDate(s); !t.IsZero() {
		return t
	}
	return parseExifDate(s)
}

func parseCoord(s string) (float64, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil && f >= -180 && f <= 180 && f != 0
}

// --- pages ---------------------------------------------------------------------

// details reads the label / value pairs of a section's details table.
func details(sec *html.Node) map[string]string {
	out := map[string]string{}
	var cells []*html.Node
	findAll(sec, func(n *html.Node) bool { return n.DataAtom == atom.Td }, &cells)
	for _, td := range cells {
		var q []*html.Node
		findAll(td, func(n *html.Node) bool { return n.DataAtom == atom.Div && hasClass(n, "_a6-q") }, &q)
		if len(q) >= 2 {
			k := strings.ToLower(strings.TrimRight(strings.TrimSpace(textOf(q[0])), " :"))
			out[k] = textOf(q[1])
		}
	}
	return out
}

func (r *fbReader) readHTML(e *fbEntry, rd io.Reader) {
	doc, err := html.Parse(rd)
	if err != nil {
		return
	}
	p := "/" + strings.ToLower(e.path)
	messenger := strings.Contains(p, "/messages/")
	album := strings.Contains(p, "/album/")
	instagram := strings.Contains(p, "/your_instagram_activity/")

	var title string
	if h1 := find(doc, func(n *html.Node) bool { return n.DataAtom == atom.H1 }); h1 != nil {
		title = textOf(h1)
	}
	var secs []*html.Node
	findAll(doc, func(n *html.Node) bool {
		return (n.DataAtom == atom.Section || n.DataAtom == atom.Div) && hasClass(n, "_a6-g")
	}, &secs)
	for _, sec := range secs {
		var srcs []string
		var nodes []*html.Node
		findAll(sec, func(n *html.Node) bool {
			return n.DataAtom == atom.Img || n.DataAtom == atom.Video || n.DataAtom == atom.Source
		}, &nodes)
		for _, n := range nodes {
			if s := attr(n, "src"); s != "" && !strings.Contains(s, "://") && isFBMedia(s) {
				srcs = append(srcs, s)
			}
		}
		if len(srcs) == 0 {
			continue
		}

		var when time.Time
		if f := find(sec, func(n *html.Node) bool { return n.DataAtom == atom.Div && hasClass(n, "_a72d") }); f != nil {
			when = parseFBDate(textOf(f))
		} else {
			// Instagram: the footer of the item, the last one if nested.
			var foot []*html.Node
			findAll(sec, func(n *html.Node) bool { return n.DataAtom == atom.Div && hasClass(n, "_a6-o") }, &foot)
			for i := len(foot) - 1; i >= 0 && when.IsZero(); i-- {
				when = parseFBDate(textOf(foot[i]))
			}
		}
		m := fbMeta{}
		if !when.IsZero() {
			m.context = when.Unix()
		}
		d := details(sec)
		for _, k := range []string{"prise", "taken", "prise le", "date de prise de vue", "date taken", "date/time original", "date"} {
			if t := parseAnyDate(d[k]); !t.IsZero() {
				m.taken = t.Unix()
				break
			}
		}
		la, ok1 := parseCoord(d["latitude"])
		lo, ok2 := parseCoord(d["longitude"])
		if ok1 && ok2 {
			m.lat, m.lon = la, lo
		}
		switch {
		case instagram && !messenger:
			if h := find(sec, func(n *html.Node) bool { return n.DataAtom == atom.H2 }); h != nil {
				m.description = textOf(h)
			}
		case instagram:
		default:
			if c := find(sec, func(n *html.Node) bool { return n.DataAtom == atom.Div && hasClass(n, "_3-95") }); c != nil {
				m.description = textOf(c)
			}
		}
		if album && title != "" {
			m.albums = []string{title}
		}
		if messenger {
			m.thread = title
			if h2 := find(sec, func(n *html.Node) bool { return n.DataAtom == atom.H2 }); h2 != nil {
				m.sender = textOf(h2)
			}
		}
		for _, s := range srcs {
			r.mediaMeta(s, m)
		}
	}
}

// mediaMeta merges what a page says about the media at uri.
func (r *fbReader) mediaMeta(uri string, n fbMeta) {
	e := r.x.lookup(uri)
	if e == nil {
		return
	}
	r.refs++
	m := r.metas[e]
	if m == nil {
		m = &fbMeta{}
		r.metas[e] = m
	}
	if n.taken > 0 && (m.taken == 0 || n.taken < m.taken) {
		m.taken = n.taken
	}
	if n.context > 0 && (m.context == 0 || n.context < m.context) {
		m.context = n.context
	}
	if m.lat == 0 && m.lon == 0 {
		m.lat, m.lon = n.lat, n.lon
	}
	if m.description == "" {
		m.description = n.description
	}
	for _, a := range n.albums {
		if !contains(m.albums, a) {
			m.albums = append(m.albums, a)
		}
	}
	if m.thread == "" && n.thread != "" {
		m.thread, m.sender = n.thread, n.sender
	}
}

func isHTMLPage(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".htm":
		return true
	}
	return false
}
