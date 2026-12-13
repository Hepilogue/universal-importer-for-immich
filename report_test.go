package main

import (
	"strings"
	"testing"
)

func TestReportAndVersions(t *testing.T) {
	r := makeReport(map[string]int{"uploaded successfully": 10, "server has duplicate": 5, "discarded server better": 1, "server error": 2, "added to album": 7})
	if r.Uploaded != 10 || r.Already != 6 || r.Errors != 2 || r.Albums != 7 {
		t.Fatalf("%+v", r)
	}
	j := strings.Join(r.lines(false), "\n")
	if !strings.Contains(j, "Déjà dans Immich, laissés tels quels : 6") || !strings.Contains(j, "Erreurs : 2") || strings.Contains(j, "piles") {
		t.Fatal(j)
	}
	if makeReport(nil) != nil {
		t.Fatal("empty")
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v1.2.0", "1.1.9", true}, {"v1.2.0", "1.2.0", false}, {"1.10.0", "1.9.3", true}, {"v2.0.0-rc1", "1.9.0", true}, {"1.0.0", "1.0.1", false}} {
		if newerVersion(c.a, c.b) != c.want {
			t.Errorf("%s > %s ?", c.a, c.b)
		}
	}
}
