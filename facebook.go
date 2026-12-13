package main

// Facebook "Download your information" exports (JSON format; the HTML
// format is read by facebook_html.go).
//
// Facebook strips the EXIF data from the photos: the dates, captions and
// albums only live in the JSON files of the export. This file reads every
// JSON file of the export (one or several zips, or an extracted folder),
// follows each "uri" to its photo or video, and copies the media into a
// staging folder next to an immich-go JSON sidecar (the format written by
// `immich-go archive`). `immich-go upload from-folder` then applies the
// date, description and albums itself.
//
// Folder names changed over the years (photos_and_videos/,
// your_activity_across_facebook/, your_facebook_activity/...), so nothing
// here depends on them: only the JSON structure is used.

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type FBOptions struct {
	Albums          bool // recreate Facebook albums
	Messenger       bool // photos and videos from Messenger conversations
	MessengerAlbums bool // one album per conversation
	Unmatched       bool // media no JSON file talks about (no date)
	Instagram       bool // an Instagram export (same format, other words)
}

// name of the service, for messages.
func (o FBOptions) name() string {
	if o.Instagram {
		return "Instagram"
	}
	return "Facebook"
}

// chat is the name of the service's conversations.
func (o FBOptions) chat() string {
	if o.Instagram {
		return "Instagram"
	}
	return "Messenger"
}

type FBReport struct {
	Dir        string
	Media      int   // files written
	Bytes      int64 // their size
	WithDate   int
	Messenger  int
	Albums     int
	Skipped    int // Messenger media left out, gifs, stickers, audio
	Unmatched  int // media found without JSON information
	Duplicates int // same file found twice (a zip downloaded twice)
	JSONFiles  int
	HTMLFiles  int
	Reused     bool
}

// --- export entries ------------------------------------------------------

type fbEntry struct {
	path    string // slash separated, relative to the export root
	size    int64
	modTime time.Time
	open    func() (io.ReadCloser, error)
	used    bool
}

type fbExport struct {
	entries []*fbEntry
	byPath  map[string]*fbEntry // lower-case path, and the same without 1 or 2 leading folders
	full    map[string]int64    // lower-case path -> size, to drop duplicates
	dups    int
	closers []io.Closer
}

func (x *fbExport) Close() {
	for _, c := range x.closers {
		_ = c.Close()
	}
}

func (x *fbExport) add(e *fbEntry) {
	p := strings.ToLower(e.path)
	if size, seen := x.full[p]; seen && size == e.size {
		x.dups++ // same zip given twice: keep one copy
		return
	}
	x.full[p] = e.size
	x.entries = append(x.entries, e)
	for i := 0; i < 3; i++ {
		if _, dup := x.byPath[p]; !dup {
			x.byPath[p] = e
		}
		j := strings.IndexByte(p, '/')
		if j < 0 {
			break
		}
		p = p[j+1:]
	}
}

func (x *fbExport) lookup(uri string) *fbEntry {
	u := strings.ToLower(strings.TrimLeft(strings.ReplaceAll(uri, `\`, "/"), "./"))
	if e, ok := x.byPath[u]; ok {
		return e
	}
	return nil
}

func openFBExport(sources []string) (*fbExport, error) {
	x := &fbExport{byPath: map[string]*fbEntry{}, full: map[string]int64{}}
	for _, src := range sources {
		st, err := os.Stat(src)
		if err != nil {
			x.Close()
			return nil, err
		}
		if st.IsDir() {
			root := src
			err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(root, p)
				full := p
				if strings.EqualFold(filepath.Ext(p), ".zip") {
					return x.addZip(full)
				}
				x.add(&fbEntry{
					path: filepath.ToSlash(rel), size: info.Size(), modTime: info.ModTime(),
					open: func() (io.ReadCloser, error) { return os.Open(full) },
				})
				return nil
			})
		} else {
			err = x.addZip(src)
		}
		if err != nil {
			x.Close()
			return nil, err
		}
	}
	return x, nil
}

func (x *fbExport) addZip(file string) error {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return fmt.Errorf("%s : %w", filepath.Base(file), err)
	}
	x.closers = append(x.closers, zr)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		f := f
		x.add(&fbEntry{
			path: strings.TrimLeft(f.Name, "/"), size: int64(f.UncompressedSize64), modTime: f.Modified,
			open: f.Open,
		})
	}
	return nil
}

// --- JSON reading --------------------------------------------------------

var fbMediaExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".heic": true, ".heif": true, ".webp": true, ".avif": true, ".gif": true,
	".bmp": true, ".tif": true, ".tiff": true,
	".mp4": true, ".mov": true, ".m4v": true, ".3gp": true, ".avi": true, ".webm": true, ".mkv": true,
}

func isFBMedia(p string) bool { return fbMediaExt[strings.ToLower(path.Ext(p))] }

// isMessengerPath: messages/inbox/<thread>/photos/..., archived_threads, ...
func isMessengerPath(p string) bool {
	p = "/" + strings.ToLower(p)
	return strings.Contains(p, "/messages/")
}

// Things nobody wants in a photo library.
func isFBJunk(p string) bool {
	l := "/" + strings.ToLower(p)
	for _, s := range []string{"/gifs/", "/stickers_used/", "/stickers/", "/audio/", "/files/", "/icons/"} {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

// fixText repairs Facebook's encoding: UTF-8 bytes escaped one by one as
// \u00XX, which reads "Ã©tÃ©" instead of "été".
func fixText(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			return s
		}
		b = append(b, byte(r))
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return s
}

type fbMeta struct {
	taken, created, context int64 // unix seconds
	lat, lon                float64
	description             string
	albums                  []string
	thread                  string
	sender                  string
}

type fbCtx struct {
	album, albumDesc string
	postText         string
	postTime         int64
	thread, sender   string
	msgTime          int64
}

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	}
	return 0, false
}

func str(m map[string]any, k string) string {
	if s, ok := m[k].(string); ok {
		return fixText(strings.TrimSpace(s))
	}
	return ""
}

func (r *fbReader) walk(v any, c fbCtx) {
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			r.walk(it, c)
		}
	case map[string]any:
		// an album: {"name": ..., "photos": [...]}
		if _, ok := x["photos"].([]any); ok {
			if n := str(x, "name"); n != "" {
				c.album, c.albumDesc = n, str(x, "description")
			}
		}
		// a Messenger conversation: {"participants": [...], "messages": [...], "title": ...}
		if _, ok := x["messages"].([]any); ok {
			if _, ok := x["participants"]; ok {
				c.thread = str(x, "title")
				if c.thread == "" {
					if ps, ok := x["participants"].([]any); ok {
						var names []string
						for _, p := range ps {
							if pm, ok := p.(map[string]any); ok {
								if n := str(pm, "name"); n != "" {
									names = append(names, n)
								}
							}
						}
						c.thread = strings.Join(names, ", ")
					}
				}
			}
		}
		// a message: {"sender_name": ..., "timestamp_ms": ..., "photos": [...]}
		if s := str(x, "sender_name"); s != "" {
			c.sender = s
			if t, ok := num(x["timestamp_ms"]); ok {
				c.msgTime = int64(t / 1000)
			}
		}
		// a post: {"timestamp": ..., "data": [{"post": "..."}], "attachments": [...]}
		if _, ok := x["attachments"]; ok {
			if t, ok := num(x["timestamp"]); ok {
				c.postTime = int64(t)
			}
			if d, ok := x["data"].([]any); ok {
				for _, it := range d {
					if dm, ok := it.(map[string]any); ok {
						if p := str(dm, "post"); p != "" {
							c.postText = p
						}
					}
				}
			}
		}
		if uri, ok := x["uri"].(string); ok && isFBMedia(uri) && !strings.Contains(uri, "://") {
			r.media(uri, x, c)
		}
		for k, it := range x {
			if k == "uri" {
				continue
			}
			switch it.(type) {
			case map[string]any, []any:
				r.walk(it, c)
			}
		}
	}
}

// exifData finds taken_timestamp / latitude / longitude anywhere under
// media_metadata (photo_metadata.exif_data[], video_metadata.exif_data[]).
func exifData(v any, m *fbMeta) {
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			exifData(it, m)
		}
	case map[string]any:
		if t, ok := num(x["taken_timestamp"]); ok && t > 0 && (m.taken == 0 || int64(t) < m.taken) {
			m.taken = int64(t)
		}
		la, ok1 := num(x["latitude"])
		lo, ok2 := num(x["longitude"])
		if ok1 && ok2 && (la != 0 || lo != 0) && m.lat == 0 && m.lon == 0 {
			m.lat, m.lon = la, lo
		}
		for _, it := range x {
			exifData(it, m)
		}
	}
}

type fbReader struct {
	x     *fbExport
	metas map[*fbEntry]*fbMeta
	refs  int
}

func (r *fbReader) media(uri string, x map[string]any, c fbCtx) {
	e := r.x.lookup(uri)
	if e == nil {
		return
	}
	r.refs++
	m := r.metas[e]
	if m == nil {
		m = &fbMeta{}
		r.metas[e] = m
	}
	if t, ok := num(x["creation_timestamp"]); ok && t > 0 && (m.created == 0 || int64(t) < m.created) {
		m.created = int64(t)
	}
	if mm, ok := x["media_metadata"]; ok {
		exifData(mm, m)
	}
	ctxTime := c.postTime
	if c.msgTime > 0 {
		ctxTime = c.msgTime
	}
	if ctxTime > 0 && (m.context == 0 || ctxTime < m.context) {
		m.context = ctxTime
	}
	if m.description == "" {
		if d := str(x, "description"); d != "" {
			m.description = d
		} else if c.postText != "" {
			m.description = c.postText
		}
	}
	if c.album != "" && !contains(m.albums, c.album) {
		m.albums = append(m.albums, c.album)
	}
	if c.thread != "" && m.thread == "" {
		m.thread, m.sender = c.thread, c.sender
	}
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func (m *fbMeta) date() time.Time {
	for _, t := range []int64{m.taken, m.created, m.context} {
		if t > 0 {
			return time.Unix(t, 0).In(time.Local)
		}
	}
	return time.Time{}
}

// --- preparation ---------------------------------------------------------

// fbStagingDir gives a folder that only depends on the sources and the
// options, so that a dry run followed by the real upload reuses the work.
func fbStagingDir(base string, sources []string, o FBOptions) string {
	h := sha256.New()
	for _, s := range sources {
		fmt.Fprintln(h, s)
		if st, err := os.Stat(s); err == nil {
			fmt.Fprintln(h, st.Size(), st.ModTime().Unix())
		}
	}
	fmt.Fprintf(h, "%+v v4", o) // v3: HTML exports, v4: Instagram
	return filepath.Join(base, "facebook", hex.EncodeToString(h.Sum(nil))[:12])
}

type sidecar struct {
	Software    string       `json:"software"`
	FileName    string       `json:"fileName,omitempty"`
	Latitude    float64      `json:"latitude,omitempty"`
	Longitude   float64      `json:"longitude,omitempty"`
	DateTaken   *time.Time   `json:"dateTaken,omitempty"`
	Description string       `json:"description,omitempty"`
	Albums      []sidecarAlb `json:"albums,omitempty"`
	Tags        []sidecarTag `json:"tags,omitempty"`
}
type sidecarAlb struct {
	Title string `json:"title"`
}
type sidecarTag struct {
	Value string `json:"value"`
}

// safeName keeps file names free of characters that immich-go's sidecar
// lookup (fs.Glob) or Windows would choke on.
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 32 || strings.ContainsRune(`\/:*?"<>|[]{}`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), " .")
	if out == "" {
		out = "media"
	}
	if len(out) > 120 {
		ext := path.Ext(out)
		out = out[:120-len(ext)] + ext
	}
	return out
}

const fbCompleteMarker = ".complete.json"

// prepareFacebook converts the export into dest. progress is called from
// the calling goroutine with a short status line.
func prepareFacebook(ctx context.Context, sources []string, dest string, o FBOptions, freeSpace func(string) int64, progress func(done, total int, msg string)) (FBReport, error) {
	rep := FBReport{Dir: dest}
	if b, err := os.ReadFile(filepath.Join(dest, fbCompleteMarker)); err == nil {
		if json.Unmarshal(b, &rep) == nil {
			rep.Dir, rep.Reused = dest, true
			return rep, nil
		}
	}

	progress(0, 0, Tf("Lecture de l'export %s…", o.name()))
	x, jobs, need, err := scanFacebook(ctx, sources, o, &rep, progress)
	if x != nil {
		defer x.Close()
	}
	if err != nil {
		return rep, err
	}

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return rep, err
	}
	if freeSpace != nil {
		if free := freeSpace(dest); free > 0 && free < need+need/20+50<<20 {
			return rep, errors.New(Tf("Pas assez de place sur le disque : il faut %s pour la copie temporaire, il reste %s.", humanBytes(need), humanBytes(free)))
		}
	}

	software := "immich-go version:" + strings.TrimSpace(embeddedVersion) + " (Universal Importer for Immich, " + o.name() + ")"
	used := map[string]bool{}
	albums := map[string]bool{}
	for i, j := range jobs {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		if i%20 == 0 {
			progress(i, len(jobs), Tf("Préparation de l'export %s : %d / %d fichiers", o.name(), i, len(jobs)))
		}
		m := j.m
		if m == nil {
			m = &fbMeta{}
		}
		date := m.date()
		sub := "sans-date"
		if !date.IsZero() {
			sub = date.Format("2006")
		}
		messenger := isMessengerPath(j.e.path) || m.thread != ""
		if messenger {
			sub = "messenger-" + sub
		}
		name := safeName(path.Base(j.e.path))
		rel := path.Join(sub, name)
		for k := 2; used[strings.ToLower(rel)]; k++ {
			ext := path.Ext(name)
			rel = path.Join(sub, fmt.Sprintf("%s_%d%s", strings.TrimSuffix(name, ext), k, ext))
		}
		used[strings.ToLower(rel)] = true
		out := filepath.Join(dest, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return rep, err
		}
		if err := copyEntry(j.e, out); err != nil {
			return rep, fmt.Errorf("%s : %w", j.e.path, err)
		}

		sc := sidecar{Software: software, FileName: path.Base(rel), Latitude: m.lat, Longitude: m.lon}
		desc := m.description
		if messenger {
			rep.Messenger++
			if m.sender != "" && m.thread != "" && m.sender != m.thread {
				desc = joinNonEmpty("\n", desc, Tf("Envoyé par %s dans « %s » (%s)", m.sender, m.thread, o.chat()))
			} else if m.sender != "" {
				desc = joinNonEmpty("\n", desc, Tf("Envoyé par %s (%s)", m.sender, o.chat()))
			}
		}
		sc.Description = desc
		if !date.IsZero() {
			d := date
			sc.DateTaken = &d
			rep.WithDate++
			_ = os.Chtimes(out, d, d)
		} else if !j.e.modTime.IsZero() {
			_ = os.Chtimes(out, j.e.modTime, j.e.modTime)
		}
		if o.Albums {
			for _, a := range m.albums {
				sc.Albums = append(sc.Albums, sidecarAlb{a})
				albums[a] = true
			}
		}
		if messenger && o.MessengerAlbums && m.thread != "" {
			a := o.chat() + " – " + m.thread
			sc.Albums = append(sc.Albums, sidecarAlb{a})
			albums[a] = true
		}
		// No tags in the sidecar: immich-go 0.32 drops the name of sidecar tags
		// and merges them all into one. The "Facebook" tag goes through --tag.
		b, _ := json.MarshalIndent(sc, "", "  ")
		if err := os.WriteFile(out+".json", b, 0o644); err != nil {
			return rep, err
		}
		rep.Media++
		rep.Bytes += j.e.size
	}
	rep.Albums = len(albums)
	progress(len(jobs), len(jobs), Tf("Préparation de l'export %s : %d / %d fichiers", o.name(), len(jobs), len(jobs)))
	b, _ := json.Marshal(rep)
	_ = os.WriteFile(filepath.Join(dest, fbCompleteMarker), b, 0o644)
	return rep, nil
}

func copyEntry(e *fbEntry, out string) error {
	rc, err := e.open()
	if err != nil {
		return err
	}
	defer rc.Close()
	tmp := out + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, rc); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, out)
}

func joinNonEmpty(sep string, parts ...string) string {
	var l []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			l = append(l, p)
		}
	}
	return strings.Join(l, sep)
}

func humanBytes(n int64) string {
	f := float64(n)
	for _, u := range []string{"o", "Ko", "Mo", "Go"} {
		if f < 1024 {
			return fmt.Sprintf("%.0f %s", f, u)
		}
		f /= 1024
	}
	return fmt.Sprintf("%.1f To", f)
}

// cleanOldStaging removes staging folders other than keep.
func cleanOldStaging(base, keep string) {
	dir := filepath.Join(base, "facebook")
	l, _ := os.ReadDir(dir)
	for _, d := range l {
		p := filepath.Join(dir, d.Name())
		if d.IsDir() && p != keep {
			_ = os.RemoveAll(p)
		}
	}
}

type fbJob struct {
	e *fbEntry
	m *fbMeta
}

// scanFacebook reads the export (JSON and HTML pages) and lists the media to
// write, without writing anything. The caller closes the returned export.
func scanFacebook(ctx context.Context, sources []string, o FBOptions, rep *FBReport, progress func(done, total int, msg string)) (*fbExport, []fbJob, int64, error) {
	x, err := openFBExport(sources)
	if err != nil {
		return nil, nil, 0, err
	}
	rep.Duplicates = x.dups
	r := &fbReader{x: x, metas: map[*fbEntry]*fbMeta{}}
	var jsons, pages []*fbEntry
	for _, e := range x.entries {
		switch {
		case strings.EqualFold(path.Ext(e.path), ".json"):
			jsons = append(jsons, e)
		case isHTMLPage(e.path):
			pages = append(pages, e)
		}
	}
	for i, e := range jsons {
		if err := ctx.Err(); err != nil {
			return x, nil, 0, err
		}
		if i%50 == 0 {
			progress(i, len(jsons), Tf("Lecture des fichiers JSON : %d / %d", i, len(jsons)))
		}
		rc, err := e.open()
		if err != nil {
			continue
		}
		dec := json.NewDecoder(rc)
		dec.UseNumber()
		var v any
		if dec.Decode(&v) == nil {
			r.walk(v, fbCtx{})
		}
		rc.Close()
		rep.JSONFiles++
	}
	for i, e := range pages {
		if err := ctx.Err(); err != nil {
			return x, nil, 0, err
		}
		if i%50 == 0 {
			progress(i, len(pages), Tf("Lecture des pages HTML : %d / %d", i, len(pages)))
		}
		rc, err := e.open()
		if err != nil {
			continue
		}
		r.readHTML(e, rc)
		rc.Close()
		rep.HTMLFiles++
	}
	if r.refs == 0 {
		return x, nil, 0, errors.New(Tf("Aucune photo trouvée : ce n'est pas un export %s, ou il manque des fichiers .zip.", o.name()))
	}

	var jobs []fbJob
	var need int64
	for _, e := range x.entries {
		if !isFBMedia(e.path) {
			continue
		}
		m := r.metas[e]
		messenger := isMessengerPath(e.path) || (m != nil && m.thread != "")
		switch {
		case isFBJunk(e.path):
			rep.Skipped++
			continue
		case messenger && !o.Messenger:
			rep.Skipped++
			continue
		case m == nil || m.date().IsZero(): // e.g. the picture of a group conversation
			rep.Unmatched++
			if !o.Unmatched {
				continue
			}
		}
		jobs = append(jobs, fbJob{e, m})
		need += e.size
	}
	if len(jobs) == 0 {
		return x, nil, 0, errors.New(T("Aucune photo à envoyer avec ces options."))
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].e.path < jobs[j].e.path })
	return x, jobs, need, nil
}
