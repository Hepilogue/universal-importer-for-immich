//go:build windows

package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func localDir() string {
	base, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "UniversalImporterForImmich")
}

// immichGoPath finds the official immich-go.exe shipped next to this
// program. It is not embedded on purpose: an exe that writes another exe
// to disk and runs it looks like a "dropper" to antivirus software.
func immichGoPath() (path, origin string, err error) {
	self, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	side := filepath.Join(filepath.Dir(self), "immich-go.exe")
	if st, e := os.Stat(side); e == nil && !st.IsDir() {
		return side, T("à côté de l'application"), nil
	}
	return "", "", errors.New(Tf("immich-go.exe doit être dans le même dossier que l'application (%s). Décompresse tout le .zip.", filepath.Dir(self)))
}

// --- Command line ------------------------------------------------------

// "facebook" is not an immich-go command: the export is first converted
// (facebook.go), then sent with from-folder.
var sourceCommands = []string{"from-folder", "from-google-photos", "from-icloud", "from-picasa", "facebook", "instagram", "from-immich"}

const (
	sourceFacebook  = 4
	sourceInstagram = 5
	sourceImmich    = 6 // another Immich server: no paths, a server and a key
)

// isMetaSource: exports of Meta (Facebook, Instagram), converted by facebook.go.
func isMetaSource(src int) bool { return src == sourceFacebook || src == sourceInstagram }

var (
	includeTypeValues = []string{"", "IMAGE", "VIDEO"}
	albumModeValues   = []string{"", "FOLDER", "PATH"}
	heicValues        = []string{"NoStack", "KeepHeic", "KeepJPG", "StackCoverHeic", "StackCoverJPG"}
	rawValues         = []string{"NoStack", "KeepRaw", "KeepJPG", "StackCoverRaw", "StackCoverJPG"}
	burstValues       = []string{"NoStack", "Stack", "StackKeepRaw", "StackKeepJPEG"}
	onErrorsValues    = []string{"stop", "continue"}
	logLevelValues    = []string{"DEBUG", "INFO", "WARN", "ERROR"}
)

func pick(values []string, i int) string {
	if i < 0 || i >= len(values) {
		return values[0]
	}
	return values[i]
}

func boolFlag(args []string, name string, value, def bool) []string {
	if value == def {
		return args
	}
	if value {
		return append(args, "--"+name)
	}
	return append(args, "--"+name+"=false")
}

func strFlag(args []string, name, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return args
	}
	return append(args, "--"+name+"="+value)
}

var dateRangeRe = regexp.MustCompile(`^\d{4}(-\d{2}(-\d{2}(,\d{4}-\d{2}-\d{2})?)?)?$`)

// buildArgs turns the settings into immich-go arguments. Server and keys
// are not in there: they go through environment variables so they don't
// show up in the process list nor in the log window.
func buildArgs(s *Settings, logFile string) ([]string, error) {
	if s.Source < 0 || s.Source >= len(sourceCommands) {
		return nil, fmt.Errorf("%s", T("source inconnue"))
	}
	if s.Source == sourceImmich {
		if !strings.HasPrefix(s.FromServer, "http://") && !strings.HasPrefix(s.FromServer, "https://") {
			return nil, fmt.Errorf("%s", T("indique l'adresse du serveur Immich d'origine (http:// ou https://)"))
		}
		if strings.TrimRight(apiBase(s.FromServer), "/") == strings.TrimRight(apiBase(s.Server), "/") {
			return nil, fmt.Errorf("%s", T("le serveur d'origine et le serveur de destination sont les mêmes"))
		}
	} else if len(s.Paths) == 0 {
		return nil, fmt.Errorf("%s", T("ajoute au moins un dossier ou un fichier à envoyer"))
	}
	if dr := strings.TrimSpace(s.DateRange); dr != "" && !dateRangeRe.MatchString(dr) {
		return nil, fmt.Errorf("%s", T("période invalide : utilise 2024, 2024-06, 2024-06-15 ou 2024-01-01,2024-06-30"))
	}
	src := sourceCommands[s.Source]
	cmd := src
	if src == "facebook" || src == "instagram" {
		cmd = "from-folder"
	}
	args := []string{"upload", cmd, "--no-ui"}

	if s.DryRun {
		args = append(args, "--dry-run")
	}
	// JSON: the page reads the failed files back from it (errors.go)
	args = append(args, "--log-file="+logFile, "--log-type=JSON")
	args = strFlag(args, "log-level", pick(logLevelValues, s.LogLevel))
	if s.Concurrent != 16 && s.Concurrent >= 1 && s.Concurrent <= 20 {
		args = append(args, "--concurrent-tasks="+strconv.Itoa(s.Concurrent))
	}
	if s.OnErrors != 0 {
		args = append(args, "--on-errors="+pick(onErrorsValues, s.OnErrors))
	}

	// upload flags
	args = boolFlag(args, "skip-verify-ssl", s.SkipSSL, false)
	args = boolFlag(args, "pause-immich-jobs", s.PauseJobs, true)
	args = boolFlag(args, "overwrite", s.Overwrite, false)
	args = boolFlag(args, "session-tag", s.SessionTag, false)
	args = boolFlag(args, "manage-epson-fastfoto", s.Epson, false)
	if s.HeicJpeg != 0 {
		args = append(args, "--manage-heic-jpeg="+pick(heicValues, s.HeicJpeg))
	}
	if s.RawJpeg != 0 {
		args = append(args, "--manage-raw-jpeg="+pick(rawValues, s.RawJpeg))
	}
	if s.Burst != 0 {
		args = append(args, "--manage-burst="+pick(burstValues, s.Burst))
	}
	for _, t := range strings.Split(s.Tags, ",") {
		args = strFlag(args, "tag", t)
	}

	// filters, common to every source; from-immich names them from-...
	fp := ""
	if src == "from-immich" {
		fp = "from-"
	}
	args = strFlag(args, fp+"include-type", pick(includeTypeValues, s.IncludeType))
	args = strFlag(args, fp+"date-range", s.DateRange)
	args = strFlag(args, fp+"include-extensions", normExt(s.IncludeExt))
	args = strFlag(args, fp+"exclude-extensions", normExt(s.ExcludeExt))

	switch src {
	case "facebook":
		// dates, albums and captions come from the .json files written by
		// prepareFacebook; Facebook file names hold no date.
		args = append(args, "--date-from-name=false")
		if s.FbTag {
			args = append(args, "--tag=Facebook")
		}
		args = strFlag(args, "into-album", s.IntoAlbum)
	case "instagram":
		args = append(args, "--date-from-name=false")
		if s.IgTag {
			args = append(args, "--tag=Instagram")
		}
		args = strFlag(args, "into-album", s.IntoAlbum)
	case "from-immich":
		// server and key of the source go through the environment (app.go)
		for _, a := range strings.Split(s.FromAlbums, ",") {
			args = strFlag(args, "from-albums", a)
		}
		args = boolFlag(args, "from-favorite", s.FromFavorite, false)
		args = boolFlag(args, "from-partners", s.FromPartners, false)
		args = boolFlag(args, "from-archived", s.FromArchived, false)
		args = boolFlag(args, "from-no-album", s.FromNoAlbum, false)
		args = boolFlag(args, "from-skip-verify-ssl", s.FromSkipSSL, false)
		if s.FromMinRating >= 1 && s.FromMinRating <= 5 {
			args = append(args, "--from-minimal-rating="+strconv.Itoa(s.FromMinRating))
		}
		return args, nil // no paths
	case "from-google-photos":
		args = boolFlag(args, "sync-albums", s.SyncAlbums, true)
		args = strFlag(args, "from-album-name", s.FromAlbum)
		args = boolFlag(args, "include-untitled-albums", s.UntitledAlbums, false)
		args = strFlag(args, "partner-shared-album", s.PartnerAlbum)
		args = boolFlag(args, "include-archived", s.IncArchived, true)
		args = boolFlag(args, "include-partner", s.IncPartner, true)
		args = boolFlag(args, "include-trashed", s.IncTrashed, false)
		args = boolFlag(args, "include-unmatched", s.IncUnmatched, false)
		args = boolFlag(args, "people-tag", s.PeopleTag, true)
		args = boolFlag(args, "takeout-tag", s.TakeoutTag, true)
	default: // folder, icloud, picasa share these
		args = strFlag(args, "folder-as-album", pick(albumModeValues, s.AlbumMode))
		args = strFlag(args, "into-album", s.IntoAlbum)
		args = boolFlag(args, "folder-as-tags", s.FolderAsTags, false)
		args = boolFlag(args, "recursive", s.Recursive, true)
		args = boolFlag(args, "ignore-sidecar-files", s.IgnoreSidecar, false)
		if src == "from-icloud" {
			args = boolFlag(args, "memories", s.Memories, false)
		}
		if src == "from-picasa" {
			args = boolFlag(args, "album-picasa", s.AlbumPicasa, true)
		}
	}

	args = append(args, "--")
	args = append(args, s.Paths...)
	return args, nil
}

// normExt accepts "jpg heic" or ".jpg,.heic" and gives ".jpg,.heic".
func normExt(s string) string {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	for i, e := range f {
		if !strings.HasPrefix(e, ".") {
			f[i] = "." + e
		}
	}
	return strings.Join(f, ",")
}

// displayCommand gives a copy-pasteable command line, keys hidden.
func displayCommand(exe string, args []string) string {
	q := func(a string) string {
		if a == "" || strings.ContainsAny(a, " \t\"&|<>^") {
			return `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
		}
		return a
	}
	parts := []string{q(exe)}
	for _, a := range args {
		parts = append(parts, q(a))
	}
	return strings.Join(parts, " ")
}

// --- Running -----------------------------------------------------------

type Progress struct {
	ImmichPct, Found, Errors, Uploaded int
}

// The "Event Report" immich-go prints at the end:
//
//	Asset Lifecycle (PROCESSED):
//	  uploaded successfully              :     123  (1.2 GB)
//	  server has duplicate               :      45
var reportLineRe = regexp.MustCompile(`^\s+([a-z][a-z ]*[a-z])\s*:\s*(\d+)\b`)

var progressRe = regexp.MustCompile(`Immich read (\d+)%, Assets found: (\d+), Upload errors: (\d+), Uploaded (\d+)`)

type Run struct {
	cmd      *exec.Cmd
	done     chan struct{}
	mu       sync.Mutex
	stopping bool
	killed   bool
	ExitErr  error
	// Events are the counts of immich-go's final report, by event name;
	// read them once the run is over.
	Events map[string]int
}

type RunCallbacks struct {
	Line     func(string)
	Progress func(Progress)
	Done     func(r *Run)
}

func startRun(exe string, args []string, env []string, cb RunCallbacks) (*Run, error) {
	work := filepath.Join(localDir(), "work") // no stray immich-go.yaml picked up
	_ = os.MkdirAll(work, 0o755)

	cmd := exec.Command(exe, args...)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), env...)
	cmd.Env = append(cmd.Env, "NO_COLOR=1", "TERM=dumb")
	// A hidden console of its own: needed to send it Ctrl+C later.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	cmd.Stdin = nil

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	r := &Run{cmd: cmd, done: make(chan struct{})}

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		sc.Split(splitCRLF)
		last := ""
		inReport, inUsage := false, false
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), " \t.")
			// When a command fails, immich-go prints its whole help after
			// the error: of no use here, and it buries the report.
			if strings.TrimSpace(line) == "Usage:" && !inReport {
				inUsage = true
				continue
			}
			if inUsage {
				if isUsageLine(line) {
					continue
				}
				inUsage = false
			}
			if strings.HasPrefix(strings.TrimSpace(line), "Event Report:") {
				inReport = true
				r.Events = map[string]int{}
			} else if inReport {
				if m := reportLineRe.FindStringSubmatch(line); m != nil {
					n, _ := strconv.Atoi(m[2])
					r.Events[m[1]] = n
				}
			}
			if m := progressRe.FindStringSubmatch(line); m != nil {
				p := Progress{}
				p.ImmichPct, _ = strconv.Atoi(m[1])
				p.Found, _ = strconv.Atoi(m[2])
				p.Errors, _ = strconv.Atoi(m[3])
				p.Uploaded, _ = strconv.Atoi(m[4])
				cb.Progress(p)
				continue
			}
			if strings.TrimSpace(line) == "" && strings.TrimSpace(last) == "" {
				continue
			}
			last = line
			cb.Line(line)
		}
	}()

	go func() {
		err := cmd.Wait()
		_ = pw.Close()
		<-readDone
		r.ExitErr = err
		close(r.done)
		cb.Done(r)
	}()
	return r, nil
}

func splitCRLF(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		j := i + 1
		if data[i] == '\r' && j < len(data) && data[j] == '\n' {
			j++
		}
		return j, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func (r *Run) Running() bool {
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

func (r *Run) Stopping() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.stopping }
func (r *Run) Killed() bool   { r.mu.Lock(); defer r.mu.Unlock(); return r.killed }

// Interrupt sends Ctrl+C, the way immich-go expects to be stopped: it then
// finishes the current files and resumes Immich's background jobs.
func (r *Run) Interrupt() error {
	r.mu.Lock()
	r.stopping = true
	r.mu.Unlock()
	return sendCtrlC(uint32(r.cmd.Process.Pid))
}

func (r *Run) Kill() error {
	r.mu.Lock()
	r.stopping, r.killed = true, true
	r.mu.Unlock()
	return r.cmd.Process.Kill()
}

func (r *Run) Wait(d time.Duration) bool {
	select {
	case <-r.done:
		return true
	case <-time.After(d):
		return false
	}
}

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole        = kernel32.NewProc("AttachConsole")
	procFreeConsole          = kernel32.NewProc("FreeConsole")
	procSetConsoleCtrlHandle = kernel32.NewProc("SetConsoleCtrlHandler")
	procGenerateCtrlEvent    = kernel32.NewProc("GenerateConsoleCtrlEvent")
	ctrlCMu                  sync.Mutex
)

// sendCtrlC attaches to the child's hidden console, ignores the event for
// ourselves, and broadcasts Ctrl+C to that console.
func sendCtrlC(pid uint32) error {
	ctrlCMu.Lock()
	defer ctrlCMu.Unlock()
	procFreeConsole.Call()
	if ok, _, err := procAttachConsole.Call(uintptr(pid)); ok == 0 {
		return fmt.Errorf("AttachConsole : %v", err)
	}
	procSetConsoleCtrlHandle.Call(0, 1)
	ok, _, err := procGenerateCtrlEvent.Call(windows.CTRL_C_EVENT, 0)
	// The event is delivered asynchronously: keep ignoring it a moment,
	// then restore so that later children don't inherit "ignore Ctrl+C".
	time.Sleep(300 * time.Millisecond)
	procFreeConsole.Call()
	procSetConsoleCtrlHandle.Call(0, 0)
	if ok == 0 {
		return fmt.Errorf("GenerateConsoleCtrlEvent : %v", err)
	}
	return nil
}
