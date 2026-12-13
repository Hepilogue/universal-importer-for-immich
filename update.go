package main

// Checking GitHub for a newer version of the app, once at startup when the
// setting allows it. Only the public "latest release" of the repository is
// read; nothing is sent about the user.

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Set at build time: -X main.appVersion=1.2.0 -X main.githubRepo=owner/name
var (
	appVersion = "dev"
	githubRepo = ""
)

type updateInfo struct {
	Version string `json:"version"`
	URL     string `json:"url"`
}

// checkUpdate returns the latest release if it is newer than appVersion.
func checkUpdate() (*updateInfo, error) {
	if githubRepo == "" || appVersion == "dev" {
		return nil, nil
	}
	c := &http.Client{Timeout: 10 * time.Second}
	var r struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
		Draft   bool   `json:"draft"`
		Pre     bool   `json:"prerelease"`
	}
	if err := apiCall(c, "GET", "https://api.github.com/repos/"+githubRepo+"/releases/latest", "", nil, &r); err != nil {
		return nil, err
	}
	if r.Draft || r.Pre || !newerVersion(r.TagName, appVersion) {
		return nil, nil
	}
	return &updateInfo{Version: strings.TrimPrefix(r.TagName, "v"), URL: r.HTMLURL}, nil
}

// newerVersion tells whether version a (v1.2.3) is above b.
func newerVersion(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func versionParts(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var p [3]int
	for i, s := range strings.SplitN(v, ".", 3) {
		p[i], _ = strconv.Atoi(s)
	}
	return p
}
