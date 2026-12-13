package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLogErrors(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big video.mp4")
	if err := os.WriteFile(big, make([]byte, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	bigJSON := strings.ReplaceAll(big, `\`, `\\`)
	log := strings.Join([]string{
		`{"time":"2026-12-12T20:00:00Z","level":"INFO","msg":"Command: immich-go upload from-folder"}`,
		`{"time":"2026-12-12T20:00:01Z","level":"ERROR","msg":"server error","file":"` + bigJSON + `","error":"io: read/write on closed pipe"}`,
		`{"time":"2026-12-12T20:00:02Z","level":"ERROR","msg":"server error","file":"` + bigJSON + `","error":"again"}`,
		`{"time":"2026-12-12T20:00:03Z","level":"ERROR","msg":"server error","file":"C:\\x\\takeout-001.zip:Takeout/Google Photos/a.jpg","error":"AssetUpload, POST, https://p.example.com/api/assets, 413 Request Entity Too Large\n"}`,
		`{"time":"2026-12-12T20:00:04Z","level":"ERROR","msg":"server error","file":"C:\\x\\IMG_5003.jpg","error":"context canceled"}`,
		`{"time":"2026-12-12T20:00:05Z","level":"ERROR","msg":"Error","err":"io: read/write on closed pipe"}`,
		`{"time":"2026-12-12T20:00:06Z","level":"ERROR","msg":"incomplete processing","file":"C:\\x\\b.jpg","error":"asset never reached final state"}`,
		`{"time":"2026-12-12T20:00:07Z","level":"ERROR","msg":"server error","file":"C:\\x\\c.jpg","error":"AssetUpload, POST, https://p.example.com/api/assets, 520 \n"}`,
		`{"time":"2026-12-12T20:00:08Z","level":"ERR`, // still being written
	}, "\n")
	lf := filepath.Join(dir, "immich-go.log")
	if err := os.WriteFile(lf, []byte(log), 0o644); err != nil {
		t.Fatal(err)
	}
	l := readLogErrors(lf)
	if l.Total != 5 {
		t.Fatalf("total %d, want 5: %+v", l.Total, l)
	}
	why := map[string]errorFile{}
	for _, g := range l.Groups {
		for _, f := range g.Files {
			why[f.Name] = f
			why[f.Name+"/why"] = errorFile{Raw: g.Why}
		}
	}
	check := func(name, reason string) {
		t.Helper()
		if got := why[name+"/why"].Raw; got != reason {
			t.Errorf("%s : %q, want %q", name, got, reason)
		}
	}
	check("big video.mp4", "Le serveur a coupé la connexion pendant l'envoi")
	check("a.jpg", "Fichier trop gros pour le serveur")
	check("IMG_5003.jpg", "Interrompu : l'envoi s'est arrêté pendant ce fichier")
	check("b.jpg", "Pas traité : l'envoi s'est arrêté avant ce fichier")
	check("c.jpg", "Serveur indisponible ou surchargé à ce moment")
	if f := why["big video.mp4"]; f.Size != 10 || f.Raw != "io: read/write on closed pipe" {
		t.Errorf("big video: %+v", f)
	}
	if got := diskPath(`C:\x\takeout-001.zip:Takeout/Google Photos/a.jpg`); got != `C:\x\takeout-001.zip` {
		t.Errorf("diskPath %q", got)
	}
	if w, _ := explainError("server error", "io: read/write on closed pipe", 150_000_000); !strings.Contains(w, "100 Mo") {
		t.Errorf("big file: %q", w)
	}
	if readLogErrors(filepath.Join(dir, "none.log")).Total != 0 {
		t.Error("missing log")
	}
}

// The help immich-go prints after a failure is dropped, not what follows.
func TestUsageFilter(t *testing.T) {
	usage := []string{"Usage:", "  immich-go upload from-folder [flags]", "", "Flags:",
		"      --date-range date-range   Only import photos", "Global Flags:", "  -k, --api-key string  API Key",
		`Use "immich-go [command] --help" for more information about a command.`}
	for _, l := range usage[1:] {
		if !isUsageLine(l) {
			t.Errorf("not dropped: %q", l)
		}
	}
	for _, l := range []string{"io: read/write on closed pipe", "Event Report:", "Error: something"} {
		if isUsageLine(l) {
			t.Errorf("dropped: %q", l)
		}
	}
}
