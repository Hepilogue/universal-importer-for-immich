//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestInstagramArgs(t *testing.T) {
	s := *defaultSettings()
	s.Source = sourceInstagram
	s.Paths = []string{"x"}
	args, err := buildArgs(&s, "l.log")
	if err != nil {
		t.Fatal(err)
	}
	j := strings.Join(args, " ")
	if !strings.HasPrefix(j, "upload from-folder ") || !strings.Contains(j, "--tag=Instagram") || strings.Contains(j, "--tag=Facebook") {
		t.Fatal(j)
	}
	if o := s.fbOptions(); !o.Instagram || !o.Messenger {
		t.Fatalf("%+v", o)
	}
}
