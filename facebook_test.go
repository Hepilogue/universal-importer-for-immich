package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeZip(t *testing.T, file string, files map[string]string) {
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for n, c := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	zw.Close()
	f.Close()
}

// mojibake encodes s the way Facebook does: each UTF-8 byte as \u00XX.
func mojibake(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		b.WriteRune(rune(c))
	}
	return b.String()
}

func TestPrepareFacebook(t *testing.T) {
	dir := t.TempDir()
	if d := os.Getenv("FB_OUT"); d != "" {
		dir = d
	}
	album, _ := json.Marshal(map[string]any{
		"name": mojibake("Vacances été 2019"),
		"photos": []any{
			map[string]any{"uri": "your_facebook_activity/posts/media/Vacances_123/1_n.jpg", "creation_timestamp": 1565000000,
				"media_metadata": map[string]any{"photo_metadata": map[string]any{"exif_data": []any{
					map[string]any{"taken_timestamp": 1564000000, "latitude": 45.5, "longitude": 6.1}}}},
				"description": mojibake("Le lac, magnifique ☀️")},
		},
	})
	posts, _ := json.Marshal([]any{map[string]any{
		"timestamp": 1600000000,
		"data":      []any{map[string]any{"post": "Anniversaire de Léa"}},
		"attachments": []any{map[string]any{"data": []any{map[string]any{"media": map[string]any{
			"uri": "your_facebook_activity/posts/media/Timeline_1/2_n.mp4", "creation_timestamp": 1600000100}}}}},
	}})
	msg, _ := json.Marshal(map[string]any{
		"participants": []any{map[string]any{"name": "Marie"}, map[string]any{"name": "Moi"}},
		"title":        mojibake("Marie Dupré"),
		"messages": []any{
			map[string]any{"sender_name": mojibake("Marie Dupré"), "timestamp_ms": 1650000000000,
				"photos": []any{map[string]any{"uri": "your_facebook_activity/messages/inbox/marie_1/photos/3.jpg", "creation_timestamp": 1650000000}},
				"videos": []any{map[string]any{"uri": "your_facebook_activity/messages/inbox/marie_1/videos/4.mp4", "creation_timestamp": 1650000001}},
				"gifs":   []any{map[string]any{"uri": "your_facebook_activity/messages/inbox/marie_1/gifs/5.gif"}},
			},
		},
	})
	// split export: JSON in part 1, media in part 2
	writeZip(t, filepath.Join(dir, "facebook-moi-1.zip"), map[string]string{
		"your_facebook_activity/posts/album/0.json":                                    string(album),
		"your_facebook_activity/posts/your_posts__check_ins__photos_and_videos_1.json": string(posts),
		"your_facebook_activity/messages/inbox/marie_1/message_1.json":                 string(msg),
	})
	writeZip(t, filepath.Join(dir, "facebook-moi-2.zip"), map[string]string{
		"your_facebook_activity/posts/media/Vacances_123/1_n.jpg":    "JPEG1",
		"your_facebook_activity/posts/media/Timeline_1/2_n.mp4":      "MP4-2",
		"your_facebook_activity/messages/inbox/marie_1/photos/3.jpg": "JPEG3",
		"your_facebook_activity/messages/inbox/marie_1/videos/4.mp4": "MP4-4",
		"your_facebook_activity/messages/inbox/marie_1/gifs/5.gif":   "GIF5",
		"your_facebook_activity/posts/media/orphan/9_n.jpg":          "JPEG9",
	})
	srcs := []string{filepath.Join(dir, "facebook-moi-1.zip"), filepath.Join(dir, "facebook-moi-2.zip")}
	o := FBOptions{Albums: true, Messenger: true, MessengerAlbums: true}
	dest := fbStagingDir(dir, srcs, o)
	rep, err := prepareFacebook(context.Background(), srcs, dest, o, nil, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%+v", rep)
	if rep.Media != 4 || rep.Messenger != 2 || rep.Unmatched != 1 || rep.Skipped != 1 || rep.WithDate != 4 || rep.Albums != 2 {
		t.Fatalf("unexpected report %+v", rep)
	}
	var files []string
	filepath.Walk(dest, func(p string, i os.FileInfo, _ error) error {
		if strings.HasSuffix(p, ".json") && !strings.HasSuffix(p, fbCompleteMarker) {
			rel, _ := filepath.Rel(dest, p)
			b, _ := os.ReadFile(p)
			files = append(files, filepath.ToSlash(rel)+" => "+string(b))
		}
		return nil
	})
	all := strings.Join(files, "\n")
	t.Log("\n" + all)
	for _, want := range []string{
		`"title": "Vacances été 2019"`, `Le lac, magnifique ☀️`, `"latitude": 45.5`,
		`Anniversaire de Léa`, `"title": "Messenger – Marie Dupré"`, `Envoyé par Marie Dupré`,
		`immich-go version`, `2019/1_n.jpg`, `messenger-2022/4.mp4`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q", want)
		}
	}
	// second call reuses the staging folder
	rep2, err := prepareFacebook(context.Background(), srcs, dest, o, nil, func(int, int, string) {})
	if err != nil || !rep2.Reused {
		t.Fatalf("not reused: %v %+v", err, rep2)
	}
	// Messenger off
	o.Messenger = false
	rep3, err := prepareFacebook(context.Background(), srcs, fbStagingDir(dir, srcs, o), o, nil, func(int, int, string) {})
	if err != nil || rep3.Media != 2 {
		t.Fatalf("messenger off: %v %+v", err, rep3)
	}
}
