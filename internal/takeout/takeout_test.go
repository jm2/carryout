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
		"name with space-001.iso",
		"",
		strings.Repeat("a", 256),
		// carryout's own files, which a download would overwrite
		"carryout.json",
		"carryout.json.bak",
		"Carryout.Lock",
		"cookies.txt",
		"cookies.txt.tmp",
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
	for _, s := range []string{"7 files in 3 groups", "3 served unarchived", "codex-forza.horizon.3-010.iso"} {
		if !strings.Contains(sum, s) {
			t.Errorf("GroupSummary = %q, missing %q", sum, s)
		}
	}
}

func TestParseInventoryRefusesUnusableSummaryEntry(t *testing.T) {
	text := "Downloadable Zips: takeout-x-1-001.zip (Number of times already downloaded: 0), " +
		"My Video-002.mp4 (Number of times already downloaded: 0), " +
		"takeout-x-1-002.zip (Number of times already downloaded: 0)"
	if _, err := ParseInventory(text); err == nil || !strings.Contains(err.Error(), "misnumber") {
		t.Fatalf("err = %v, want refusal rather than a silently skipped entry", err)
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
		"comma in a name":      {one + ", " + counted("Smith, John-002.iso"), `"Smith, John-002.iso"`},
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
