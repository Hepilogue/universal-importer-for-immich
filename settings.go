//go:build windows

package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Settings is everything the window remembers between two launches.
// API keys are stored encrypted with DPAPI (tied to the Windows account).
type Settings struct {
	Server        string   `json:"server"`
	APIKeyEnc     string   `json:"apiKey"`
	AdminKeyEnc   string   `json:"adminKey"`
	SkipSSL       bool     `json:"skipSSL"`
	Source        int      `json:"source"`
	Paths         []string `json:"paths"`
	AlbumMode     int      `json:"albumMode"`
	IntoAlbum     string   `json:"intoAlbum"`
	FolderAsTags  bool     `json:"folderAsTags"`
	Recursive     bool     `json:"recursive"`
	IgnoreSidecar bool     `json:"ignoreSidecar"`
	Memories      bool     `json:"memories"`
	AlbumPicasa   bool     `json:"albumPicasa"`

	SyncAlbums     bool   `json:"syncAlbums"`
	FromAlbum      string `json:"fromAlbum"`
	UntitledAlbums bool   `json:"untitledAlbums"`
	PartnerAlbum   string `json:"partnerAlbum"`
	IncArchived    bool   `json:"incArchived"`
	IncPartner     bool   `json:"incPartner"`
	IncTrashed     bool   `json:"incTrashed"`
	IncUnmatched   bool   `json:"incUnmatched"`
	PeopleTag      bool   `json:"peopleTag"`
	TakeoutTag     bool   `json:"takeoutTag"`

	IncludeType int    `json:"includeType"`
	DateRange   string `json:"dateRange"`
	IncludeExt  string `json:"includeExt"`
	ExcludeExt  string `json:"excludeExt"`
	HeicJpeg    int    `json:"heicJpeg"`
	RawJpeg     int    `json:"rawJpeg"`
	Burst       int    `json:"burst"`
	Epson       bool   `json:"epson"`

	Tags       string `json:"tags"`
	SessionTag bool   `json:"sessionTag"`
	PauseJobs  bool   `json:"pauseJobs"`
	Overwrite  bool   `json:"overwrite"`
	Concurrent int    `json:"concurrent"`
	OnErrors   int    `json:"onErrors"`
	LogLevel   int    `json:"logLevel"`
	DryRun     bool   `json:"dryRun"`
	Lang       string `json:"lang"`

	FbAlbums          bool `json:"fbAlbums"`
	FbMessenger       bool `json:"fbMessenger"`
	FbMessengerAlbums bool `json:"fbMessengerAlbums"`
	FbUnmatched       bool `json:"fbUnmatched"`
	FbTag             bool `json:"fbTag"`
	IgMessages        bool `json:"igMessages"`
	IgMessageAlbums   bool `json:"igMessageAlbums"`
	IgUnmatched       bool `json:"igUnmatched"`
	IgTag             bool `json:"igTag"`

	// another Immich server as source (from-immich); FromKey is only in
	// memory and in the page, FromKeyEnc on disk.
	FromServer    string `json:"fromServer"`
	FromKey       string `json:"fromKey"`
	FromKeyEnc    string `json:"fromKeyEnc"`
	FromSkipSSL   bool   `json:"fromSkipSSL"`
	FromAlbums    string `json:"fromAlbums"`
	FromFavorite  bool   `json:"fromFavorite"`
	FromPartners  bool   `json:"fromPartners"`
	FromArchived  bool   `json:"fromArchived"`
	FromNoAlbum   bool   `json:"fromNoAlbum"`
	FromMinRating int    `json:"fromMinRating"`

	CheckUpdates bool `json:"checkUpdates"`

	// Version of these settings, for one-time changes of a default
	Version int `json:"settingsVersion"`

	// saved servers; the page only sees their names (app.go)
	Profiles []Profile `json:"profiles"`
	Profile  string    `json:"profile"` // name of the one in use, if any
}

// Profile is a saved Immich server with its keys (encrypted with DPAPI).
type Profile struct {
	Name     string `json:"name"`
	Server   string `json:"server"`
	KeyEnc   string `json:"apiKey"`
	AdminEnc string `json:"adminKey"`
	SkipSSL  bool   `json:"skipSSL"`
}

func (s *Settings) profileNames() []string {
	l := []string{}
	for _, p := range s.Profiles {
		l = append(l, p.Name)
	}
	return l
}

func (s *Settings) findProfile(name string) int {
	for i, p := range s.Profiles {
		if strings.EqualFold(p.Name, strings.TrimSpace(name)) {
			return i
		}
	}
	return -1
}

func defaultSettings() *Settings {
	return &Settings{
		Recursive:         true,
		AlbumPicasa:       true,
		SyncAlbums:        true,
		IncArchived:       true,
		IncPartner:        true,
		PeopleTag:         true,
		TakeoutTag:        true,
		PauseJobs:         true,
		Concurrent:        16,
		LogLevel:          1, // INFO
		FbAlbums:          true,
		FbMessenger:       true,
		FbMessengerAlbums: true,
		FbTag:             true,
		IgMessages:        true,
		IgTag:             true,
		CheckUpdates:      true,
		OnErrors:          1, // continue: the failed files are listed at the end
		Version:           settingsVersion,
	}
}

// settingsVersion 2: "on errors" became "continue" by default. One error
// (even a false one, see patches/) stopped a whole upload of thousands of
// files, and the failed files are now listed at the end.
const settingsVersion = 2

func appDataDir() string {
	base, err := os.UserConfigDir() // %AppData%
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "UniversalImporterForImmich")
}

func settingsPath() string { return filepath.Join(appDataDir(), "settings.json") }

func loadSettings() *Settings {
	s := defaultSettings()
	b, err := os.ReadFile(settingsPath())
	if err != nil {
		// settings of the test versions, named "Immich-Go GUI" then "Lifeboat"
		for _, name := range []string{"ImmichLifeboat", "ImmichGoGUI"} {
			if b, err = os.ReadFile(filepath.Join(filepath.Dir(appDataDir()), name, "settings.json")); err == nil {
				break
			}
		}
		if err != nil {
			return s
		}
	}
	s.Version = 0
	_ = json.Unmarshal(b, s)
	if s.Version < 2 {
		s.OnErrors = 1
	}
	s.Version = settingsVersion
	s.FromKey = unprotect(s.FromKeyEnc)
	if s.Concurrent < 1 || s.Concurrent > 20 {
		s.Concurrent = 16
	}
	return s
}

func (s *Settings) save() error {
	if err := os.MkdirAll(appDataDir(), 0o700); err != nil {
		return err
	}
	c := *s
	c.FromKeyEnc, c.FromKey = protect(s.FromKey), ""
	b, err := json.MarshalIndent(&c, "", "  ")
	if err != nil {
		return err
	}
	tmp := settingsPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, settingsPath())
}

// --- DPAPI -------------------------------------------------------------

func protect(plain string) string {
	if plain == "" {
		return ""
	}
	in := []byte(plain)
	inBlob := windows.DataBlob{Size: uint32(len(in)), Data: &in[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&inBlob, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return ""
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return base64.StdEncoding.EncodeToString(unsafe.Slice(out.Data, out.Size))
}

func unprotect(enc string) string {
	if enc == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(raw) == 0 {
		return ""
	}
	inBlob := windows.DataBlob{Size: uint32(len(raw)), Data: &raw[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&inBlob, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return ""
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return string(unsafe.Slice(out.Data, out.Size))
}

// fbOptions are the options of the Meta export chosen as source.
func (s *Settings) fbOptions() FBOptions {
	if s.Source == sourceInstagram {
		return FBOptions{
			Instagram:       true,
			Messenger:       s.IgMessages,
			MessengerAlbums: s.IgMessageAlbums,
			Unmatched:       s.IgUnmatched,
		}
	}
	return FBOptions{
		Albums:          s.FbAlbums,
		Messenger:       s.FbMessenger,
		MessengerAlbums: s.FbMessengerAlbums,
		Unmatched:       s.FbUnmatched,
	}
}

// freeSpace returns the free bytes on the disk holding dir (0 if unknown).
func freeSpace(dir string) int64 {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(p, &free, nil, nil) != nil {
		return 0
	}
	return int64(free)
}
