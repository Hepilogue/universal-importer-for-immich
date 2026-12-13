package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The files immich-go could not upload, read from its log (written in JSON,
// --log-type=JSON), grouped by a reason worded for people: the page shows
// them without anyone having to open the log.

type errorFile struct {
	Path string `json:"path"` // as immich-go names it; "C:\x.zip:dir/a.jpg" for a file in a .zip
	Name string `json:"name"`
	Size int64  `json:"size"` // 0 if unknown
	Raw  string `json:"raw"`  // immich-go's own message
}

type errorGroup struct {
	Why    string      `json:"why"`
	Advice string      `json:"advice"`
	Files  []errorFile `json:"files"`
}

type errorList struct {
	Total  int          `json:"total"`
	Groups []errorGroup `json:"groups"`
}

// maxErrorFiles bounds what is sent to the page; the count stays exact.
const maxErrorFiles = 2000

func readLogErrors(logFile string, roots []string) errorList {
	var out errorList
	f, err := os.Open(logFile)
	if err != nil {
		return out
	}
	defer f.Close()

	seen := map[string]bool{}
	groups := map[string]*errorGroup{}
	sizeOf := map[string]int64{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	shown := 0
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var e map[string]any
		if json.Unmarshal(line, &e) != nil {
			continue // a line still being written
		}
		if e["level"] != "ERROR" {
			continue
		}
		file, _ := e["file"].(string)
		if file == "" || seen[file] {
			continue
		}
		seen[file] = true
		file = resolvePath(file, roots)
		event, _ := e["msg"].(string)
		raw, _ := e["error"].(string)
		size := localSize(file, sizeOf)
		why, advice := explainError(event, raw, size)
		g := groups[why]
		if g == nil {
			g = &errorGroup{Why: why, Advice: advice}
			groups[why] = g
		}
		out.Total++
		if shown < maxErrorFiles {
			shown++
			g.Files = append(g.Files, errorFile{Path: file, Name: displayName(file), Size: size, Raw: raw})
		}
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, *g)
	}
	sort.SliceStable(out.Groups, func(i, j int) bool {
		if len(out.Groups[i].Files) != len(out.Groups[j].Files) {
			return len(out.Groups[i].Files) > len(out.Groups[j].Files)
		}
		return out.Groups[i].Why < out.Groups[j].Why
	})
	return out
}

// resolvePath turns immich-go's name of a file into a path on this computer.
// A folder given to immich-go is named by its last element only
// ("43cab8c82036:messenger-2021/a.jpg"): it is matched with roots, the
// paths of the upload. A .zip keeps its full path, and so does the result.
func resolvePath(file string, roots []string) string {
	if strings.Contains(strings.ToLower(file), ".zip:") || absPathRe.MatchString(file) {
		return file
	}
	i := strings.Index(file, ":")
	if i <= 0 {
		return file
	}
	prefix, rel := file[:i], file[i+1:]
	first := ""
	for _, root := range roots {
		r := strings.TrimRight(root, `\/`)
		if !strings.EqualFold(r[strings.LastIndexAny(r, `\/`)+1:], prefix) {
			continue
		}
		p := filepath.Join(r, filepath.FromSlash(rel))
		if _, err := os.Stat(p); err == nil {
			return p
		}
		if first == "" {
			first = p
		}
	}
	if first != "" {
		return first
	}
	return file
}

var absPathRe = regexp.MustCompile(`^([A-Za-z]:[\\/]|[\\/])`)

// diskPath is the file on this computer that holds path: the .zip for a
// file inside one.
func diskPath(path string) string {
	if i := strings.Index(strings.ToLower(path), ".zip:"); i >= 0 {
		return path[:i+4]
	}
	return path
}

func displayName(path string) string {
	p := path
	if i := strings.Index(strings.ToLower(p), ".zip:"); i >= 0 {
		p = p[i+5:]
	}
	p = strings.ReplaceAll(p, "\\", "/")
	return p[strings.LastIndex(p, "/")+1:]
}

func localSize(path string, cache map[string]int64) int64 {
	if strings.Contains(strings.ToLower(path), ".zip:") {
		return 0
	}
	if s, ok := cache[path]; ok {
		return s
	}
	var n int64
	if st, err := os.Stat(filepath.Clean(path)); err == nil && !st.IsDir() {
		n = st.Size()
	}
	cache[path] = n
	return n
}

var httpStatusRe = regexp.MustCompile(`, ([1-5]\d\d)\b`)

// explainError turns immich-go's event and message into a reason and what
// to do about it, in the language of the page.
func explainError(event, raw string, size int64) (why, advice string) {
	m := strings.ToLower(raw)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(m, w) {
				return true
			}
		}
		return false
	}
	// immich-go writes the HTTP answer as ", 413 Request Entity Too Large"
	status := ""
	if s := httpStatusRe.FindStringSubmatch(raw); s != nil {
		status = s[1]
	}
	code := func(codes ...string) bool {
		for _, c := range codes {
			if status == c {
				return true
			}
		}
		return false
	}
	const big = 100 * 1000 * 1000
	switch {
	case has("context canceled"):
		return T("Interrompu : l'envoi s'est arrêté pendant ce fichier"),
			T("Rien à reprocher au fichier. Relancer l'envoi le reprend.")
	case event == "incomplete processing" || has("never reached final state"):
		return T("Pas traité : l'envoi s'est arrêté avant ce fichier"),
			T("Relancer l'envoi le reprend.")
	case code("413") || has("too large"):
		return T("Fichier trop gros pour le serveur"),
			T("Le serveur, ou ce qui est devant lui, refuse les gros fichiers. Cloudflare (offre gratuite) bloque tout fichier de plus de 100 Mo ; nginx a un réglage client_max_body_size. Envoie ces fichiers par l'adresse locale du serveur (http://192.168.x.x:2283), ou relève la limite.")
	case has("closed pipe", "connection reset", "broken pipe", "forcibly closed", "unexpected eof", "eof"):
		if size > big {
			return T("Le serveur a coupé la connexion (fichier de plus de 100 Mo)"),
				T("Souvent une limite de taille devant le serveur : Cloudflare (offre gratuite) coupe tout fichier de plus de 100 Mo. Envoie ces fichiers par l'adresse locale du serveur (http://192.168.x.x:2283), ou relève la limite.")
		}
		return T("Le serveur a coupé la connexion pendant l'envoi"),
			T("Coupure réseau, serveur surchargé ou limite de taille devant le serveur (Cloudflare : 100 Mo). Relance l'envoi ; si ça revient, baisse « Envois en parallèle » dans Avancé.")
	case has("timeout", "deadline exceeded"):
		return T("Le serveur a mis trop de temps à répondre"),
			T("Relance l'envoi. Si ça revient, baisse « Envois en parallèle » dans Avancé, surtout pour un petit serveur ou une connexion lente.")
	case code("401") || has("invalid api key"):
		return T("Clé API refusée"),
			T("La clé a été supprimée ou mal copiée. Crée-en une nouvelle dans Immich, puis « Tester la connexion ».")
	case code("403") || has("missing permission", "missing required permission"):
		return T("Permission manquante sur la clé API"),
			T("« Tester la connexion » indique quelles permissions manquent. Le plus simple : une clé avec toutes les permissions.")
	case has("no space left", "disk full", "enospc", "quota"):
		return T("Plus de place sur le serveur"),
			T("Le disque du serveur Immich, ou le quota de ton compte, est plein.")
	case code("502", "503", "504", "520", "521", "522", "523", "524"):
		return T("Serveur indisponible ou surchargé à ce moment"),
			T("Relance l'envoi. Si ça revient, baisse « Envois en parallèle » dans Avancé.")
	case code("500"):
		return T("Erreur interne du serveur Immich"),
			T("Le journal du serveur en dit plus (docker logs immich_server). Souvent un fichier abîmé ou un format que le serveur ne sait pas lire.")
	case has("no such host", "connection refused", "no route to host", "network is unreachable", "actively refused"):
		return T("Serveur injoignable"),
			T("Le serveur était éteint ou le réseau coupé. Vérifie avec « Tester la connexion », puis relance.")
	case has("x509", "certificate"):
		return T("Certificat HTTPS refusé"),
			T("Le certificat du serveur n'est pas valide pour cet ordinateur. Si c'est voulu (certificat auto-signé), coche « Accepter un certificat HTTPS non valide ».")
	case has("crc32", "checksum error", "zip: not a valid", "unexpected end of", "corrupt"):
		return T("Fichier abîmé"),
			T("Le fichier, ou le .zip qui le contient, est incomplet ou endommagé. Télécharge à nouveau cette partie de l'export.")
	case event == "file access error" || has("access is denied", "permission denied", "being used by another process", "cannot find", "no such file"):
		return T("Impossible de lire ce fichier sur cet ordinateur"),
			T("Fichier supprimé ou déplacé pendant l'envoi, ouvert par un autre programme, ou accès refusé (OneDrive non téléchargé, par exemple).")
	case has("unsupported", "invalid file type", "not supported"):
		return T("Format refusé par le serveur"),
			T("Immich ne prend pas ce type de fichier.")
	}
	return T("Autre erreur"), T("Le message d'immich-go est affiché sous chaque fichier.")
}

// usageFilter drops the help text immich-go prints when it ends with an
// error, from its "Usage:" line to the first line that is not part of it.
type usageFilter struct{ in bool }

func (f *usageFilter) skip(line string) bool {
	if strings.TrimSpace(line) == "Usage:" {
		f.in = true
		return true
	}
	if f.in && isUsageLine(line) {
		return true
	}
	f.in = false
	return false
}

// isUsageLine tells the lines of a cobra help text: indented, empty,
// section titles ("Global Flags:") and the closing "Use \"…\" for more".
func isUsageLine(line string) bool {
	if line == "" || line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(line, "Use \"") {
		return true
	}
	return usageTitleRe.MatchString(line) && line != "Event Report:"
}

var usageTitleRe = regexp.MustCompile(`^[A-Z][A-Za-z ]*:$`)
