// SPDX-License-Identifier: GPL-3.0-or-later

// Package takeout turns one captured Takeout download URL plus the export's
// file inventory into per-part download URLs.
//
// Real exports are not a single numbered sequence: a large export ships as
// several groups (takeout-<stamp>-<G>-<NNN>.tgz) whose NNN restarts at 001
// within each group, while the i= query index runs across the whole export.
// So the mapping filename↔index is data, not arithmetic: the inventory
// (pasted from the Takeout page) supplies the ordered filenames, the capture
// supplies the URL shape and one known filename↔index pair to calibrate
// against, and BuildURL only splices those two values into the captured URL —
// everything else (host, signed query parameters, ordering) is preserved.
package takeout

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// ErrRedirectURL is returned when the capture is of the takeout.google.com
// redirect rather than the resolved usercontent download URL.
var ErrRedirectURL = errors.New(`this is the takeout.google.com redirect URL — session cookies are bound to the final download host, so captures of it don't replay.
Capture the request to takeout-download…usercontent.google.com instead: in DevTools > Network, follow the redirect chain to the request whose path ends in the archive filename (e.g. …-001.tgz) and use "Copy as cURL" on that one`)

var indexParamRe = regexp.MustCompile(`(^|&)i=\d+`)

// safeNameRe matches any filename carryout is willing to write. The character
// set is deliberately narrow ([A-Za-z0-9._-]) so an inventory or capture can
// never smuggle in a path separator, drive colon, or hidden or parent-directory
// name. The length leaves room for ".part" and ".error.html" in the 255 bytes
// filesystems allow.
var safeNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,239}$`)

// reservedNameRe matches carryout's own files in the download directory
// (state, cookies, lock, and their temporary copies), which a download of the
// same name would overwrite.
var reservedNameRe = regexp.MustCompile(`(?i)^(?:carryout\.json|carryout\.lock|cookies\.txt)(?:\.|$)`)

// archiveNameRe matches a Takeout archive filename.
var archiveNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*\.(?:tgz|tar\.gz|zip|tbz|mbox|gz)$`)

// inventoryNameRe finds Takeout filenames inside arbitrary pasted text
// (saved page HTML, plain lists).
var inventoryNameRe = regexp.MustCompile(`takeout-[A-Za-z0-9]+[A-Za-z0-9_-]*\.(?:tgz|tar\.gz|zip|tbz|mbox)`)

// downloadedNoteRe matches the counter the page's export summary puts after
// every downloadable file ("name (Number of times already downloaded: 3)").
var downloadedNoteRe = regexp.MustCompile(`\(Number of times already downloaded:\s*(\d+)\)`)

// noteFragRe matches a counter cut off before its closing parenthesis.
var noteFragRe = regexp.MustCompile(`^\(Number of times already downloaded:\s*\d*$`)

// summaryLabelRe matches the label the first entry may follow ("Downloadable
// Zips: "). A colon with no space after it is part of a name (a time, say).
var summaryLabelRe = regexp.MustCompile(`^.*:\s+`)

// htmlMarkupRe recognizes a saved page. Tags are stripped only then: in
// plain text, '<' and '>' may belong to a filename.
var htmlMarkupRe = regexp.MustCompile(`(?i)<(?:!doctype\s|/?(?:html|head|body|div|span|p|a|b|i|em|strong|li|ul|ol|table|tbody|tr|td|th|br|h[1-6])(?:\s[^<>]*)?/?>)`)

// htmlTagRe matches the tags of a saved page.
var htmlTagRe = regexp.MustCompile(`<(?:![^<>]*|/?[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?/?)>`)

// trailingNumRe splits a single-sequence filename for legacy -parts synthesis.
var trailingNumRe = regexp.MustCompile(`^(.*-)(\d+)(\.[A-Za-z0-9.]+)$`)

// multiGroupRe recognizes the grouped naming (…-<G>-<NNN>.ext) for which
// numeric synthesis would generate URLs that don't exist.
var multiGroupRe = regexp.MustCompile(`-\d+-\d+\.[A-Za-z0-9.]+$`)

// ValidFilename reports whether name is safe to use as an on-disk name. Any
// extension is allowed: besides its own archives, Takeout serves very large
// files as-is under their original names (e.g. …-009.iso).
func ValidFilename(name string) bool {
	return safeNameRe.MatchString(name) && !reservedNameRe.MatchString(name)
}

// IsArchiveName reports whether name looks like one of Takeout's own archive
// filenames.
func IsArchiveName(name string) bool {
	return ValidFilename(name) && archiveNameRe.MatchString(name)
}

// Template carries the URL shape of one captured part download.
type Template struct {
	CapturedURL   string
	JobID         string // j= query parameter, informational
	CapturedName  string // basename of the captured path
	CapturedIndex int    // i= query value in the capture; -1 if absent
	HasIndex      bool

	parsed  *url.URL
	pathDir string // path up to and including the final '/'
}

// Derive builds a Template from a captured download URL.
func Derive(raw string) (*Template, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("bad URL: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("unexpected URL scheme %q — paste the bash \"Copy as cURL\" output", u.Scheme)
	}

	base := path.Base(u.Path)
	if u.Host == "takeout.google.com" {
		return nil, ErrRedirectURL
	}
	if !IsArchiveName(base) {
		return nil, fmt.Errorf("URL path %q doesn't end in a Takeout archive filename like takeout-…-001.tgz", u.Path)
	}

	t := &Template{
		CapturedURL:   raw,
		CapturedName:  base,
		CapturedIndex: -1,
		parsed:        u,
		pathDir:       u.Path[:len(u.Path)-len(base)],
	}
	q := u.Query()
	t.JobID = q.Get("j")
	if iv := q.Get("i"); iv != "" {
		if idx, err := strconv.Atoi(iv); err == nil {
			t.HasIndex = true
			t.CapturedIndex = idx
		}
	}
	return t, nil
}

// BuildURL returns the download URL for one inventory entry. Only the
// filename and the i= value are substituted; the captured URL's query is
// otherwise left byte-for-byte intact. index < 0 leaves i= untouched.
func (t *Template) BuildURL(filename string, index int) string {
	u := *t.parsed
	u.Path = t.pathDir + filename
	u.RawPath = ""
	if t.HasIndex && index >= 0 {
		u.RawQuery = indexParamRe.ReplaceAllString(u.RawQuery, "${1}i="+strconv.Itoa(index))
	}
	return u.String()
}

// SelfCheck verifies that rebuilding the captured part reproduces the
// captured URL exactly. A mismatch means the URL contains encoding this
// package would alter — refuse early rather than send Google URLs it never
// signed.
func (t *Template) SelfCheck() error {
	rebuilt := t.BuildURL(t.CapturedName, t.CapturedIndex)
	if rebuilt != t.CapturedURL {
		return fmt.Errorf("rebuilding the captured URL alters it (got %q) — the capture contains encoding carryout can't preserve; please report this with the URL shape", rebuilt)
	}
	return nil
}

// Entry is one file of the export inventory.
type Entry struct {
	Filename   string
	Index      int // i= value; -1 when unknown
	Downloaded int // Google's "Number of times already downloaded"; -1 when unknown
	// Unarchived marks a file Takeout serves as-is under its original name
	// rather than as one of its takeout-… archives.
	Unarchived bool
}

// truncFragRe matches text that ends in an unfinished filename stem — the
// signature of a cut mid-name. A completed filename would contain a dot and
// have been consumed by inventoryNameRe already, so a dotless takeout… tail
// can only be a fragment.
var truncFragRe = regexp.MustCompile(`(^|[^A-Za-z0-9])takeout[A-Za-z0-9_-]*$`)

var errTruncatedPaste = errors.New("the paste ends mid-entry — it was almost certainly cut off by your terminal's 4 KiB line limit. Save the summary to a file instead and use -manifest-file (e.g. `wl-paste > manifest.txt` on Wayland, `xclip -o > manifest.txt` on X11, `pbpaste > manifest.txt` on macOS)")

// ParseInventory extracts the ordered file list from text pasted off the
// Takeout page (the export summary, a saved page, or a plain list of names).
// A repeated mention of an archive keeps the first one's position.
func ParseInventory(text string) ([]Entry, error) {
	plain := text
	if htmlMarkupRe.MatchString(text) {
		plain = htmlTagRe.ReplaceAllString(text, "\n")
	}
	if downloadedNoteRe.MatchString(plain) {
		return parseSummary(plain)
	}
	return parseNameList(text)
}

// parseSummary reads the export summary, where every downloadable file —
// including ones Takeout serves unarchived under arbitrary names — is
// followed by its download counter. Every file holds a slot in the export's
// i= index, so an entry that can't be read is an error, never skipped:
// dropping one would misnumber every part after it.
func parseSummary(text string) ([]Entry, error) {
	var entries []Entry
	seen := make(map[string]string) // lowercased name -> name
	var skipped strings.Builder     // the text that is in no entry
	prev := 0
	for _, m := range downloadedNoteRe.FindAllStringSubmatchIndex(text, -1) {
		// A name follows the previous entry's comma, or starts a line; the
		// first may follow a label. Cut nowhere else: what's left of a name
		// with a comma in it could pass for another name.
		name := strings.TrimSpace(text[prev:m[0]])
		if i := strings.LastIndexByte(name, '\n'); i >= 0 {
			skipped.WriteString(name[:i+1])
			name = name[i+1:]
		}
		if loc := summaryLabelRe.FindStringIndex(name); loc != nil && len(entries) == 0 {
			skipped.WriteString(name[:loc[1]])
			name = name[loc[1]:]
		}
		name = strings.TrimSpace(strings.TrimLeft(name, ", \t"))
		prev = m[1]
		if !ValidFilename(name) {
			return nil, fmt.Errorf("the export summary lists %q, which carryout can't save under that name — and skipping it would misnumber every later part", name)
		}
		archive := strings.HasPrefix(name, "takeout-") && IsArchiveName(name)
		// Names that differ only in case are one file on Windows and macOS.
		key := strings.ToLower(name)
		if first, dup := seen[key]; dup {
			if archive && first == name {
				continue // Takeout's own names are unique: a second mention
			}
			return nil, fmt.Errorf("the export summary lists %q twice — if you pasted the summary twice, paste it once; if the export holds two files of that name, carryout can't save both in one directory", name)
		}
		seen[key] = name
		count, err := strconv.Atoi(text[m[2]:m[3]])
		if err != nil {
			count = -1
		}
		entries = append(entries, Entry{Filename: name, Index: -1, Downloaded: count, Unarchived: !archive})
	}
	// Anything left on the last entry's line is a partial entry, and so is an
	// unfinished name at the end.
	rest := text[prev:]
	line, _, _ := strings.Cut(rest, "\n")
	if strings.Trim(line, " \t\r,") != "" || truncFragRe.MatchString(strings.TrimRight(rest, " \t\r\n,")) {
		return nil, errTruncatedPaste
	}
	skipped.WriteString(rest)
	for _, name := range inventoryNameRe.FindAllString(skipped.String(), -1) {
		if seen[strings.ToLower(name)] == "" {
			return nil, fmt.Errorf("the export summary lists %s without its download counter — part of the summary is missing; copy the whole summary again", name)
		}
	}
	if endsInNoteFragment(rest) {
		return nil, errTruncatedPaste
	}
	return entries, nil
}

// endsInNoteFragment reports whether s ends inside a download counter, as a
// paste cut off after a name on its own line does.
func endsInNoteFragment(s string) bool {
	const note = "(Number of times already downloaded:"
	s = strings.TrimRight(s, " \t\r\n")
	open := strings.LastIndexByte(s, '(')
	if open < 0 {
		return false
	}
	frag := s[open:]
	return strings.HasPrefix(note, frag) || noteFragRe.MatchString(frag)
}

// parseNameList finds takeout-… archive names in text without per-file
// counters (a plain list or a saved page).
func parseNameList(text string) ([]Entry, error) {
	locs := inventoryNameRe.FindAllStringIndex(text, -1)
	// A paste cut off by a terminal's line-length limit (Linux TTYs cap a
	// pasted line at 4 KiB) ends mid-entry: either inside the counter
	// annotation (an unclosed paren after the last filename) or inside a
	// filename (a dangling "takeout-" fragment the regex couldn't match).
	// Registering a silent subset of the export is the worst possible
	// outcome, so refuse loudly.
	if len(locs) > 0 {
		tail := text[locs[len(locs)-1][1]:]
		if open := strings.LastIndex(tail, "("); open >= 0 && !strings.Contains(tail[open:], ")") {
			return nil, errTruncatedPaste
		}
		if truncFragRe.MatchString(strings.TrimRight(tail, " \t\r\n,")) {
			return nil, errTruncatedPaste
		}
	}
	var entries []Entry
	seen := make(map[string]int)
	for _, loc := range locs {
		name := text[loc[0]:loc[1]]
		if !ValidFilename(name) {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = len(entries)
		entries = append(entries, Entry{Filename: name, Index: -1, Downloaded: -1})
	}
	if len(entries) == 0 {
		return nil, errors.New("no Takeout filenames found in the pasted text — paste the export summary from the Takeout page (the list of takeout-…tgz files)")
	}
	return entries, nil
}

// Calibrate assigns i= indexes to the inventory by position, anchored on the
// capture's known filename↔index pair. It requires the captured file to be in
// the inventory and the resulting indexes to be non-negative.
func Calibrate(entries []Entry, t *Template) error {
	pos := -1
	for i, e := range entries {
		if e.Filename == t.CapturedName {
			pos = i
			break
		}
	}
	if pos < 0 {
		return fmt.Errorf("the captured file %s is not in the pasted file list — capture one of the listed parts, or re-paste the full summary", t.CapturedName)
	}
	if !t.HasIndex {
		for i := range entries {
			entries[i].Index = -1
		}
		return nil
	}
	base := t.CapturedIndex - pos
	if base+0 < 0 { // first entry would get a negative index
		return fmt.Errorf("capture (i=%d for list position %d) implies negative indexes — the list order doesn't match the export's index order; capture the FIRST file in the list and try again", t.CapturedIndex, pos+1)
	}
	for i := range entries {
		entries[i].Index = base + i
	}
	return nil
}

// Synthesize builds an inventory for a simple single-sequence export from the
// captured filename and a total count (legacy -parts mode). It refuses
// grouped naming, where synthesis would produce files that don't exist.
func Synthesize(t *Template, total int) ([]Entry, error) {
	if multiGroupRe.MatchString(t.CapturedName) {
		return nil, fmt.Errorf("%s looks like a multi-group export (…-<group>-<number>.tgz) — a plain part count can't describe it; paste the file list from the Takeout page instead", t.CapturedName)
	}
	m := trailingNumRe.FindStringSubmatch(t.CapturedName)
	if m == nil {
		return nil, fmt.Errorf("can't derive a numbering pattern from %q — paste the file list from the Takeout page instead", t.CapturedName)
	}
	num, err := strconv.Atoi(m[2])
	if err != nil || num < 1 || num > total {
		return nil, fmt.Errorf("captured part number %q is outside 1-%d — check the part count", m[2], total)
	}
	width := len(m[2])
	base := -1
	if t.HasIndex {
		base = t.CapturedIndex - (num - 1)
		if base < 0 {
			return nil, fmt.Errorf("capture (i=%d for part %d) implies negative indexes — paste the file list from the Takeout page instead", t.CapturedIndex, num)
		}
	}
	entries := make([]Entry, total)
	for i := range entries {
		idx := -1
		if t.HasIndex {
			idx = base + i
		}
		entries[i] = Entry{
			Filename:   fmt.Sprintf("%s%0*d%s", m[1], width, i+1, m[3]),
			Index:      idx,
			Downloaded: -1,
		}
	}
	return entries, nil
}

// GroupSummaryIsGrouped reports whether the inventory uses grouped naming.
func GroupSummaryIsGrouped(entries []Entry) bool {
	for _, e := range entries {
		if !e.Unarchived && multiGroupRe.MatchString(e.Filename) {
			return true
		}
	}
	return false
}

var groupNumRe = regexp.MustCompile(`-(\d+)-\d+\.[A-Za-z0-9.]+$`)

// GroupSummary renders a compact description of the inventory's shape, e.g.
// "142 files in 8 groups: group 3 ×19, group 2 ×18, …" for grouped exports,
// for the user to eyeball against the Takeout page.
func GroupSummary(entries []Entry) string {
	groups := make(map[string]int)
	var order, unarchived []string
	for _, e := range entries {
		if e.Unarchived {
			unarchived = append(unarchived, e.Filename)
			continue
		}
		key := "ungrouped"
		if m := groupNumRe.FindStringSubmatch(e.Filename); m != nil {
			key = m[1]
		}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key]++
	}
	var s string
	switch {
	case len(order) == 0:
		s = fmt.Sprintf("%d files", len(entries))
	case len(order) == 1 && order[0] == "ungrouped":
		s = fmt.Sprintf("%d files, single sequence", len(entries))
	default:
		var parts []string
		for _, k := range order {
			parts = append(parts, fmt.Sprintf("group %s ×%d", k, groups[k]))
		}
		s = fmt.Sprintf("%d files in %d groups: %s", len(entries), len(order), strings.Join(parts, ", "))
	}
	if len(unarchived) > 0 {
		const show = 5
		names := strings.Join(unarchived[:min(show, len(unarchived))], ", ")
		if len(unarchived) > show {
			names += fmt.Sprintf(", and %d more", len(unarchived)-show)
		}
		s += fmt.Sprintf("; %d served unarchived: %s", len(unarchived), names)
	}
	return s
}
