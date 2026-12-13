package main

// The end-of-run report, from the counts immich-go prints at the end
// (internal/fileevent, "Event Report").

type runReport struct {
	Uploaded    int `json:"uploaded"`    // new files on the server
	Upgraded    int `json:"upgraded"`    // a better version replaced the server's
	Already     int `json:"already"`     // already on the server
	LocalDup    int `json:"localDup"`    // the same file twice in what was sent
	Filtered    int `json:"filtered"`    // left out by the filters
	Unsupported int `json:"unsupported"` // not a photo or video Immich takes
	Errors      int `json:"errors"`
	Albums      int `json:"albums"`  // additions to albums
	Stacked     int `json:"stacked"` // files grouped in stacks
}

func makeReport(ev map[string]int) *runReport {
	if len(ev) == 0 {
		return nil
	}
	return &runReport{
		Uploaded:    ev["uploaded successfully"],
		Upgraded:    ev["server asset upgraded"],
		Already:     ev["server has duplicate"] + ev["discarded server better"],
		LocalDup:    ev["discarded local duplicate"],
		Filtered:    ev["discarded filtered"] + ev["discarded not selected"],
		Unsupported: ev["discarded unsupported"] + ev["discarded banned"],
		Errors:      ev["upload failed"] + ev["server error"] + ev["file access error"] + ev["incomplete processing"],
		Albums:      ev["added to album"],
		Stacked:     ev["stacked"],
	}
}

// lines gives the report in words, for the activity panel.
func (r *runReport) lines(dry bool) []string {
	sent := "  Envoyés : %d"
	if dry {
		sent = "  Seraient envoyés : %d"
	}
	l := []string{T("Bilan :"), Tf(sent, r.Uploaded)}
	add := func(n int, f string) {
		if n > 0 {
			l = append(l, Tf(f, n))
		}
	}
	add(r.Already, "  Déjà dans Immich, laissés tels quels : %d")
	add(r.Upgraded, "  Remplacés par une meilleure version : %d")
	add(r.LocalDup, "  En double dans ce que tu as choisi : %d")
	add(r.Filtered, "  Écartés par les filtres : %d")
	add(r.Unsupported, "  Non pris en charge par Immich : %d")
	add(r.Albums, "  Ajouts à des albums : %d")
	add(r.Stacked, "  Regroupés en piles : %d")
	if r.Errors > 0 {
		l = append(l, Tf("  Erreurs : %d (le détail est dans le journal)", r.Errors))
	} else {
		l = append(l, T("  Aucune erreur."))
	}
	return l
}
