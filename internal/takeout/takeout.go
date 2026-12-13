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
	"html"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrRedirectURL is returned when the capture is of the takeout.google.com
// redirect rather than the resolved usercontent download URL.
var ErrRedirectURL = errors.New(`this is the takeout.google.com redirect URL — session cookies are bound to the final download host, so captures of it don't replay.
Capture the request to takeout-download…usercontent.google.com instead: in DevTools > Network, follow the redirect chain to the request whose path ends in the archive filename (e.g. …-001.tgz) and use "Copy as cURL" on that one`)

var indexParamRe = regexp.MustCompile(`(^|&)i=\d+`)

// maxNameBytes leaves room for ".part" and ".error.html" in the 255 bytes
// filesystems allow a name.
const maxNameBytes = 240

// forbiddenNameChars are the characters Windows refuses in a name, which
// include every path separator and the drive colon.
const forbiddenNameChars = `<>:"/\|?*`

// windowsDeviceRe matches the names Windows keeps for its devices, whatever
// the extension: there, a download saved as NUL.mbox would vanish.
var windowsDeviceRe = regexp.MustCompile(`(?i)^(?:CON|PRN|AUX|NUL|CONIN\$|CONOUT\$|COM[0-9¹²³]|LPT[0-9¹²³]) *(?:\..*)?$`)

// reservedNameRe matches carryout's own files in the download directory
// (state, cookies, lock, and their temporary copies), which a download of the
// same name would overwrite.
var reservedNameRe = regexp.MustCompile(`(?i)^(?:carryout\.json|carryout\.lock|cookies\.txt)(?:\.|$)`)

// archiveNameRe matches a Takeout archive filename.
var archiveNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*\.(?:tgz|tar\.gz|zip|tbz|mbox|gz)$`)

// inventoryNameRe finds Takeout filenames inside arbitrary pasted text
// (saved page HTML, plain lists).
var inventoryNameRe = regexp.MustCompile(`takeout-[A-Za-z0-9]+[A-Za-z0-9_-]*\.(?:tgz|tar\.gz|zip|tbz|mbox)`)

// summaryLabelRe matches the label the first entry may follow ("Downloadable
// Zips: "). An ASCII colon with no space after it is part of a name (a time,
// say).
var summaryLabelRe = regexp.MustCompile(`^.*:\s+`)

// wideLabelRe matches a label that ends in a full-width colon, which needs
// no space after it ("ダウンロード可能なファイル："). A file's own name may hold
// one too ("写真：2026-001.iso"), so it marks a label only before an archive
// name, which can't.
var wideLabelRe = regexp.MustCompile(`^.*：\s*`)

// htmlMarkupRe recognizes a saved page. Tags are stripped only then: in
// plain text, '<' and '>' may belong to a filename.
var htmlMarkupRe = regexp.MustCompile(`(?i)<(?:!doctype\s|/?(?:html|head|body|div|span|p|a|b|i|em|strong|li|ul|ol|table|tbody|tr|td|th|br|h[1-6])(?:\s[^<>]*)?/?>)`)

// htmlRawRe matches the parts of a saved page that aren't its text: a
// script, a stylesheet (".a{margin:0}" would pass for a note on a file) and
// a comment.
var htmlRawRe = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>|<style\b[^>]*>.*?</style\s*>|<!--.*?-->`)

// htmlTagRe matches the tags of a saved page.
var htmlTagRe = regexp.MustCompile(`<(?:![^<>]*|/?[A-Za-z][A-Za-z0-9-]*(?:\s[^<>]*)?/?)>`)

// trailingNumRe splits a single-sequence filename for legacy -parts synthesis.
var trailingNumRe = regexp.MustCompile(`^(.*-)(\d+)(\.[A-Za-z0-9.]+)$`)

// multiGroupRe recognizes the grouped naming (…-<G>-<NNN>.ext) for which
// numeric synthesis would generate URLs that don't exist.
var multiGroupRe = regexp.MustCompile(`-\d+-\d+\.[A-Za-z0-9.]+$`)

// ValidFilename reports whether name is safe to use as an on-disk name on
// every platform carryout runs on. Besides its own archives, Takeout serves
// very large files as-is under their original names, in any language
// ("All mail Including Spam and Trash-002.mbox"), so a name may hold any
// printable character but those that could take it out of the download
// directory, mean something else on Windows, or hide what the name says: no
// character Windows forbids (separators and the drive colon among them), no
// control or invisible formatting character, no hidden or parent-directory
// name, no space at either end nor dot at the end (Windows drops them), no
// Windows device name, and none of carryout's own files. A name can't start
// with a list separator either: the export summary's parser strips those.
func ValidFilename(name string) bool {
	if name == "" || len(name) > maxNameBytes || !utf8.ValidString(name) {
		return false
	}
	first, _ := utf8.DecodeRuneInString(name)
	last, _ := utf8.DecodeLastRuneInString(name)
	if first == '.' || isNameSep(first) || last == '.' || unicode.IsSpace(last) {
		return false
	}
	for _, r := range name {
		if !nameRune(r) {
			return false
		}
	}
	return !reservedNameRe.MatchString(name) && !windowsDeviceRe.MatchString(name)
}

// foldCase spells s one way for all the spellings that differ only in case,
// as Windows and macOS compare names: by Unicode case folding, under which
// the Kelvin sign is a K and the long s an S.
func foldCase(s string) string {
	return strings.Map(func(r rune) rune {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			m = min(m, f)
		}
		return m
	}, s)
}

// nameRune reports whether r may appear in a filename. Characters Unicode
// hasn't assigned yet (as of this Go) are allowed, so that a newer emoji
// doesn't make a whole export unusable.
func nameRune(r rune) bool {
	switch {
	case strings.ContainsRune(forbiddenNameChars, r):
		return false
	case r == '\u200c' || r == '\u200d':
		// The zero-width joiners, which Persian, Indic scripts and emoji
		// sequences need.
		return true
	}
	return !unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
}

// isNameSep reports whether r separates the export summary's entries: a
// space, or a list separator in any of the languages Takeout is in.
func isNameSep(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune(",;，、،؛；", r)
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
	if !utf8.ValidString(text) {
		return nil, errors.New("the file list isn't UTF-8 text — save it as UTF-8 and try again (in Windows PowerShell: Get-Clipboard | Out-File -Encoding utf8 manifest.txt)")
	}
	text = strings.TrimPrefix(text, "\uFEFF") // a byte-order mark from the editor that saved the file
	plain := text
	if htmlMarkupRe.MatchString(text) {
		plain = html.UnescapeString(htmlTagRe.ReplaceAllString(htmlRawRe.ReplaceAllString(text, "\n"), "\n"))
	}
	if note := findCounter(plain); note != nil {
		return parseSummary(plain, note)
	}
	entries, err := parseNameList(text)
	if err != nil {
		return nil, err
	}
	// A list that notes something after its archive names is an export
	// summary whose counters went unrecognized. Read as a plain list, it
	// would lose the files Takeout serves unarchived, and misnumber every
	// part after one.
	for _, loc := range inventoryNameRe.FindAllStringIndex(plain, -1) {
		if noteOpenRe.MatchString(plain[loc[1]:]) {
			return nil, errUnknownNote("after " + plain[loc[0]:loc[1]])
		}
	}
	if line, ok := strayNote(plain); ok {
		return nil, errUnknownNote(fmt.Sprintf("in %q", line))
	}
	return entries, nil
}

// noteSpace matches the spacing in and around a counter: any space,
// including the no-break spaces of French typography.
const noteSpace = `[\s\p{Z}\x{85}]`

// counterShapeRe matches the download counter where it must be, right
// after an archive name: a parenthesized label that ends in a colon, then
// the count ("(Number of times already downloaded: 3)", "(Aantal keer
// gedownload: 3)", "（ダウンロード回数：3）"). Group 1 is the note up to its count.
var counterShapeRe = regexp.MustCompile(`^` + noteSpace + `*([(（][^()（）\n]*\pL[^()（）\n]*?[:：])` + noteSpace + `*\p{Nd}+` + noteSpace + `*[)）]`)

// noteOpenRe matches the start of a note in brackets of any kind: "(",
// "[", "【" and the rest of Unicode's opening punctuation.
var noteOpenRe = regexp.MustCompile(`^` + noteSpace + `*\p{Ps}`)

// strayNoteRe matches a filename extension followed by a note shaped like a
// download counter, in brackets of any kind ("All mail-002.mbox [Downloads:
// 0]", "mail-002.mbox-backup [Downloads: 0]"): a file whose counter carryout
// doesn't recognize. A heading or a footer has no extension before its note;
// an extension has a letter, and a date or a number ("13.12.2026 (Dateien:
// 2)") has none.
var strayNoteRe = regexp.MustCompile(`\.\pN*\pL[\pL\pN_-]*` + noteSpace + `*\p{Ps}[^\p{Ps}\p{Pe}\n]*\pL[^\p{Ps}\p{Pe}\n]*?[:：]` + noteSpace + `*\p{Nd}+` + noteSpace + `*\p{Pe}`)

// strayNote returns the line of text where strayNoteRe matches, if it does.
func strayNote(text string) (string, bool) {
	loc := strayNoteRe.FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	start := strings.LastIndexByte(text[:loc[0]], '\n') + 1
	return strings.TrimSpace(text[start:loc[1]]), true
}

// errUnknownNote refuses a list with a note, in what, that carryout doesn't
// recognize as a download counter.
func errUnknownNote(what string) error {
	return fmt.Errorf("the file list has a note %s that carryout doesn't recognize as the export summary's download counter, so it can't tell which other names in it are files — and missing one would misnumber every later part. Copy the whole summary, counters included; if you did, please report this at https://github.com/jm2/carryout/issues with what the note says", what)
}

// englishCounter is the counter of an English page. It is known without an
// archive name before it, for an export of files that are all unarchived.
var englishCounter = newCounter("(Number of times already downloaded:")

// counter is the download counter the export summary puts after every
// downloadable file. Its wording is in the language of the Takeout page.
type counter struct {
	head string         // the note up to its count, as pasted: "(Number of times already downloaded:"
	re   *regexp.Regexp // a whole note; group 1 is the count
	cut  *regexp.Regexp // a note cut off after its label
}

// newCounter makes the counter whose note starts with head, an opening
// parenthesis and a label. Spacing may vary from note to note. Nil means
// head can't be made a pattern.
func newCounter(head string) *counter {
	_, size := utf8.DecodeRuneInString(head)
	var label strings.Builder
	for i, w := range strings.Fields(head[size:]) {
		if i > 0 {
			label.WriteString(noteSpace + "+")
		}
		label.WriteString(regexp.QuoteMeta(w))
	}
	note := regexp.QuoteMeta(head[:size]) + noteSpace + "*" + label.String() + noteSpace + "*"
	re, err := regexp.Compile(note + `(\p{Nd}+)` + noteSpace + `*[)）]`)
	if err != nil {
		return nil
	}
	cut, err := regexp.Compile(`^` + note + `\p{Nd}*` + noteSpace + `*$`)
	if err != nil {
		return nil
	}
	return &counter{head: head, re: re, cut: cut}
}

// findCounter learns the counter's wording from the text: it is the note
// that follows an archive name. Nil means the text has no counters (or none
// carryout can read).
func findCounter(text string) *counter {
	for _, loc := range inventoryNameRe.FindAllStringIndex(text, -1) {
		if m := counterShapeRe.FindStringSubmatch(text[loc[1]:]); m != nil {
			if c := newCounter(m[1]); c != nil {
				return c
			}
		}
	}
	if englishCounter.re.MatchString(text) {
		return englishCounter
	}
	return nil
}

// parseSummary reads the export summary, where every downloadable file —
// including ones Takeout serves unarchived under arbitrary names — is
// followed by its download counter. Every file holds a slot in the export's
// i= index, so an entry that can't be read is an error, never skipped:
// dropping one would misnumber every part after it.
func parseSummary(text string, note *counter) ([]Entry, error) {
	var entries []Entry
	seen := make(map[string]string) // foldCase(name) -> name
	var skipped strings.Builder     // the text that is in no entry
	prev := 0
	spaced := ""    // an entry parted from the counter before it by space alone
	parted := false // whether one is parted by a separator mark or a line break
	for _, m := range note.re.FindAllStringSubmatchIndex(text, -1) {
		if prev > 0 {
			switch boundaryAfter(text[prev:m[1]]) {
			case boundaryNone:
				return nil, errCounterInName(text[prev:m[1]])
			case boundarySpace:
				if spaced == "" {
					spaced = text[prev:m[1]]
				}
			default:
				parted = true
			}
		}
		// A name follows the previous entry's comma, or starts a line; the
		// first may follow a label. Cut nowhere else: what's left of a name
		// with a comma in it could pass for another name.
		name := strings.TrimSpace(text[prev:m[0]])
		if i := strings.LastIndexByte(name, '\n'); i >= 0 {
			skipped.WriteString(name[:i+1])
			name = name[i+1:]
		}
		if len(entries) == 0 {
			cut := 0
			if loc := summaryLabelRe.FindStringIndex(name); loc != nil {
				cut = loc[1]
			}
			if loc := wideLabelRe.FindStringIndex(name[cut:]); loc != nil && isTakeoutArchive(trimName(name[cut+loc[1]:])) {
				cut += loc[1]
			}
			skipped.WriteString(name[:cut])
			name = name[cut:]
		}
		name = trimName(name)
		prev = m[1]
		if !ValidFilename(name) {
			return nil, fmt.Errorf("the export summary lists %q, which carryout can't save under that name — and skipping it would misnumber every later part", name)
		}
		archive := isTakeoutArchive(name)
		if !archive && inventoryNameRe.MatchString(name) {
			// Text the parser took for part of the name: a separator or a
			// label it doesn't know.
			return nil, fmt.Errorf("the export summary lists %q, which carryout can't tell from an archive name with other text stuck to it; please report this at https://github.com/jm2/carryout/issues with the text around it", name)
		}
		// Names that differ only in case are one file on Windows and macOS.
		key := foldCase(name)
		if first, dup := seen[key]; dup {
			if archive && first == name {
				continue // Takeout's own names are unique: a second mention
			}
			return nil, fmt.Errorf("the export summary lists %q twice — if you pasted the summary twice, paste it once; if the export holds two files of that name, carryout can't save both in one directory", name)
		}
		seen[key] = name
		count, err := strconv.Atoi(text[m[2]:m[3]])
		if err != nil {
			count = -1 // digits of another script
		}
		entries = append(entries, Entry{Filename: name, Index: -1, Downloaded: count, Unarchived: !archive})
	}
	if spaced != "" && parted {
		frag, _, _ := strings.Cut(strings.TrimSpace(spaced), "\n")
		return nil, fmt.Errorf("the export summary has %q after a download counter with only a space between them, where its other entries are parted by a comma or a line break, so carryout can't tell where one name ends and the next begins — a name may hold text that looks like a counter; please report this at https://github.com/jm2/carryout/issues with the text around it", frag)
	}
	if prev > 0 && boundaryAfter(text[prev:]) == boundaryNone {
		return nil, errCounterInName(text[prev:])
	}
	// Anything left on the last entry's line is a partial entry, and so is an
	// unfinished name at the end.
	rest := text[prev:]
	line, _, _ := strings.Cut(rest, "\n")
	if strings.TrimFunc(line, isNameSep) != "" || truncFragRe.MatchString(strings.TrimRightFunc(rest, isNameSep)) {
		return nil, errTruncatedPaste
	}
	skipped.WriteString(rest)
	// A line in no entry is a heading, a footer or other text off the page,
	// unless a file's name and a note shaped like a counter are on it.
	if line, ok := strayNote(skipped.String()); ok {
		return nil, errUnknownNote(fmt.Sprintf("in %q", line))
	}
	for _, name := range inventoryNameRe.FindAllString(skipped.String(), -1) {
		if seen[foldCase(name)] == "" {
			return nil, fmt.Errorf("the export summary lists %s without its download counter — part of the summary is missing; copy the whole summary again", name)
		}
	}
	if note.endsInCut(rest) {
		return nil, errTruncatedPaste
	}
	return entries, nil
}

// boundary is what follows a counter. A counter ends an entry only where
// a separator follows it; text glued on is part of a name that holds counter
// text ("report (…: 0)-002.iso"), and cutting it there would make two
// entries of one file.
type boundary int

const (
	boundaryNone  boundary = iota // text glued on
	boundarySpace                 // space alone, then text: a list parted by spaces, or a name
	boundaryMark                  // a separator mark, such as a comma
	boundaryLine                  // a line break, or the end
)

// boundaryAfter classifies s, the text that follows a counter.
func boundaryAfter(s string) boundary {
	t := strings.TrimLeftFunc(s, isHorizontalSpace)
	r, _ := utf8.DecodeRuneInString(t)
	switch {
	case t == "" || isLineBreak(r):
		return boundaryLine
	case isNameSep(r):
		return boundaryMark
	case len(t) < len(s):
		return boundarySpace
	}
	return boundaryNone
}

func isLineBreak(r rune) bool {
	switch r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

func isHorizontalSpace(r rune) bool {
	return unicode.IsSpace(r) && !isLineBreak(r)
}

// errCounterInName refuses frag, text glued on to a counter.
func errCounterInName(frag string) error {
	frag, _, _ = strings.Cut(frag, "\n")
	return fmt.Errorf("the export summary has %q right after a download counter, so carryout can't tell where one name ends and the next begins — a name may hold text that looks like a counter; please report this at https://github.com/jm2/carryout/issues with the text around it", strings.TrimSpace(frag))
}

// trimName trims the separator before a name in the summary and the space
// after it.
func trimName(s string) string {
	return strings.TrimRightFunc(strings.TrimLeftFunc(s, isNameSep), unicode.IsSpace)
}

// isTakeoutArchive reports whether name is one of Takeout's own archives.
func isTakeoutArchive(name string) bool {
	return strings.HasPrefix(name, "takeout-") && IsArchiveName(name)
}

// endsInCut reports whether s ends inside a download counter, as a paste
// cut off after a name on its own line does.
func (c *counter) endsInCut(s string) bool {
	s = strings.TrimRightFunc(s, unicode.IsSpace)
	open := strings.LastIndexAny(s, "(（")
	if open < 0 {
		return false
	}
	frag := s[open:]
	return strings.HasPrefix(c.head, frag) || c.cut.MatchString(frag)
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
		if open := strings.LastIndexAny(tail, "(（"); open >= 0 && !strings.ContainsAny(tail[open:], ")）") {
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
			return nil, fmt.Errorf("the file list has %q, which carryout can't save under that name — and skipping it would misnumber every later part", name)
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
			unarchived = append(unarchived, strconv.Quote(e.Filename)) // a name may hold commas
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
