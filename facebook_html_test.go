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

func TestParseFBDate(t *testing.T) {
	loc := time.Local
	cases := map[string]time.Time{
		"sep 03, 2018 1:49:58 du matin":       time.Date(2018, 9, 3, 1, 49, 58, 0, loc),
		"aoû 23, 2014 8:15:03 du soir":        time.Date(2014, 8, 23, 20, 15, 3, 0, loc),
		"déc 31, 2019 12:05:00 du matin":      time.Date(2019, 12, 31, 0, 5, 0, 0, loc),
		"fév 01, 2020 12:30:00 du soir":       time.Date(2020, 2, 1, 12, 30, 0, 0, loc),
		"Jun 15, 2021 11:59:59 du soir":       time.Date(2021, 6, 15, 23, 59, 59, 0, loc),
		"Jul 4, 2022 9:00:00 AM":              time.Date(2022, 7, 4, 9, 0, 0, 0, loc),
		"Oct 9, 2010 12:00:00 PM":             time.Date(2010, 10, 9, 12, 0, 0, 0, loc),
		"3 sept. 2018 13:49:58":               time.Date(2018, 9, 3, 13, 49, 58, 0, loc),
		"3 septembre 2018 à 13:49":            time.Date(2018, 9, 3, 13, 49, 0, 0, loc),
		"  mai   7,  2016  10:01:02 du soir ": time.Date(2016, 5, 7, 22, 1, 2, 0, loc),
	}
	for in, want := range cases {
		if got := parseFBDate(in); !got.Equal(want) {
			t.Errorf("%q : %v, attendu %v", in, got, want)
		}
	}
	for _, bad := range []string{"", "Photo du groupe", "12.34.56.78", "foo 3, 2018 1:00:00", "sep 40, 2018 1:00:00 du matin"} {
		if got := parseFBDate(bad); !got.IsZero() {
			t.Errorf("%q : %v, attendu rien", bad, got)
		}
	}
}

const fbHTMLHead = `<html><head><meta http-equiv="Content-Type" content="text/html; charset=UTF-8" /><base href="../../../../" /><title>T</title></head><body><div class="_li"><div class="_a705"><header class="_as-_ _a709"><div class="_a70d"><h1>%TITLE%</h1><aside role="contentinfo" class="_aoaa">Généré par Alex le <time datetime="2026-12-12T06:43Z">Samedi 12 décembre 2026 à 01 h 43 UTC-05:00</time></aside></div></header><main class="_a706" role="main">`
const fbHTMLTail = `</main></div></div></body></html>`

func msgSection(sender, media, date string) string {
	tag := `<a target="_blank" href="` + media + `"><img src="` + media + `" class="_a6_o _3-96" /></a>`
	if strings.HasSuffix(media, ".mp4") {
		tag = `<video src="` + media + `" controls="1"></video>`
	}
	foot := ""
	if date != "" {
		foot = `<footer class="_3-94 _a6-o"><div class="_a72d">` + date + `</div></footer>`
	}
	return `<section class="_a6-g"><h2 class="_2ph_ _a6-h _a6-i">` + sender + `</h2><div class="_2ph_ _a6-p"><div><div></div><div>` + tag + `</div></div></div>` + foot + `</section>`
}

func TestFacebookHTMLExport(t *testing.T) {
	dir := t.TempDir()
	conv := "your_facebook_activity/messages/inbox/mariedupre_123/"
	album := "your_facebook_activity/posts/media/Vacances_456/"
	page1 := strings.Replace(fbHTMLHead, "%TITLE%", "Marie Dupré", 1) +
		`<section class="_a6-g"><h2 class="_2ph_ _a6-h _a6-i">Photo du groupe</h2><div class="_2ph_ _a6-p"><div><a href="your_facebook_activity/messages/photos/group.jpg"><img src="your_facebook_activity/messages/photos/group.jpg" /></a></div></div></section>` +
		msgSection("Marie Dupré", conv+"photos/111.jpg", "sep 03, 2018 1:49:58 du matin") +
		msgSection("Alex", conv+"videos/222.mp4", "aoû 23, 2014 8:15:03 du soir") +
		msgSection("Marie Dupré", conv+"gifs/333.gif", "aoû 23, 2014 8:16:00 du soir") +
		fbHTMLTail
	albumPage := strings.Replace(strings.Replace(fbHTMLHead, "%TITLE%", "Vacances été 2019", 1), `../../../../`, `../../../`, 1) +
		`<section class="_a6-g"><div class="_2ph_ _a6-p"><a href="` + album + `444.jpg"><img src="` + album + `444.jpg" class="_a6_o _3-96" /></a><div class="_3-95">Coucher de soleil à Percé</div><table><tr><td colspan="2" class="_2pin _a6_q"><div class="_a6-q">Prise</div><div><div class="_a6-q">Jul 14, 2019 7:30:00 du soir</div></div></td></tr><tr><td colspan="2"><div class="_a6-q">Latitude</div><div><div class="_a6-q">48,5245</div></div></td></tr><tr><td colspan="2"><div class="_a6-q">Longitude</div><div><div class="_a6-q">-64,2131</div></div></td></tr><tr><td colspan="2"><div class="_a6-q">Adresse IP de la source</div><div><div class="_a6-q">10.0.0.1</div></div></td></tr></table></div><footer class="_3-94 _a6-o"><a href="https://www.facebook.com/x"><div class="_a72d">Jul 20, 2019 9:00:00 du matin</div></a></footer></section>` +
		fbHTMLTail

	// two zips, the pages in one and the media in the other; the second zip given twice
	mk := func(name string, files map[string]string) string {
		p := filepath.Join(dir, name)
		f, _ := os.Create(p)
		zw := zip.NewWriter(f)
		for n, c := range files {
			w, _ := zw.Create(n)
			w.Write([]byte(c))
		}
		zw.Close()
		f.Close()
		return p
	}
	z1 := mk("fb-1.zip", map[string]string{
		conv + "message_1.html":                                        page1,
		"your_facebook_activity/posts/album/0.html":                    albumPage,
		"your_facebook_activity/comments_and_reactions/icons/like.png": "icon",
		"your_facebook_activity/messages/stickers_used/s.png":          "sticker",
	})
	z2 := mk("fb-2.zip", map[string]string{
		conv + "photos/111.jpg":                            "jpeg-111",
		conv + "videos/222.mp4":                            "mp4-222",
		conv + "gifs/333.gif":                              "gif",
		album + "444.jpg":                                  "jpeg-444",
		"your_facebook_activity/messages/photos/group.jpg": "group",
	})
	z2bis := filepath.Join(dir, "fb-2 (1).zip")
	b, _ := os.ReadFile(z2)
	os.WriteFile(z2bis, b, 0o644)

	out := filepath.Join(dir, "out")
	o := FBOptions{Albums: true, Messenger: true, MessengerAlbums: true}
	rep, err := prepareFacebook(context.Background(), []string{z1, z2, z2bis}, out, o, nil, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Media != 3 || rep.Messenger != 2 || rep.WithDate != 3 || rep.Duplicates != 5 || rep.Unmatched != 1 || rep.HTMLFiles != 2 {
		t.Fatalf("rapport inattendu : %+v", rep)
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
	p := read("messenger-2018/111.jpg")
	if !p.DateTaken.Equal(time.Date(2018, 9, 3, 1, 49, 58, 0, time.Local)) ||
		!strings.Contains(p.Description, "Envoyé par Marie Dupré") ||
		len(p.Albums) != 1 || p.Albums[0].Title != "Messenger – Marie Dupré" {
		t.Errorf("photo Messenger : %+v", p)
	}
	v := read("messenger-2014/222.mp4")
	if !v.DateTaken.Equal(time.Date(2014, 8, 23, 20, 15, 3, 0, time.Local)) || !strings.Contains(v.Description, "Envoyé par Alex dans « Marie Dupré »") {
		t.Errorf("vidéo Messenger : %+v", v)
	}
	a := read("2019/444.jpg")
	if !a.DateTaken.Equal(time.Date(2019, 7, 14, 19, 30, 0, 0, time.Local)) || a.Description != "Coucher de soleil à Percé" ||
		a.Latitude != 48.5245 || a.Longitude != -64.2131 || len(a.Albums) != 1 || a.Albums[0].Title != "Vacances été 2019" {
		t.Errorf("photo d'album : %+v", a)
	}
	if _, err := os.Stat(filepath.Join(out, "messenger-sans-date")); err == nil {
		t.Error("la photo du groupe, sans date, ne devait pas être copiée")
	}
}
