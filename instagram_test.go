package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The structure of a real Instagram HTML export (2026), with made-up content.
func TestInstagramHTMLExport(t *testing.T) {
	dir := t.TempDir()
	head := `<html><head><meta charset="UTF-8" /><base href="../../" /></head><body class="_5vb_ _2yq _a7o5"><div class="_li"><div class="_as_0"><img src="files/Instagram-Logo.png" /></div><div class="_a705"><header class="_as-_ _a70a"><div class="_a70d"><h1>%TITLE%</h1></div></header><main class="_a706">`
	tail := `</main></div></div></body></html>`
	row := func(k, v string) string {
		return `<tr><td colspan="2" class="_2pin _a6_q"><div class="_a6-q">` + k + `</div><div><div class="_a6-q">` + v + `</div></div></td></tr>`
	}
	post := func(caption, src, date, rows string) string {
		h2 := ""
		if caption != "" {
			h2 = `<h2 class="_3-95 _2pim _a6-h _a6-i">` + caption + `</h2>`
		}
		return `<div class="pam _3-95 _2ph- _a6-g uiBoxWhite noborder">` + h2 + `<div class="_3-95 _a6-p"><a href="` + src + `"><img src="` + src + `" class="_a6_o _3-96" /></a><table>` + rows + `</table></div><div class="_3-94 _a6-o">` + date + `</div></div>`
	}
	posts := strings.Replace(head, "%TITLE%", "Publications", 1) +
		post("Coucher de soleil à Percé", "media/posts/201907/1001.jpg", "jul 20, 2019 9:00 du matin",
			row("Date de prise de vue", "2019:07:14 19:30:00")+row("Latitude", "48.5245")+row("Longitude", "-64.2131")+row("Logiciels", "HDR+ 1.0")) +
		post("", "media/posts/1002.webp", "avr 03, 2025 4:36 du soir", "") +
		tail
	// posts.html nests the items and repeats the media of posts_1.html
	nested := strings.Replace(head, "%TITLE%", "Publications", 1) +
		`<div class="pam _3-95 _2ph- _a6-g uiBoxWhite noborder"><div class="_3-95 _a6-p"><div class="pam _3-95 _2ph- _a6-g uiBoxWhite noborder"><div class="_a6-p"><table><tr><td class="_a6_q">Contenu multimédia</td><td class="_2piu _a6_r"><a href="media/posts/1003.mp4"><video src="media/posts/1003.mp4"></video></a></td></tr></table></div></div></div><div class="_3-94 _a6-o">déc 25, 2012 6:05 du soir</div></div>` +
		tail
	conv := "your_instagram_activity/messages/inbox/sam_123/"
	msgs := strings.Replace(head, "%TITLE%", "Sam", 1) +
		`<div class="pam _3-95 _2ph- _a6-g uiBoxWhite noborder"><h2 class="_3-95 _2pim _a6-h _a6-i">Sam</h2><div class="_3-95 _a6-p"><div><img src="` + conv + `photos/2001.jpg" /><img src="https://example.invalid/remote.jpg" /></div></div><div class="_3-94 _a6-o">jan 05, 2021 12:10 du matin</div></div>` +
		tail
	p := filepath.Join(dir, "instagram-test.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for n, c := range map[string]string{
		"start_here.html":                            "<html></html>",
		"files/Instagram-Logo.png":                   "logo",
		"your_instagram_activity/media/posts_1.html": posts,
		"your_instagram_activity/media/posts.html":   nested,
		conv + "message_1.html":                      msgs,
		"media/posts/201907/1001.jpg":                "jpeg-1001",
		"media/posts/1002.webp":                      "webp-1002",
		"media/posts/1003.mp4":                       "mp4-1003",
		conv + "photos/2001.jpg":                     "jpeg-2001",
	} {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	zw.Close()
	f.Close()

	o := FBOptions{Instagram: true, Messenger: true, MessengerAlbums: true}
	out := filepath.Join(dir, "out")
	rep, err := prepareFacebook(context.Background(), []string{p}, out, o, nil, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Media != 4 || rep.WithDate != 4 || rep.Messenger != 1 || rep.Skipped != 1 || rep.Unmatched != 0 {
		t.Fatalf("report %+v", rep)
	}
	read := func(rel string) sidecar {
		var sc sidecar
		b, err := os.ReadFile(filepath.Join(out, rel+".json"))
		if err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(b, &sc)
		return sc
	}
	sc := read("2019/1001.jpg")
	if !sc.DateTaken.Equal(time.Date(2019, 7, 14, 19, 30, 0, 0, time.Local)) || sc.Latitude != 48.5245 || sc.Description != "Coucher de soleil à Percé" {
		t.Fatalf("1001: %+v", sc)
	}
	if !strings.Contains(sc.Software, "Instagram") {
		t.Fatalf("software %q", sc.Software)
	}
	if sc := read("2025/1002.webp"); !sc.DateTaken.Equal(time.Date(2025, 4, 3, 16, 36, 0, 0, time.Local)) || sc.Description != "" {
		t.Fatalf("1002: %+v", sc)
	}
	if sc := read("2012/1003.mp4"); !sc.DateTaken.Equal(time.Date(2012, 12, 25, 18, 5, 0, 0, time.Local)) || sc.Description != "" {
		t.Fatalf("1003: %+v", sc)
	}
	sc = read("messenger-2021/2001.jpg")
	if !sc.DateTaken.Equal(time.Date(2021, 1, 5, 0, 10, 0, 0, time.Local)) || len(sc.Albums) != 1 || sc.Albums[0].Title != "Instagram – Sam" || !strings.Contains(sc.Description, "(Instagram)") {
		t.Fatalf("2001: %+v", sc)
	}
}
