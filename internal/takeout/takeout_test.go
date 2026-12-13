// SPDX-License-Identifier: GPL-3.0-or-later

package takeout

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDeriveTypicalCapture(t *testing.T) {
	raw := "https://takeout-download.usercontent.google.com/download/takeout-20260818T182058Z-3-001.tgz?j=abc-uuid&user=12345&i=38&authuser=0"
	tmpl, err := Derive(raw)
	if err != nil {
		t.Fatal(err)
	}
	if tmpl.JobID != "abc-uuid" {
		t.Errorf("JobID = %q", tmpl.JobID)
	}
	if tmpl.CapturedName != "takeout-20260818T182058Z-3-001.tgz" {
		t.Errorf("CapturedName = %q", tmpl.CapturedName)
	}
	if !tmpl.HasIndex || tmpl.CapturedIndex != 38 {
		t.Errorf("HasIndex=%v CapturedIndex=%d", tmpl.HasIndex, tmpl.CapturedIndex)
	}
	if err := tmpl.SelfCheck(); err != nil {
		t.Errorf("SelfCheck: %v", err)
	}

	got := tmpl.BuildURL("takeout-20260818T182058Z-7-014.tgz", 90)
	want := "https://takeout-download.usercontent.google.com/download/takeout-20260818T182058Z-7-014.tgz?j=abc-uuid&user=12345&i=90&authuser=0"
	if got != want {
		t.Errorf("BuildURL\n got %s\nwant %s", got, want)
	}
}

func TestBuildURLPreservesQueryOrderAndEncoding(t *testing.T) {
	raw := "https://host.example/download/x-001.tgz?zz=first&j=a%2Bb&i=0&aa=last"
	tmpl, err := Derive(raw)
	if err != nil {
		t.Fatal(err)
	}
	got := tmpl.BuildURL("x-005.tgz", 4)
	want := "https://host.example/download/x-005.tgz?zz=first&j=a%2Bb&i=4&aa=last"
	if got != want {
		t.Errorf("BuildURL\n got %s\nwant %s", got, want)
	}
	if err := tmpl.SelfCheck(); err != nil {
		t.Errorf("SelfCheck: %v", err)
	}
}

func TestBuildURLWithoutIndexParam(t *testing.T) {
	tmpl, err := Derive("https://host.example/download/x-001.tgz?j=abc")
	if err != nil {
		t.Fatal(err)
	}
	if tmpl.HasIndex {
		t.Error("HasIndex should be false")
	}
	if got, want := tmpl.BuildURL("x-003.tgz", -1), "https://host.example/download/x-003.tgz?j=abc"; got != want {
		t.Errorf("BuildURL = %s, want %s", got, want)
	}
}

func TestDeriveRedirectURL(t *testing.T) {
	_, err := Derive("https://takeout.google.com/settings/takeout/download?j=abc&i=0")
	if !errors.Is(err, ErrRedirectURL) {
		t.Errorf("err = %v, want ErrRedirectURL", err)
	}
}

func TestDeriveRejectsNonArchiveURL(t *testing.T) {
	for _, raw := range []string{
		"https://host.example/download/readme.txt",
		"https://host.example/download/",
		"ftp://host.example/x-001.tgz",
	} {
		if _, err := Derive(raw); err == nil {
			t.Errorf("Derive(%q) succeeded, want error", raw)
		}
	}
}

func TestValidFilenameRejectsTraversal(t *testing.T) {
	bad := []string{
		`evil\..\..\x-001.tgz`, // encoded backslashes decoded into the path
		"../x-001.tgz",
		"a/b-001.tgz",
		"x:alt-001.tgz",
		".hidden-001.tgz",
		"..",
		"",
		strings.Repeat("a", 256),
		strings.Repeat("あ", 81), // 243 bytes
		"\xff-001.iso",
		// what Windows forbids or drops
		"quote\"d-001.iso",
		"star*-001.iso",
		"pipe|-001.iso",
		"what?-001.iso",
		"a<b-001.iso",
		"trailing dot.",
		"trailing space ",
		" leading space-001.iso",
		"NUL.mbox",
		"con",
		"nul .txt",
		"COM1.tar.gz",
		"LPT¹.iso",
		"CONOUT$",
		// what would hide what the name says
		"tab\there-001.iso",
		"new\nline-001.iso",
		"del\x7f-001.iso",
		"bidi\u202egpj.exe",
		"zero\u200bwidth-001.iso",
		"line\u2028sep-001.iso",
		// a list separator the summary's parser would have stripped
		",comma-001.iso",
		"、comma-001.iso",
		// carryout's own files, which a download would overwrite
		"carryout.json",
		"carryout.json.bak",
		"Carryout.Lock",
		"cookies.txt",
		"cookies.txt.tmp",
		"coo\u212Aies.txt", // a Kelvin sign: cookies.txt on macOS
		"cookie\u017F.txt", // a long s
	}
	for _, name := range bad {
		if ValidFilename(name) {
			t.Errorf("ValidFilename(%q) = true, want false", name)
		}
	}
	good := []string{
		"takeout-20260818T182058Z-3-001.tgz",
		"takeout-20260818T182058Z-001.zip",
		"x-001.tar.gz",
		"codex-forza.horizon.3-010.iso",
		"E5D59A6AA6DCA41E-00-00-001.mrimg",
		"carryout-001.iso",
		"a..b-001.iso",
		"All mail Including Spam and Trash-002.mbox",
		"Alle e-mail, inclusief e-mails in de mappen _Spam_ en _Prullenbak_-002.mbox",
		"すべてのメール-002.mbox",
		"Cafe\u0301 (2019) [final]-002.iso",
		"vacation \U0001F468\u200d\U0001F469\u200d\U0001F467-002.mp4",
		"-dash-002.iso",
		"Con artist-002.iso",
		"NULL-002.iso",
		strings.Repeat("あ", 80), // 240 bytes
	}
	for _, name := range good {
		if !ValidFilename(name) {
			t.Errorf("ValidFilename(%q) = false, want true", name)
		}
	}
}

func TestIsArchiveName(t *testing.T) {
	for name, want := range map[string]bool{
		"takeout-20260818T182058Z-3-001.tgz": true,
		"x-001.zip":                          true,
		"codex-forza.horizon.3-010.iso":      false,
		"x-001.exe":                          false,
		"../x-001.tgz":                       false,
	} {
		if got := IsArchiveName(name); got != want {
			t.Errorf("IsArchiveName(%q) = %v, want %v", name, got, want)
		}
	}
}

// unarchivedSummary mirrors an export where Takeout serves some large files
// as-is: they appear in the summary under their own names, and each holds a
// slot in the i= index.
const unarchivedSummary = "Downloadable Zips: takeout-20261127T081357Z-10-001.zip (Number of times already downloaded: 0), " +
	"takeout-20261127T081357Z-10-002.zip (Number of times already downloaded: 1), " +
	"Forza.Horizon.4.Ultimate.Edition-LOOTBOX-009.zip (Number of times already downloaded: 2), " +
	"codex-forza.horizon.3-010.iso (Number of times already downloaded: 0), " +
	"takeout-20261127T081357Z-1-001.zip (Number of times already downloaded: 0), " +
	"E5D59A6AA6DCA41E-00-00-001.mrimg (Number of times already downloaded: 0), " +
	"takeout-20261127T081357Z-8-001.zip (Number of times already downloaded: 0)"

func TestParseInventoryKeepsUnarchivedFiles(t *testing.T) {
	entries, err := ParseInventory(unarchivedSummary)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name       string
		downloaded int
		unarchived bool
	}{
		{"takeout-20261127T081357Z-10-001.zip", 0, false},
		{"takeout-20261127T081357Z-10-002.zip", 1, false},
		{"Forza.Horizon.4.Ultimate.Edition-LOOTBOX-009.zip", 2, true},
		{"codex-forza.horizon.3-010.iso", 0, true},
		{"takeout-20261127T081357Z-1-001.zip", 0, false},
		{"E5D59A6AA6DCA41E-00-00-001.mrimg", 0, true},
		{"takeout-20261127T081357Z-8-001.zip", 0, false},
	}
	if len(entries) != len(want) {
		t.Fatalf("parsed %d entries, want %d: %+v", len(entries), len(want), entries)
	}
	for i, w := range want {
		e := entries[i]
		if e.Filename != w.name || e.Downloaded != w.downloaded || e.Unarchived != w.unarchived {
			t.Errorf("entries[%d] = %+v, want %+v", i, e, w)
		}
	}

	tmpl, err := Derive("https://host.example/download/takeout-20261127T081357Z-10-001.zip?j=x&i=0")
	if err != nil {
		t.Fatal(err)
	}
	if err := Calibrate(entries, tmpl); err != nil {
		t.Fatal(err)
	}
	if entries[4].Index != 4 {
		t.Errorf("-1-001 index = %d, want 4 (after the two unarchived files)", entries[4].Index)
	}

	if GroupSummaryIsGrouped(entries[2:4]) {
		t.Error("unarchived files alone counted as a grouped export")
	}
	sum := GroupSummary(entries)
	for _, s := range []string{"7 files in 3 groups", "3 served unarchived", `"codex-forza.horizon.3-010.iso"`} {
		if !strings.Contains(sum, s) {
			t.Errorf("GroupSummary = %q, missing %q", sum, s)
		}
	}
}

func TestParseInventoryRefusesUnusableSummaryEntry(t *testing.T) {
	text := "Downloadable Zips: takeout-x-1-001.zip (Number of times already downloaded: 0), " +
		"My Video?-002.mp4 (Number of times already downloaded: 0), " +
		"takeout-x-1-002.zip (Number of times already downloaded: 0)"
	if _, err := ParseInventory(text); err == nil || !strings.Contains(err.Error(), "misnumber") {
		t.Fatalf("err = %v, want refusal rather than a silently skipped entry", err)
	}
}

// dutchSummary is the export of issue #15 as a Dutch Takeout page shows it:
// the counters aren't in English, and Gmail's mailbox, served unarchived,
// has spaces and a comma in its name.
const dutchSummary = "Overzicht van export\nDownloadbare zips: " +
	"takeout-20261209T101608Z-1-001.zip (Aantal keer al gedownload: 0), " +
	"takeout-20261209T101608Z-1-002.zip (Aantal keer al gedownload: 0), " +
	"Alle e-mail, inclusief e-mails in de mappen _Spam_ en _Prullenbak_-002.mbox (Aantal keer al gedownload: 1), " +
	"takeout-20261209T101608Z-2-001.zip (Aantal keer al gedownload: 0), " +
	"takeout-20261209T101608Z-3-001.zip (Aantal keer al gedownload: 2)\n" +
	"Totale grootte van je export: 112,4 GB\n"

func TestParseInventoryLocalizedSummary(t *testing.T) {
	entries, err := ParseInventory(dutchSummary)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Filename: "takeout-20261209T101608Z-1-001.zip", Index: 0},
		{Filename: "takeout-20261209T101608Z-1-002.zip", Index: 1},
		{Filename: "Alle e-mail, inclusief e-mails in de mappen _Spam_ en _Prullenbak_-002.mbox", Index: 2, Downloaded: 1, Unarchived: true},
		{Filename: "takeout-20261209T101608Z-2-001.zip", Index: 3},
		{Filename: "takeout-20261209T101608Z-3-001.zip", Index: 4, Downloaded: 2},
	}
	tmpl, err := Derive("https://host.example/download/takeout-20261209T101608Z-1-001.zip?j=x&i=0")
	if err != nil {
		t.Fatal(err)
	}
	if err := Calibrate(entries, tmpl); err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(want) {
		t.Fatalf("parsed %d entries, want %d: %+v", len(entries), len(want), entries)
	}
	for i := range want {
		if entries[i] != want[i] {
			t.Errorf("entries[%d] = %+v, want %+v", i, entries[i], want[i])
		}
	}
	if got := tmpl.BuildURL(entries[2].Filename, entries[2].Index); got != "https://host.example/download/Alle%20e-mail,%20inclusief%20e-mails%20in%20de%20mappen%20_Spam_%20en%20_Prullenbak_-002.mbox?j=x&i=2" {
		t.Errorf("BuildURL = %s", got)
	}
}

func TestParseInventoryOtherLanguages(t *testing.T) {
	// The counter's wording is read off the paste, whatever the language;
	// these stand in for pages carryout has never seen.
	for label, c := range map[string]struct {
		text  string
		names []string
		count []int
	}{
		"French, no-break space before the colon": {
			"Fichiers téléchargeables : takeout-x-1-001.zip (Nombre de téléchargements\u00a0: 0), Tous les e-mails-002.mbox (Nombre de téléchargements\u00a0: 3)",
			[]string{"takeout-x-1-001.zip", "Tous les e-mails-002.mbox"}, []int{0, 3},
		},
		"Japanese, full-width punctuation": {
			"ダウンロード可能な ZIP ファイル：takeout-x-1-001.zip（ダウンロード済みの回数：1）、すべてのメール-002.mbox（ダウンロード済みの回数：0）",
			[]string{"takeout-x-1-001.zip", "すべてのメール-002.mbox"}, []int{1, 0},
		},
		"German, a line each": {
			"Herunterladbare ZIP-Dateien:\ntakeout-x-1-001.zip (Anzahl bisheriger Downloads: 0)\nAlle E-Mails-002.mbox (Anzahl bisheriger Downloads: 0)\n",
			[]string{"takeout-x-1-001.zip", "Alle E-Mails-002.mbox"}, []int{0, 0},
		},
		"Arabic digits": {
			"takeout-x-1-001.zip (عدد مرات التنزيل: ٣)، بريد-002.mbox (عدد مرات التنزيل: ٠)",
			[]string{"takeout-x-1-001.zip", "بريد-002.mbox"}, []int{-1, -1},
		},
		"English, every file unarchived": {
			counted("disk-001.iso") + ", " + counted("disk-002.iso"),
			[]string{"disk-001.iso", "disk-002.iso"}, []int{0, 0},
		},
		"saved page with an entity": {
			`<li><b>takeout-x-1-001.zip</b> (Number of times already downloaded: 0)</li><li><b>Tom &amp; Jerry-002.iso</b>&nbsp;(Number of times already downloaded: 0)</li>`,
			[]string{"takeout-x-1-001.zip", "Tom & Jerry-002.iso"}, []int{0, 0},
		},
		"byte-order mark": {
			"\uFEFF" + counted("disk-001.iso") + ", " + counted("takeout-x-1-001.zip"),
			[]string{"disk-001.iso", "takeout-x-1-001.zip"}, []int{0, 0},
		},
		// A full-width colon needs no space to end a label, but a name may
		// hold one: it's a label only before an archive name, which can't.
		"full-width colon in the first name": {
			"写真：2026-001.iso（ダウンロード済みの回数：0）、takeout-x-1-002.zip（ダウンロード済みの回数：0）",
			[]string{"写真：2026-001.iso", "takeout-x-1-002.zip"}, []int{0, 0},
		},
		// A count in a heading or a footer has no file's name before it.
		"German, a heading and a footer with counts": {
			"Herunterladbare Dateien (insgesamt: 2):\ntakeout-x-1-001.zip (Anzahl bisheriger Downloads: 0)\nAlle E-Mails-002.mbox (Anzahl bisheriger Downloads: 0)\nExport vom 13.12.2026 (Dateien: 2)\n",
			[]string{"takeout-x-1-001.zip", "Alle E-Mails-002.mbox"}, []int{0, 0},
		},
		"full-width label and colon in the first name": {
			"ファイル：写真：takeout-x-1-001.zip（ダウンロード済みの回数：0）",
			[]string{"takeout-x-1-001.zip"}, []int{0},
		},
	} {
		entries, err := ParseInventory(c.text)
		if err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		if len(entries) != len(c.names) {
			t.Errorf("%s: entries = %+v", label, entries)
			continue
		}
		for i, e := range entries {
			if e.Filename != c.names[i] || e.Downloaded != c.count[i] || e.Unarchived != !strings.HasPrefix(c.names[i], "takeout-") {
				t.Errorf("%s: entries[%d] = %+v, want %q downloaded %d", label, i, e, c.names[i], c.count[i])
			}
		}
	}
}

func TestParseInventoryRefusesUnreadableLocalizedSummary(t *testing.T) {
	one := "takeout-x-1-001.zip (Aantal keer al gedownload: 0)"
	for label, c := range map[string]struct{ text, want string }{
		// Without a colon, the note isn't recognizably a counter: read as a
		// plain list, the summary would lose the mailbox.
		"counter without a colon":        {"takeout-x-1-001.zip (0 keer gedownload), Alle e-mail-002.mbox (1 keer gedownload)", "doesn't recognize"},
		"counter in square brackets":     {"takeout-x-1-001.zip [Downloads: 0], All mail-002.mbox [Downloads: 0], takeout-x-1-003.zip [Downloads: 0]", "doesn't recognize"},
		"counter in lenticular brackets": {"takeout-x-1-001.zip【ダウンロード回数：0】、すべてのメール-002.mbox【ダウンロード回数：0】", "doesn't recognize"},
		// One file's note in a shape the others don't have: as page text
		// off the summary, it would drop out.
		"a note unlike the others": {"takeout-x-1-001.zip（ダウンロード済みの回数：0）\nAll mail-002.mbox [Downloads: 0]\ntakeout-x-1-003.zip（ダウンロード済みの回数：0）", `in "All mail-002.mbox [Downloads: 0]"`},
		"a note in a plain list":   {"takeout-x-1-001.zip\nAll mail-002.mbox [Downloads: 0]\ntakeout-x-1-003.zip", `in "All mail-002.mbox [Downloads: 0]"`},
		// Counter text in a name: cut there, one file would make two entries.
		"counter text in a name":        {"takeout-x-1-001.zip（ダウンロード済みの回数：0）、report（ダウンロード済みの回数：0）-002.iso（ダウンロード済みの回数：0）、takeout-x-1-003.zip（ダウンロード済みの回数：0）", `"-002.iso（ダウンロード済みの回数：0）" right after a download counter`},
		"counter text in the last name": {"takeout-x-1-001.zip（ダウンロード済みの回数：0）、report（ダウンロード済みの回数：0）-002.iso", `"-002.iso" right after a download counter`},
		// Parted from the counter before it by a space alone: counter text in
		// a name, or a list parted in a way carryout doesn't know.
		"counter text and a space in a name":  {"takeout-x-1-001.zip（回数：0）、report（回数：0） copy-002.iso（回数：0）、takeout-x-1-003.zip（回数：0）", `"copy-002.iso（回数：0）" right after a download counter`},
		"spaces alone between":                {counted("takeout-x-1-001.zip") + " " + counted("disk-002.iso"), `"disk-002.iso (Number of times already downloaded: 0)" right after a download counter`},
		"a note after a hyphenated extension": {"takeout-x-1-001.zip (Downloads: 0)\nmail-002.mbox-backup [Downloads: 0]\ntakeout-x-1-003.zip (Downloads: 0)", `in "mail-002.mbox-backup [Downloads: 0]"`},
		"a note after a decomposed extension": {"takeout-x-1-001.zip (Downloads: 0)\nmail-002.re\u0301sume\u0301 [Downloads: 0]\ntakeout-x-1-003.zip (Downloads: 0)", "in \"mail-002.re\u0301sume\u0301 [Downloads: 0]\""},
		"separator it doesn't know":           {one + " · takeout-x-1-002.zip (Aantal keer al gedownload: 0)", `"· takeout-x-1-002.zip (Aantal keer al gedownload: 0)" right after a download counter`},
		"cut in a counter":                    {one + "\nAlle e-mail-002.mbox (Aantal ke", "cut off"},
		"counter left open":                   {one + "\nAlle e-mail-002.mbox (Aantal keer al gedownload: 3", "cut off"},
		"cut in a full-width note":            {"takeout-x-1-001.zip（ダウンロード済みの回数：1）\nすべてのメール-002.mbox（ダウンロード", "cut off"},
		"cut in the first note":               {"takeout-x-1-001.zip（ダウンロード", "cut off"},
		// a summary saved in Windows-1252, or by Windows PowerShell's ">" (UTF-16)
		"not UTF-8":           {"takeout-x-1-001.zip (Nombre de t\xe9l\xe9chargements : 0), Caf\xe9-002.iso (Nombre de t\xe9l\xe9chargements : 0)", "isn't UTF-8"},
		"not UTF-8, label":    {"takeout-x-1-001.zip (T\xe9l\xe9chargements : 0), takeout-x-1-002.zip (T\xe9l\xe9chargements : 0)", "isn't UTF-8"},
		"UTF-16":              {"\xff\xfet\x00a\x00k\x00e\x00o\x00u\x00t\x00", "isn't UTF-8"},
		"label with no colon": {"Backup takeout-x-1-001.zip (Aantal keer al gedownload: 0)", `"Backup takeout-x-1-001.zip"`},
	} {
		if entries, err := ParseInventory(c.text); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: entries = %+v, err = %v, want an error with %q", label, entries, err, c.want)
		}
	}
}

func TestParseInventoryDetectsTruncatedUnarchivedEntry(t *testing.T) {
	cut := unarchivedSummary[:strings.Index(unarchivedSummary, "Forza")+10]
	if _, err := ParseInventory(cut); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("paste cut inside an unarchived name accepted: err = %v", err)
	}
}

// counted renders one export-summary entry.
func counted(name string) string {
	return name + " (Number of times already downloaded: 0)"
}

func TestParseInventoryRefusesAmbiguousSummary(t *testing.T) {
	// Each of these would otherwise register a wrong name, or drop an entry
	// and so misnumber every part after it.
	one := counted("takeout-x-1-001.zip")
	for label, c := range map[string]struct{ text, want string }{
		"same name twice":      {one + ", " + counted("backup-002.iso") + ", " + counted("takeout-x-2-001.zip") + ", " + counted("backup-002.iso"), "twice"},
		"names differ by case": {one + ", " + counted("Backup-002.iso") + ", " + counted("backup-002.iso"), "twice"},
		"Unicode case":         {one + ", " + counted("Straße-002.iso") + ", " + counted("\u017Ftraße-002.iso"), "twice"},
		"colon in a name":      {one + ", " + counted("Disk: C-002.iso"), `"Disk: C-002.iso"`},
		"colon in first name":  {counted("backup-08:13:57.iso") + ", " + one, `"backup-08:13:57.iso"`},
		"colon after a label":  {"Downloadable Zips: " + counted("backup-08:13:57.iso"), `"backup-08:13:57.iso"`},
		"no counter by label":  {"takeout-x-1-000.zip, Files: " + one, "without its download counter"},
		"tag-like name":        {one + ", " + counted("<draft>backup-002.iso"), `"<draft>backup-002.iso"`},
		"brackets in names":    {one + ", " + counted("a<1-002.iso") + ", " + counted("b>c-003.iso"), `"a<1-002.iso"`},
		"cut in a counter":     {one + "\ndisk-002.iso (Number of ti", "cut off"},
		"counter left open":    {one + "\ndisk-002.iso (Number of times already downloaded: 3", "cut off"},
		"carryout's own file":  {one + ", " + counted("cookies.txt"), `"cookies.txt"`},
		"no counter":           {one + "\ntakeout-x-1-002.zip\n" + counted("takeout-x-1-003.zip"), "without its download counter"},
		"no counter at end":    {one + "\ntakeout-x-1-002.zip (Number of ti", "without its download counter"},
		"cut line":             {one + "\ntakeout-x-1-00", "cut off"},
	} {
		if entries, err := ParseInventory(c.text); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: entries = %+v, err = %v, want an error with %q", label, entries, err, c.want)
		}
	}
}

func TestParseInventorySummaryFormatting(t *testing.T) {
	// "Formatting doesn't matter", as the README says of the paste.
	const a, b = "takeout-x-1-001.zip", "disk-002.iso"
	for label, text := range map[string]string{
		"one line":            "Downloadable Zips: " + counted(a) + ", " + counted(b),
		"a line each":         "Downloadable Zips:\n" + counted(a) + "\n" + counted(b) + "\n",
		"CRLF":                "Downloadable Zips:\r\n" + counted(a) + ",\r\n" + counted(b) + "\r\n",
		"counter on own line": strings.ReplaceAll(counted(a)+"\n"+counted(b), " (", "\n("),
		"saved page":          `<p>Files: <a href="/d/` + a + `">x</a></p><ul><li><b>` + strings.ReplaceAll(counted(a)+"</li><li><b>"+counted(b), " (", "</b> (") + "</li></ul><p>Total size: 60 GB</p>",
		"archive repeated":    counted(a) + ", " + counted(b) + ", " + counted(a),
		"saved page with styles and scripts": `<html><head><style>.a{margin:0} .b {top: 1}</style><script>var x={a:1};</script></head><body><!-- {b:2} --><ul><li><b>` +
			strings.ReplaceAll(counted(a)+"</li><li><b>"+counted(b), " (", "</b> (") + "</li></ul></body></html>",
	} {
		entries, err := ParseInventory(text)
		if err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		if len(entries) != 2 || entries[0] != (Entry{Filename: a, Index: -1}) || entries[1] != (Entry{Filename: b, Index: -1, Unarchived: true}) {
			t.Errorf("%s: entries = %+v", label, entries)
		}
	}
}

func TestParseInventoryKeepsNamesWithCommas(t *testing.T) {
	// A name is everything from the previous counter on: a comma inside it
	// doesn't split it.
	one := counted("takeout-x-1-001.zip")
	entries, err := ParseInventory("Downloadable Zips: " + counted("Smith, John-001.iso") + ", " + one + ",\n" + counted("All mail Including Spam and Trash-002.mbox"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Smith, John-001.iso", "takeout-x-1-001.zip", "All mail Including Spam and Trash-002.mbox"}
	if len(entries) != len(want) {
		t.Fatalf("entries = %+v", entries)
	}
	for i, w := range want {
		if entries[i].Filename != w {
			t.Errorf("entries[%d] = %q, want %q", i, entries[i].Filename, w)
		}
	}
}

func TestParseInventoryUnarchivedTakeoutName(t *testing.T) {
	// The user's own file may be called takeout-something too.
	entries, err := ParseInventory(counted("takeout-x-1-001.zip") + ", " + counted("takeout-disk-002.iso"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Unarchived || !entries[1].Unarchived {
		t.Errorf("entries = %+v, want only the .iso unarchived", entries)
	}
}

func TestDeriveRejectsTraversalCapture(t *testing.T) {
	// %5C decodes to backslash in u.Path; the filename check must refuse it.
	if _, err := Derive(`https://host.example/download/evil%5C..%5C..%5Cx-001.tgz?i=0`); err == nil {
		t.Error("traversal capture accepted, want error")
	}
}

// realExportSummary mirrors the user-facing Takeout page text: groups listed
// out of order, NNN restarting per group.
func realExportSummary() string {
	var b strings.Builder
	b.WriteString("Export summary\nOverall status: Completed\nDownloadable Zips: ")
	groups := []struct{ g, n int }{{3, 19}, {2, 18}, {4, 19}, {1, 19}, {7, 19}, {6, 19}, {8, 10}, {5, 19}}
	for _, gr := range groups {
		for i := 1; i <= gr.n; i++ {
			fmt.Fprintf(&b, "takeout-20260818T182058Z-%d-%03d.tgz (Number of times already downloaded: %d), ", gr.g, i, (gr.g+i)%3)
		}
	}
	b.WriteString("\nTotal size of your export: 6926.33 GB\n")
	return b.String()
}

func TestParseInventoryRealSummary(t *testing.T) {
	entries, err := ParseInventory(realExportSummary())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 142 {
		t.Fatalf("parsed %d entries, want 142", len(entries))
	}
	if entries[0].Filename != "takeout-20260818T182058Z-3-001.tgz" {
		t.Errorf("first = %q", entries[0].Filename)
	}
	if entries[141].Filename != "takeout-20260818T182058Z-5-019.tgz" {
		t.Errorf("last = %q", entries[141].Filename)
	}
	// per-file download counters captured
	if entries[0].Downloaded != (3+1)%3 {
		t.Errorf("entries[0].Downloaded = %d", entries[0].Downloaded)
	}
	if !GroupSummaryIsGrouped(entries) {
		t.Error("grouped export not detected")
	}
	sum := GroupSummary(entries)
	if !strings.Contains(sum, "142 files") || !strings.Contains(sum, "8 groups") {
		t.Errorf("GroupSummary = %q", sum)
	}
}

func TestParseInventoryDetectsTTYTruncation(t *testing.T) {
	// A Linux TTY silently cuts a pasted line at 4096 bytes, which lands
	// mid-entry in a long export summary. That must be an error, never a
	// silently registered subset (a real user hit this: 142 files → 54).
	full := realExportSummary()

	// the exact real-world case: the kernel delivers the first 4095 bytes
	if _, err := ParseInventory(full[:4095]); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("4095-byte kernel truncation accepted: err = %v", err)
	}
	// cut inside the counter annotation
	cut := strings.LastIndex(full[:4095], "(Number") + len("(Numb")
	if _, err := ParseInventory(full[:cut]); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("mid-counter truncation accepted: err = %v", err)
	}
	// cut inside a filename (dangling fragment)
	frag := full[:strings.LastIndex(full[:4095], "takeout-")+12]
	if _, err := ParseInventory(frag); err == nil || !strings.Contains(err.Error(), "cut off") {
		t.Errorf("mid-filename truncation accepted: err = %v", err)
	}
	// the same text cut cleanly between entries still parses (count check is
	// the human's job at init)
	clean := full[:strings.LastIndex(full[:4095], "takeout-")]
	if _, err := ParseInventory(clean); err != nil {
		t.Errorf("cleanly-cut text rejected: %v", err)
	}
}

func TestParseInventoryDedupsAndPlainLists(t *testing.T) {
	entries, err := ParseInventory("takeout-20260818T182058Z-1-001.tgz\ntakeout-20260818T182058Z-1-002.tgz\ntakeout-20260818T182058Z-1-001.tgz\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("len = %d, want 2 (dedup)", len(entries))
	}
	if entries[0].Downloaded != -1 {
		t.Errorf("Downloaded = %d, want -1 (unknown)", entries[0].Downloaded)
	}
	if _, err := ParseInventory("no filenames here"); err == nil {
		t.Error("expected error for empty inventory")
	}
}

func TestParseInventoryPlainListEdges(t *testing.T) {
	// CSS on a saved page isn't a note on a file.
	entries, err := ParseInventory("<html><head><style>.a{margin:0}</style></head><body><p>takeout-x-1-001.zip</p><p>takeout-x-1-002.zip</p></body></html>")
	if err != nil || len(entries) != 2 {
		t.Errorf("saved page with a style: entries = %+v, err = %v", entries, err)
	}
	// A name in a script or a comment isn't on the page: counted, it would
	// shift every part after it. One in a link is.
	entries, err = ParseInventory(`<html><head><script>var f="takeout-x-1-998.zip";</script></head><body><!-- takeout-x-1-999.zip --><p>takeout-x-1-001.zip</p><p><a href="/d/takeout-x-1-002.zip">Download</a></p></body></html>`)
	if err != nil || len(entries) != 2 || entries[0].Filename != "takeout-x-1-001.zip" || entries[1].Filename != "takeout-x-1-002.zip" {
		t.Errorf("saved page with names in a script, a comment and a link: entries = %+v, err = %v", entries, err)
	}
	// A name carryout can't save is refused, not skipped: skipping it would
	// misnumber every later part.
	long := "takeout-" + strings.Repeat("x", 230) + ".zip"
	if _, err := ParseInventory("takeout-x-1-001.zip\n" + long + "\ntakeout-x-1-003.zip"); err == nil || !strings.Contains(err.Error(), "can't save") {
		t.Errorf("a name too long to save: err = %v", err)
	}
}

func TestCalibrateAssignsGlobalIndexes(t *testing.T) {
	entries, err := ParseInventory(realExportSummary())
	if err != nil {
		t.Fatal(err)
	}
	// groups are listed 3(19), 2(18), …: group 2's -2-003 is the 22nd file,
	// list position 21 (0-based), so a capture of it carries i=21
	tmpl, err := Derive("https://host.example/download/takeout-20260818T182058Z-2-003.tgz?j=x&i=21")
	if err != nil {
		t.Fatal(err)
	}
	if err := Calibrate(entries, tmpl); err != nil {
		t.Fatal(err)
	}
	if entries[0].Index != 0 || entries[141].Index != 141 {
		t.Errorf("indexes = %d..%d, want 0..141", entries[0].Index, entries[141].Index)
	}
	if entries[21].Filename != "takeout-20260818T182058Z-2-003.tgz" || entries[21].Index != 21 {
		t.Errorf("captured entry = %+v", entries[21])
	}
}

func TestCalibrateRequiresCapturedFileInList(t *testing.T) {
	entries, _ := ParseInventory("takeout-20260818T182058Z-1-001.tgz")
	tmpl, _ := Derive("https://host.example/download/takeout-20260818T182058Z-9-001.tgz?i=0")
	if err := Calibrate(entries, tmpl); err == nil {
		t.Error("expected error for capture not in inventory")
	}
}

func TestCalibrateRejectsNegativeIndexes(t *testing.T) {
	entries, _ := ParseInventory("takeout-x-1-001.tgz takeout-x-1-002.tgz")
	// captured file is at position 1 but claims i=0 → position 0 would get -1
	tmpl, _ := Derive("https://host.example/download/takeout-x-1-002.tgz?i=0")
	if err := Calibrate(entries, tmpl); err == nil {
		t.Error("expected error for negative base index")
	}
}

func TestCalibrateWithoutIndexParam(t *testing.T) {
	entries, _ := ParseInventory("takeout-x-1-001.tgz takeout-x-1-002.tgz")
	tmpl, _ := Derive("https://host.example/download/takeout-x-1-001.tgz")
	if err := Calibrate(entries, tmpl); err != nil {
		t.Fatal(err)
	}
	if entries[0].Index != -1 || entries[1].Index != -1 {
		t.Errorf("indexes = %d,%d, want -1,-1", entries[0].Index, entries[1].Index)
	}
}

func TestSynthesizeSingleSequence(t *testing.T) {
	tmpl, err := Derive("https://host.example/download/takeout-20240101T000000Z-001.tgz?j=x&i=0")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := Synthesize(tmpl, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("len = %d", len(entries))
	}
	if entries[2].Filename != "takeout-20240101T000000Z-003.tgz" || entries[2].Index != 2 {
		t.Errorf("entries[2] = %+v", entries[2])
	}
}

func TestSynthesizeRefusesMultiGroup(t *testing.T) {
	tmpl, err := Derive("https://host.example/download/takeout-20260818T182058Z-3-001.tgz?j=x&i=0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Synthesize(tmpl, 142); err == nil {
		t.Error("Synthesize accepted a multi-group filename; a part count cannot describe that export")
	}
}
