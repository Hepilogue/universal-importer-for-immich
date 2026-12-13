//go:build windows

package main

// Controller of the modern window. The page calls the app* functions bound
// below; they run on the window thread and must return quickly. Long work
// runs in goroutines and reports back with emit(), which runs
// window.onGo(type, data) in the page.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	webview2 "github.com/jchv/go-webview2"
)

type app struct {
	w    webview2.WebView
	hwnd uintptr
	tb   *taskbar

	dropOK bool // drag and drop of files works (dragdrop.go)

	s          *Settings
	key, admin string // plain keys, as typed

	run          *Run
	runSettings  *Settings
	runAdmin     string
	runKey       string
	lastProgress Progress
	logFile      string
	prepCancel   context.CancelFunc // set while a Facebook export is being prepared
	fbDir        string             // staging folder of the current run
	runPaths     []string           // what immich-go was given, to find its failed files
	closeAfter   bool
	allowClose   bool

	pendingMu sync.Mutex
	pending   []string
	flushing  bool
}

// emit runs window.onGo(type, data) in the page. Safe from any goroutine;
// events keep their order.
func (a *app) emit(typ string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		return
	}
	t, _ := json.Marshal(typ)
	js := "window.onGo&&window.onGo(" + string(t) + "," + string(b) + ")"
	a.w.Dispatch(func() { a.w.Eval(js) })
}

// ui runs f on the window thread.
func (a *app) ui(f func()) { a.w.Dispatch(f) }

func (a *app) busy() bool { return a.prepCancel != nil || (a.run != nil && a.run.Running()) }

func (a *app) saveNow() {
	a.s.Lang = map[bool]string{true: "en", false: "fr"}[english.Load()]
	a.s.APIKeyEnc = protect(a.key)
	a.s.AdminKeyEnc = protect(a.admin)
	_ = a.s.save()
}

func (a *app) setSettings(s Settings, key, admin string) *Settings {
	s.Server = strings.TrimSpace(s.Server)
	s.DateRange = strings.TrimSpace(s.DateRange)
	if s.Concurrent < 1 || s.Concurrent > 20 {
		s.Concurrent = 16
	}
	if s.Source < 0 || s.Source >= len(sourceCommands) {
		s.Source = 0
	}
	s.Profiles = a.s.Profiles // only changed by the appProfile* functions
	a.s = &s
	a.key, a.admin = strings.TrimSpace(key), strings.TrimSpace(admin)
	a.saveNow()
	return a.s
}

func exeInfo() string {
	if p, origin, e := immichGoPath(); e == nil {
		return Tf("immich-go utilisé : %s — %s", origin, p)
	} else {
		return Tf("immich-go introuvable : %s", e.Error())
	}
}

func (a *app) state() map[string]any {
	st := map[string]any{"busy": a.busy(), "preparing": a.prepCancel != nil, "logFile": a.logFile}
	if a.run != nil && a.run.Running() {
		st["stopping"] = a.run.Stopping()
	}
	if a.runSettings != nil {
		st["dry"] = a.runSettings.DryRun
	}
	return st
}

func (a *app) bind() {
	b := func(name string, f any) { _ = a.w.Bind(name, f) }

	b("appInit", func() map[string]any {
		s := *a.s
		s.APIKeyEnc, s.AdminKeyEnc, s.FromKeyEnc = "", "", ""
		s.Profiles = nil
		if s.Paths == nil {
			s.Paths = []string{}
		}
		l, d := accentColors()
		lang := "fr"
		if english.Load() {
			lang = "en"
		}
		return map[string]any{
			"settings": s, "apiKey": a.key, "adminKey": a.admin,
			"dict": enText, "lang": lang, "exeInfo": exeInfo(),
			"accentLight": l, "accentDark": d, "busy": a.busy(), "drop": a.dropOK, "profiles": a.s.profileNames(),
		}
	})
	b("appSave", func(s Settings, key, admin string) { a.setSettings(s, key, admin) })
	b("appSetLang", func(l string) string {
		english.Store(l == "en")
		a.saveNow()
		return exeInfo()
	})
	b("appTest", func(srv, key, admin string, skip bool) {
		go func() {
			msg, err := testConnection(srv, key, admin, skip)
			if err != nil {
				a.emit("test", map[string]any{"ok": false, "msg": err.Error()})
				return
			}
			a.emit("test", map[string]any{"ok": true, "msg": msg})
		}()
	})
	// list is the id of the <datalist> to fill: albums of the destination
	// or of the source server.
	b("appAlbums", func(srv, key string, skip bool, list string) {
		go func() {
			if names, err := listAlbums(srv, key, skip); err == nil {
				a.emit("albums", map[string]any{"list": list, "names": names})
			}
		}()
	})
	b("appCheckUpdate", func() {
		go func() {
			if u, err := checkUpdate(); err == nil && u != nil {
				a.emit("update", u)
			}
		}()
	})
	b("appOpenURL", func(u string) {
		if strings.HasPrefix(u, "https://github.com/") {
			openPath(u)
		}
	})
	// saved servers
	b("appProfileSave", func(name, srv, key, admin string, skip bool) []string {
		name = strings.TrimSpace(name)
		if name == "" {
			return a.s.profileNames()
		}
		p := Profile{Name: name, Server: strings.TrimSpace(srv), KeyEnc: protect(strings.TrimSpace(key)), AdminEnc: protect(strings.TrimSpace(admin)), SkipSSL: skip}
		if i := a.s.findProfile(name); i >= 0 {
			a.s.Profiles[i] = p
		} else {
			a.s.Profiles = append(a.s.Profiles, p)
		}
		a.s.Profile = name
		a.saveNow()
		return a.s.profileNames()
	})
	b("appProfileLoad", func(name string) map[string]any {
		i := a.s.findProfile(name)
		if i < 0 {
			return nil
		}
		p := a.s.Profiles[i]
		a.s.Profile = p.Name
		return map[string]any{"server": p.Server, "apiKey": unprotect(p.KeyEnc), "adminKey": unprotect(p.AdminEnc), "skipSSL": p.SkipSSL}
	})
	b("appProfileDelete", func(name string) []string {
		if i := a.s.findProfile(name); i >= 0 {
			a.s.Profiles = append(a.s.Profiles[:i], a.s.Profiles[i+1:]...)
			a.s.Profile = ""
			a.saveNow()
		}
		return a.s.profileNames()
	})
	b("appPickFolder", func() { a.ui(func() { a.pick(true) }) })
	b("appPickZips", func() { a.ui(func() { a.pick(false) }) })
	b("appOpenKeys", func(srv string) {
		openPath(strings.TrimRight(strings.TrimSpace(srv), "/") + "/user-settings?isOpen=api-keys")
	})
	b("appOpenLog", func() { openPath(a.logFile) })
	// the files that failed, from the log of the current or last upload
	b("appCopyText", func(t string) bool { return setClipboard(t) == nil })
	b("appErrors", func() errorList { return readLogErrors(a.logFile, a.runPaths) })
	// a failed file in Explorer (the .zip, for a file inside one)
	b("appShowFile", func(p string) bool {
		p = diskPath(p)
		if _, err := os.Stat(p); err != nil {
			return false
		}
		showInFolder(p)
		return true
	})
	b("appOpenLogsDir", func() {
		_ = os.MkdirAll(logsDir(), 0o755)
		openPath(logsDir())
	})
	b("appCopyCommand", a.copyCommand)
	b("appStart", a.start)
	b("appStop", a.stop)
	b("appForceStop", func() {
		if a.run != nil && a.run.Running() {
			_ = a.run.Kill()
		}
	})
	b("appQuit", a.quit)
}

// --- dialogs -------------------------------------------------------------

func (a *app) lastDir() string {
	if n := len(a.s.Paths); n > 0 {
		return filepath.Dir(a.s.Paths[n-1])
	}
	return ""
}

func (a *app) pick(folders bool) {
	defer a.ui(func() {}) // wakes the queue if the dialog swallowed a wake-up
	defer func() {
		if r := recover(); r != nil {
			a.emit("alert", map[string]string{"msg": fmt.Sprint(r)})
		}
	}()
	var l []string
	var err error
	if folders {
		l, err = openDialog(a.hwnd, T("Choisir un dossier à envoyer"), a.lastDir(), true, nil, fileDialogRoleFolder)
	} else {
		l, err = openDialog(a.hwnd, T("Choisir les archives à envoyer"), a.lastDir(), false, []fileFilter{
			{T("Archives zip (*.zip)"), "*.zip"},
			{T("Tous les fichiers (*.*)"), "*.*"},
		}, fileDialogRoleZips)
	}
	if err != nil {
		a.emit("alert", map[string]string{"msg": err.Error()})
		return
	}
	if len(l) > 0 {
		a.emit("paths", l)
	}
}

// dropped receives the paths of files and folders dropped on the window.
func (a *app) dropped(paths []string) {
	var l []string
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			l = append(l, p)
		}
	}
	if len(l) > 0 {
		a.emit("paths", l)
	}
}

func (a *app) copyCommand(in Settings) map[string]string {
	s := a.setSettings(in, a.key, a.admin)
	c := *s
	if isMetaSource(c.Source) {
		c.Paths = []string{fbStagingDir(localDir(), c.Paths, c.fbOptions())}
	}
	exe, _, err := immichGoPath()
	if err != nil {
		exe = "immich-go.exe"
	}
	args, err := buildArgs(&c, filepath.Join(logsDir(), "immich-go.log"))
	if err != nil {
		return map[string]string{"err": err.Error()}
	}
	full := append([]string{args[0], args[1], "--server=" + c.Server, "--api-key=" + T("<ta clé>")}, args[2:]...)
	if c.Source == sourceImmich {
		full = append(full[:4:4], append([]string{"--from-server=" + c.FromServer, "--from-api-key=" + T("<clé du serveur d'origine>")}, full[4:]...)...)
	}
	if err := setClipboard(displayCommand(exe, full)); err != nil {
		return map[string]string{"err": err.Error()}
	}
	return map[string]string{"msg": T("Commande copiée dans le presse-papiers (la clé API y est masquée).")}
}

// --- upload ----------------------------------------------------------------

// start checks the settings and launches the upload; it returns an error
// message for the page, or "".
func (a *app) start(in Settings, key, admin string) string {
	if a.busy() {
		return ""
	}
	s := a.setSettings(in, key, admin)
	if s.Server == "" || a.key == "" {
		return T("Renseigne l'adresse du serveur et la clé API.")
	}
	if s.Source == sourceImmich {
		if strings.TrimSpace(s.FromKey) == "" {
			return T("Renseigne la clé API du serveur Immich d'origine.")
		}
	} else {
		for _, p := range s.Paths {
			if _, err := os.Stat(p); err != nil {
				return Tf("Introuvable :\n%s", p)
			}
		}
	}
	if _, err := buildArgs(s, "x.log"); err != nil {
		return err.Error()
	}
	run := *s
	a.runSettings, a.runKey, a.runAdmin = &run, a.key, a.admin
	a.lastProgress = Progress{}
	a.fbDir = ""
	a.logFile = ""
	a.emit("start", nil)
	keepAwake(true)
	a.tb.state(TaskbarIndeterminate)
	mode := "Envoi lancé le %s"
	if run.DryRun {
		mode = "Simulation lancée le %s"
	}
	a.appendLine(Tf(mode, time.Now().Format(T("02/01/2006 à 15:04:05"))))

	if !isMetaSource(run.Source) {
		a.launch(&run)
		return ""
	}

	// Facebook, Instagram: convert the export first, then upload the converted copy.
	opts := run.fbOptions()
	dest := fbStagingDir(localDir(), run.Paths, opts)
	cleanOldStaging(localDir(), dest)
	ctx, cancel := context.WithCancel(context.Background())
	a.prepCancel = cancel
	a.emit("state", a.state())
	a.emit("prep", map[string]any{"done": 0, "total": 0, "msg": Tf("Lecture de l'export %s…", opts.name())})
	a.appendLine(Tf("Préparation de l'export %s (copie temporaire avec les dates) :", opts.name()))
	a.appendLine("  " + dest)
	go func() {
		last := time.Time{}
		rep, err := prepareFacebook(ctx, run.Paths, dest, opts, freeSpace, func(done, total int, msg string) {
			if now := time.Now(); now.Sub(last) > 100*time.Millisecond || done == total {
				last = now
				a.emit("prep", map[string]any{"done": done, "total": total, "msg": msg})
				a.ui(func() {
					if total > 0 {
						a.tb.state(TaskbarNormal)
						a.tb.value(done, total)
					}
				})
			}
		})
		a.ui(func() { a.prepared(ctx, cancel, &run, dest, opts, rep, err) })
	}()
	return ""
}

func (a *app) prepared(ctx context.Context, cancel context.CancelFunc, s *Settings, dest string, opts FBOptions, rep FBReport, err error) {
	a.prepCancel = nil
	cancel()
	if err != nil {
		text := Tf("Échec de la préparation de l'export %s.", opts.name())
		alert := err.Error()
		if ctx.Err() != nil {
			text, alert = T("Préparation annulée."), ""
			a.appendLine(T("— Préparation annulée."))
		} else {
			a.appendLine("— " + err.Error())
		}
		a.flushNow()
		a.emit("done", map[string]any{"ok": false, "text": text, "alert": alert})
		a.ended(false)
		if a.closeAfter {
			a.allowClose = true
			a.postClose()
		}
		return
	}
	if a.closeAfter {
		a.allowClose = true
		a.postClose()
		return
	}
	if rep.Reused {
		a.appendLine(T("  Copie déjà prête, réutilisée."))
	}
	if opts.Instagram {
		a.appendLine(Tf("  %d fichiers (%s), dont %d des messages privés, %d datés.",
			rep.Media, humanBytes(rep.Bytes), rep.Messenger, rep.WithDate))
	} else {
		a.appendLine(Tf("  %d fichiers (%s), dont %d de Messenger, %d datés, %d albums.",
			rep.Media, humanBytes(rep.Bytes), rep.Messenger, rep.WithDate, rep.Albums))
	}
	if rep.Unmatched > 0 && !opts.Unmatched {
		a.appendLine(Tf("  %d fichiers sans date dans l'export, laissés de côté (option dans « Albums et tags »).", rep.Unmatched))
	}
	if rep.Duplicates > 0 {
		a.appendLine(Tf("  %d fichiers en double ignorés (un même .zip ajouté deux fois ?).", rep.Duplicates))
	}
	if rep.Skipped > 0 {
		if opts.Instagram {
			a.appendLine(Tf("  %d fichiers ignorés (logos, audio ou messages privés désactivés).", rep.Skipped))
		} else {
			a.appendLine(Tf("  %d fichiers ignorés (GIF, autocollants, audio, pièces jointes ou Messenger désactivé).", rep.Skipped))
		}
	}
	a.appendLine("")
	a.fbDir = dest
	fs := *s
	fs.Paths = []string{dest}
	a.launch(&fs)
}

// launch starts immich-go for s (for Facebook, s.Paths is the converted copy).
func (a *app) launch(s *Settings) {
	_ = os.MkdirAll(logsDir(), 0o755)
	logFile := filepath.Join(logsDir(), "immich-go_"+time.Now().Format("2006-01-02_15-04-05")+".log")
	fail := func(msg string) {
		a.appendLine("— " + msg)
		a.flushNow()
		a.emit("done", map[string]any{"ok": false, "text": T("Échec : voir le détail ci-dessous et dans le journal."), "alert": msg})
		a.ended(false)
	}
	args, err := buildArgs(s, logFile)
	if err != nil {
		fail(err.Error())
		return
	}
	exe, _, err := immichGoPath()
	if err != nil {
		fail(Tf("immich-go est introuvable :\n%s", err.Error()))
		return
	}
	env := []string{
		"IMMICH_GO_UPLOAD_SERVER=" + s.Server,
		"IMMICH_GO_UPLOAD_API_KEY=" + a.runKey,
	}
	if a.runAdmin != "" {
		env = append(env, "IMMICH_GO_UPLOAD_ADMIN_API_KEY="+a.runAdmin)
	}
	if s.Source == sourceImmich {
		env = append(env,
			"IMMICH_GO_UPLOAD_FROM_IMMICH_FROM_SERVER="+strings.TrimSpace(s.FromServer),
			"IMMICH_GO_UPLOAD_FROM_IMMICH_FROM_API_KEY="+strings.TrimSpace(s.FromKey))
	}
	a.logFile = logFile
	a.runPaths = append([]string(nil), s.Paths...)
	a.appendLine("> " + displayCommand(filepath.Base(exe), args))
	a.appendLine("")

	r, err := startRun(exe, args, env, RunCallbacks{
		Line: a.appendLine,
		Progress: func(p Progress) {
			a.ui(func() {
				a.lastProgress = p
				a.emit("progress", map[string]int{"immichPct": p.ImmichPct, "found": p.Found, "uploaded": p.Uploaded, "errors": p.Errors})
			})
		},
		Done: func(r *Run) { a.ui(func() { a.finished(r) }) },
	})
	if err != nil {
		fail(Tf("Impossible de lancer immich-go :\n%s", err.Error()))
		return
	}
	a.run = r
	a.tb.state(TaskbarIndeterminate)
	a.emit("state", a.state())
	a.emit("status", map[string]string{"text": T("Connexion au serveur…")})
}

func (a *app) stop() {
	if a.prepCancel != nil {
		a.prepCancel()
		a.emit("status", map[string]string{"text": T("Arrêt en cours…")})
		return
	}
	r := a.run
	if r == nil || !r.Running() || r.Stopping() {
		return
	}
	if err := r.Interrupt(); err != nil {
		a.appendLine(Tf("Arrêt propre impossible (%s).", err.Error()))
		_ = r.Kill()
		return
	}
	a.appendLine("")
	a.appendLine(T("— Arrêt demandé : immich-go termine les fichiers en cours et relance les tâches d'Immich…"))
	a.emit("state", a.state())
	a.emit("status", map[string]string{"text": T("Arrêt en cours, les fichiers en route se terminent…")})
}

func (a *app) finished(r *Run) {
	a.flushNow()
	s := a.runSettings
	p := a.lastProgress
	dry := s != nil && s.DryRun
	done := map[string]any{"ok": false}

	// immich-go's own count, also when it stopped on errors
	rep := makeReport(r.Events)
	if rep != nil && !r.Killed() {
		done["report"] = rep
		a.appendLine("")
		for _, l := range rep.lines(dry) {
			a.appendLine(l)
		}
		a.appendLine("")
	}

	switch {
	case r.Killed():
		done["text"] = Tf("Arrêt forcé.   %d fichiers envoyés.", p.Uploaded)
		a.appendLine(T("— immich-go a été arrêté de force."))
		if s != nil && s.PauseJobs && !s.DryRun {
			a.resumeAfterKill(s)
		}
	case r.Stopping():
		done["text"] = Tf("Arrêté.   %d fichiers envoyés, relance possible à tout moment.", p.Uploaded)
		a.appendLine(T("— Arrêté."))
	case r.ExitErr != nil && rep != nil && rep.Errors > 0 && s != nil && s.OnErrors == 0:
		// "on errors: stop": immich-go stopped at the first one
		done["text"] = Tf("Arrêté à la première erreur : %d envoyés, %d déjà dans Immich.", rep.Uploaded, rep.Already)
		a.appendLine(T("— Arrêté à la première erreur. Relancer l'envoi reprend là où il s'est arrêté."))
		done["errorsIntro"] = T("L'envoi s'est arrêté à la première erreur, comme le demande le réglage Avancé → « En cas d'erreur ». Relancer l'envoi reprend là où il s'est arrêté : ce qui est déjà dans Immich est sauté. Choisis « Continuer » pour aller jusqu'au bout malgré les erreurs.")
	case r.ExitErr != nil && rep != nil && rep.Errors > 0:
		// immich-go ends in error as soon as one file failed
		done["text"] = Tf("Terminé avec %d erreurs : %d envoyés, %d déjà dans Immich.", rep.Errors, rep.Uploaded, rep.Already)
		a.appendLine(T("— Terminé, avec des erreurs. Relancer l'envoi réessaie seulement ce qui manque."))
	case r.ExitErr != nil:
		done["text"] = T("Échec : voir le détail ci-dessous et dans le journal.")
		a.appendLine(Tf("— immich-go s'est arrêté sur une erreur (%s).", r.ExitErr.Error()))
		if !a.closeAfter {
			done["alert"] = T("L'envoi s'est arrêté sur une erreur.\nLe détail est dans la fenêtre et dans le journal.")
		}
	default:
		done["ok"] = true
		switch {
		case rep != nil && dry:
			done["text"] = Tf("Simulation terminée : %d seraient envoyés, %d déjà dans Immich, %d erreurs.", rep.Uploaded, rep.Already, rep.Errors)
		case rep != nil:
			done["text"] = Tf("Terminé : %d envoyés, %d déjà dans Immich, %d erreurs.", rep.Uploaded, rep.Already, rep.Errors)
		case dry:
			done["text"] = Tf("Simulation terminée : %d fichiers trouvés, %d seraient envoyés, %d erreurs.", p.Found, p.Uploaded, p.Errors)
		default:
			done["text"] = Tf("Terminé : %d fichiers trouvés, %d envoyés, %d erreurs.", p.Found, p.Uploaded, p.Errors)
		}
		a.appendLine(T("— Terminé."))
		if a.fbDir != "" && !dry {
			if os.RemoveAll(a.fbDir) == nil {
				a.appendLine(T("— Copie temporaire de l'export supprimée."))
			}
			a.fbDir = ""
		}
	}
	// the failed files: the page opens their list by itself
	if rep != nil && rep.Errors > 0 && !r.Killed() {
		done["errors"] = rep.Errors
		if done["errorsIntro"] == nil {
			done["errorsIntro"] = T("Ces fichiers n'ont pas pu être envoyés. Relancer l'envoi réessaie seulement ceux-là : le reste est déjà dans Immich.")
		}
		done["showErrors"] = !a.closeAfter
	}
	a.flushNow()
	a.emit("done", done)
	a.emit("state", a.state())
	a.ended(done["ok"] == true || (r.Stopping() && !r.Killed()))

	if a.closeAfter {
		a.allowClose = true
		a.postClose()
	}
}

// ended releases what a run holds: the computer may sleep again, and the
// taskbar button tells how it went (red on failure) and blinks if the
// window is in the background.
func (a *app) ended(ok bool) {
	keepAwake(false)
	if ok {
		a.tb.state(TaskbarNone)
	} else {
		a.tb.state(TaskbarError)
		a.tb.value(1, 1)
	}
	flash(a.hwnd)
}

func (a *app) resumeAfterKill(s *Settings) {
	key := a.runAdmin
	if key == "" {
		key = a.runKey
	}
	a.appendLine(T("— Relance des tâches d'Immich mises en pause…"))
	go func() {
		if err := resumeJobs(s.Server, key, s.SkipSSL); err != nil {
			a.appendLine(Tf("  Échec, à relancer dans Immich (Administration → Tâches) :\n%s", err.Error()))
		} else {
			a.appendLine(T("  Tâches relancées."))
		}
	}()
}

// quit is called once the user confirmed closing during an upload.
func (a *app) quit() {
	if !a.busy() {
		a.allowClose = true
		a.postClose()
		return
	}
	if a.closeAfter {
		return
	}
	a.closeAfter = true
	a.saveNow()
	a.emit("status", map[string]string{"text": T("Arrêt en cours avant de quitter…")})
	if a.prepCancel != nil {
		a.prepCancel()
		return
	}
	r := a.run
	if !r.Stopping() {
		if err := r.Interrupt(); err != nil {
			_ = r.Kill()
		}
	}
	go func() {
		if !r.Wait(60 * time.Second) {
			_ = r.Kill()
		}
	}()
}

// --- journal -----------------------------------------------------------------

func (a *app) appendLine(line string) {
	a.pendingMu.Lock()
	a.pending = append(a.pending, strings.Split(line, "\n")...)
	schedule := !a.flushing
	a.flushing = true
	a.pendingMu.Unlock()
	if schedule {
		go func() {
			time.Sleep(150 * time.Millisecond)
			a.flushNow()
		}()
	}
}

func (a *app) flushNow() {
	a.pendingMu.Lock()
	lines := a.pending
	a.pending = nil
	a.flushing = false
	a.pendingMu.Unlock()
	if len(lines) > 0 {
		a.emit("log", map[string]any{"lines": lines})
	}
}
