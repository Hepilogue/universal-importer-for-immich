package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Analysis of a real export, without copying anything:
// FB_REAL="/path/a.zip,/path/b.zip" go test -run TestRealExport -v
// Only prints counts, never names or contents.
func TestRealExport(t *testing.T) {
	src := os.Getenv("FB_REAL")
	if src == "" {
		t.Skip()
	}
	var sources []string
	for _, s := range strings.Split(src, ",") {
		if m, _ := filepath.Glob(s); len(m) > 0 {
			sources = append(sources, m...)
		}
	}
	start := time.Now()
	rep := FBReport{}
	o := FBOptions{Albums: true, Messenger: true, MessengerAlbums: true}
	x, jobs, need, err := scanFacebook(context.Background(), sources, o, &rep, func(int, int, string) {})
	if x != nil {
		defer x.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("lu en %s : %d pages HTML, %d JSON, %d doublons ignorés", time.Since(start).Round(time.Second), rep.HTMLFiles, rep.JSONFiles, rep.Duplicates)
	t.Logf("à envoyer : %d fichiers (%s) ; écartés : %d (gif, autocollants, audio, icônes…) ; sans page qui en parle : %d", len(jobs), humanBytes(need), rep.Skipped, rep.Unmatched)
	years := map[string]int{}
	var msg, taken, ctxOnly, none, gps, desc, inAlbum int
	threads, albums := map[string]bool{}, map[string]bool{}
	kinds := map[string]int{}
	for _, j := range jobs {
		m := j.m
		kinds[strings.ToLower(filepath.Ext(j.e.path))]++
		switch {
		case m.taken > 0:
			taken++
		case m.context > 0:
			ctxOnly++
		default:
			none++
		}
		if d := m.date(); !d.IsZero() {
			years[d.Format("2006")]++
		}
		if m.thread != "" {
			msg++
			threads[m.thread] = true
		}
		if m.lat != 0 {
			gps++
		}
		if m.description != "" {
			desc++
		}
		if len(m.albums) > 0 {
			inAlbum++
			for _, a := range m.albums {
				albums[a] = true
			}
		}
	}
	t.Logf("Messenger : %d fichiers, %d conversations ; albums Facebook : %d fichiers dans %d albums", msg, len(threads), inAlbum, len(albums))
	t.Logf("dates : %d « prise » (date de la photo), %d date du message ou de la publication, %d sans date ; GPS : %d ; légende : %d", taken, ctxOnly, none, gps, desc)
	var ys []string
	for y := range years {
		ys = append(ys, y)
	}
	sort.Strings(ys)
	var b strings.Builder
	for _, y := range ys {
		b.WriteString(y + ":" + itoa(years[y]) + " ")
	}
	t.Logf("par année : %s", b.String())
	t.Logf("types : %v", kinds)
	// where are the media no page talks about? (folders only, names hidden)
	un := map[string]int{}
	re := regexp.MustCompile(`/(inbox|e2ee_cutover|archived_threads|filtered_threads|message_requests)/[^/]+/`)
	for _, e := range x.entries {
		if isFBMedia(e.path) && !isFBJunk(e.path) {
			found := false
			for _, j := range jobs {
				if j.e == e {
					found = true
					break
				}
			}
			if !found {
				p := re.ReplaceAllString(path2dir(e.path), "/$1/<conv>/")
				un[p]++
			}
		}
	}
	for p, n := range un {
		if n >= 5 {
			t.Logf("non référencé : %5d  %s", n, p)
		}
	}
}

func path2dir(p string) string { return filepath.ToSlash(filepath.Dir(p)) + "/" }

func itoa(n int) string { return strconv.Itoa(n) }
