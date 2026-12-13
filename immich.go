package main

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Small direct calls to the Immich API, used for "Tester la connexion" and
// to resume background jobs after a forced stop.

func apiBase(server string) string {
	s := strings.TrimRight(strings.TrimSpace(server), "/")
	s = strings.TrimSuffix(s, "/api")
	return s + "/api"
}

func httpClient(skipSSL bool) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if skipSSL {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // asked for by the user
	}
	return &http.Client{Timeout: 15 * time.Second, Transport: tr}
}

func apiCall(c *http.Client, method, url, key string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("x-api-key", key)
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		var e struct {
			Message any `json:"message"`
		}
		if json.Unmarshal(data, &e) == nil && e.Message != nil {
			msg = fmt.Sprint(e.Message)
		}
		return fmt.Errorf("HTTP %d : %s", resp.StatusCode, msg)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

type immichUser struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	IsAdmin bool   `json:"isAdmin"`
}

type immichVersion struct {
	Major int `json:"major"`
	Minor int `json:"minor"`
	Patch int `json:"patch"`
}

// testConnection returns a human-readable, French summary.
func testConnection(server, key, adminKey string, skipSSL bool) (string, error) {
	if strings.TrimSpace(server) == "" {
		return "", fmt.Errorf("%s", T("indique l'adresse du serveur"))
	}
	if !strings.HasPrefix(server, "http://") && !strings.HasPrefix(server, "https://") {
		return "", fmt.Errorf("%s", T("l'adresse doit commencer par http:// ou https://"))
	}
	c := httpClient(skipSSL)
	base := apiBase(server)

	var pong struct {
		Res string `json:"res"`
	}
	if err := apiCall(c, "GET", base+"/server/ping", "", nil, &pong); err != nil {
		return "", fmt.Errorf("%s", Tf("serveur injoignable : %v", err))
	}
	if pong.Res != "pong" {
		return "", fmt.Errorf("%s", T("ça ne ressemble pas à un serveur Immich"))
	}
	var v immichVersion
	_ = apiCall(c, "GET", base+"/server/version", "", nil, &v)

	if strings.TrimSpace(key) == "" {
		return "", fmt.Errorf("%s", Tf("serveur trouvé (v%d.%d.%d), mais il manque la clé API", v.Major, v.Minor, v.Patch))
	}
	var u immichUser
	if err := apiCall(c, "GET", base+"/users/me", key, nil, &u); err != nil {
		return "", fmt.Errorf("%s", Tf("clé API refusée : %v", err))
	}
	who := u.Name
	if who == "" {
		who = u.Email
	}
	msg := Tf("Connecté à Immich v%d.%d.%d en tant que %s", v.Major, v.Minor, v.Patch, who)
	warn := ""
	if miss := missingPermissions(c, base, key, neededPermissions); len(miss) > 0 {
		warn = Tf("Il manque des permissions à la clé API : %s", strings.Join(miss, ", "))
	}
	if u.IsAdmin {
		msg += T(" (administrateur)")
	} else if strings.TrimSpace(adminKey) != "" {
		var a immichUser
		if err := apiCall(c, "GET", base+"/users/me", adminKey, nil, &a); err != nil {
			msg += T(" — clé administrateur refusée")
		} else if !a.IsAdmin {
			msg += T(" — la clé « administrateur » n'est pas celle d'un administrateur")
		} else if miss := missingPermissions(c, base, adminKey, jobPermissions); len(miss) > 0 {
			warn = joinNonEmpty("\n", warn, Tf("Il manque des permissions à la clé administrateur : %s", strings.Join(miss, ", ")))
		}
	}
	if warn != "" {
		msg += "\n⚠ " + warn
	}
	return msg, nil
}

// The jobs immich-go pauses during an upload (app/upload/run.go).
var pausedJobs = []string{"thumbnailGeneration", "metadataExtraction", "videoConversion", "faceDetection", "smartSearch"}

// resumeJobs is what immich-go does on a clean exit; we do it ourselves
// after having had to kill the process.
func resumeJobs(server, key string, skipSSL bool) error {
	c := httpClient(skipSSL)
	base := apiBase(server)
	var errs []string
	for _, j := range pausedJobs {
		body := map[string]any{"command": "resume", "force": true}
		if err := apiCall(c, "PUT", base+"/jobs/"+j, key, body, nil); err != nil {
			errs = append(errs, j+" : "+err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return nil
}

// listAlbums gives the names of the albums the key can see, sorted.
func listAlbums(server, key string, skipSSL bool) ([]string, error) {
	var l []struct {
		AlbumName string `json:"albumName"`
	}
	if err := apiCall(httpClient(skipSSL), "GET", apiBase(server)+"/albums", key, nil, &l); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var names []string
	for _, a := range l {
		if n := strings.TrimSpace(a.AlbumName); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names, nil
}

// What immich-go needs (docs/installation.md of immich-go 0.32), and what
// pausing Immich's jobs needs in addition.
var (
	neededPermissions = []string{
		"asset.read", "asset.statistics", "asset.update", "asset.upload", "asset.copy",
		"asset.delete", "asset.download", "album.create", "album.read", "albumAsset.create",
		"server.about", "stack.create", "tag.asset", "tag.create", "user.read",
	}
	jobPermissions = []string{"job.create", "job.read"}
)

// missingPermissions returns what the key lacks among want, or nil when it
// has them all or when the server can't tell (older Immich).
func missingPermissions(c *http.Client, base, key string, want []string) []string {
	var k struct {
		Permissions []string `json:"permissions"`
	}
	if err := apiCall(c, "GET", base+"/api-keys/me", key, nil, &k); err != nil || len(k.Permissions) == 0 {
		return nil
	}
	has := map[string]bool{}
	for _, p := range k.Permissions {
		has[p] = true
	}
	if has["all"] {
		return nil
	}
	var miss []string
	for _, p := range want {
		if !has[p] {
			miss = append(miss, p)
		}
	}
	return miss
}
