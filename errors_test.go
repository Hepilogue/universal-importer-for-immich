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
	l := readLogErrors(lf, nil)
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
	if readLogErrors(filepath.Join(dir, "none.log"), nil).Total != 0 {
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

// immich-go names a file of a folder by the folder's last element only.
func TestResolvePath(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "43cab8c82036")
	if err := os.MkdirAll(filepath.Join(root, "messenger-2021"), 0o755); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(root, "messenger-2021", "a.jpg")
	if err := os.WriteFile(img, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "elsewhere", "43cab8c82036") // same name, no such file
	roots := []string{other, root + string(os.PathSeparator)}
	for in, want := range map[string]string{
		"43cab8c82036:messenger-2021/a.jpg":    img,
		"43CAB8C82036:messenger-2021/a.jpg":    img,
		"43cab8c82036:messenger-2021/gone.jpg": filepath.Join(other, "messenger-2021", "gone.jpg"),
		"unknown:a.jpg":                        "unknown:a.jpg",
		`C:\x\takeout-001.zip:Takeout/a.jpg`:   `C:\x\takeout-001.zip:Takeout/a.jpg`,
		`C:\x\IMG_1.jpg`:                       `C:\x\IMG_1.jpg`,
		"/home/x/IMG_1.jpg":                    "/home/x/IMG_1.jpg",
		"no-prefix.jpg":                        "no-prefix.jpg",
	} {
		if got := resolvePath(in, roots); got != want {
			t.Errorf("resolvePath(%q) = %q, want %q", in, got, want)
		}
	}
	// through the log: the dialog gets the real path and the size
	esc := func(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }
	lf := filepath.Join(dir, "x.log")
	line := `{"level":"ERROR","msg":"server error","file":"43cab8c82036:messenger-2021/a.jpg","error":"Post \"https://p.example.com/api/assets\": EOF"}`
	if err := os.WriteFile(lf, []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l := readLogErrors(lf, []string{root})
	if l.Total != 1 || l.Groups[0].Files[0].Path != img || l.Groups[0].Files[0].Size != 1 {
		t.Fatalf("got %+v, want %s", l, esc(img))
	}
}

// The help text immich-go prints when it ends with an error comes after the
// report too: it must go, the report and what follows it must stay.
func TestUsageFilterAfterReport(t *testing.T) {
	in := []string{
		"Event Report:",
		"  uploaded          : 19243",
		"Error: 20 errors",
		"Usage:",
		"  immich-go upload from-folder [flags]",
		"",
		"Flags:",
		"      --date-from-name   Use the date from the filename",
		"Global Flags:",
		"  -l, --log-level string   Log level",
		"",
		`Use "immich-go [command] --help" for more information about a command`,
		"— Done, with errors",
	}
	var f usageFilter
	var kept []string
	for _, l := range in {
		if !f.skip(l) {
			kept = append(kept, l)
		}
	}
	want := []string{"Event Report:", "  uploaded          : 19243", "Error: 20 errors", "— Done, with errors"}
	if strings.Join(kept, "|") != strings.Join(want, "|") {
		t.Fatalf("kept %q", kept)
	}
}
